package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"html"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/local/rsreu-schedule/internal/catalog"
	"github.com/local/rsreu-schedule/internal/config"
	"github.com/local/rsreu-schedule/internal/store"
	"github.com/local/rsreu-schedule/internal/syncer"
)

type Server struct {
	env config.Env
	st  *store.Store
	svc *syncer.Service

	mu       sync.Mutex
	sessions map[string]time.Time
	attempts map[string][]time.Time
	rl       map[string][]time.Time // rate-limit публичных эндпоинтов: action|ip
	cat      *catalog.Cache
	index    []byte // index.html с инъекцией конфига
}

func New(env config.Env, st *store.Store, svc *syncer.Service, cat *catalog.Cache) *Server {
	s := &Server{env: env, st: st, svc: svc, cat: cat,
		sessions: map[string]time.Time{}, attempts: map[string][]time.Time{},
		rl: map[string][]time.Time{}}
	s.loadIndex()
	go s.gc()
	return s
}

const cookieName = "rsreu_session"

func (s *Server) loadIndex() {
	raw, err := os.ReadFile(filepath.Join(s.env.StaticDir, "index.html"))
	if err != nil {
		log.Printf("ВНИМАНИЕ: статика не найдена (%v) — соберите фронтенд", err)
		s.index = []byte("<h1>frontend not built</h1>")
		return
	}
	cfg, _ := json.Marshal(map[string]string{
		"basePath":      s.env.BasePath,
		"publicBaseUrl": s.env.PublicBaseURL,
		"timezone":      s.env.TZName,
	})
	inject := `<base href="` + html.EscapeString(s.env.BasePath) + `/">` +
		`<script>window.__APP_CONFIG__=` + string(cfg) + `;</script>`
	s.index = []byte(strings.Replace(string(raw), "<head>", "<head>"+inject, 1))
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// публичное
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if s.st == nil || s.st.Check(ctx) != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "database": "unavailable"})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "time": time.Now().Format(time.RFC3339)})
	})
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)
	mux.HandleFunc("GET /api/session", s.session)
	mux.HandleFunc("GET /feed/", s.feed)             // /feed/<token>.ics — без авторизации
	mux.HandleFunc("GET /api/catalog", s.catalog)    // публичный каталог групп
	mux.HandleFunc("POST /api/register", s.register) // публичная регистрация группы

	// защищённое
	mux.HandleFunc("GET /api/status", s.auth(s.status))
	mux.HandleFunc("GET /api/settings", s.auth(s.getSettings))
	mux.HandleFunc("PUT /api/settings", s.auth(s.putSettings))
	mux.HandleFunc("POST /api/sync", s.auth(s.sync))
	mux.HandleFunc("GET /api/mirror", s.auth(s.mirror))
	mux.HandleFunc("POST /api/mirror", s.auth(s.mirrorRun))
	mux.HandleFunc("GET /api/events", s.auth(s.events))
	mux.HandleFunc("GET /api/calendar", s.auth(s.calendar))
	mux.HandleFunc("GET /api/runs", s.auth(s.runs))
	mux.HandleFunc("GET /api/export/csv", s.auth(s.exportCSV))
	mux.HandleFunc("GET /api/subscriptions", s.auth(s.subscriptions))
	mux.HandleFunc("DELETE /api/subscriptions/{id}", s.auth(s.deleteSubscription))
	mux.HandleFunc("POST /api/subscriptions/{id}/token", s.auth(s.rotateSubToken))

	// SPA + ассеты
	mux.HandleFunc("/", s.static)

	return s.recover(s.basePath(mux))
}

// ─────────── middleware ───────────

func (s *Server) recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if e := recover(); e != nil {
				log.Printf("panic: %v", e)
				writeJSON(w, 500, map[string]string{"error": "internal error"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// Приложение само обслуживает свой префикс → stripPrefix на прокси НЕ нужен.
func (s *Server) basePath(next http.Handler) http.Handler {
	bp := s.env.BasePath
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" { // всегда доступен для healthcheck
			next.ServeHTTP(w, r)
			return
		}
		if bp == "" {
			next.ServeHTTP(w, r)
			return
		}
		switch {
		case r.URL.Path == bp:
			http.Redirect(w, r, bp+"/", http.StatusMovedPermanently)
		case strings.HasPrefix(r.URL.Path, bp+"/"):
			r2 := r.Clone(r.Context())
			r2.URL.Path = strings.TrimPrefix(r.URL.Path, bp)
			next.ServeHTTP(w, r2)
		default:
			http.Redirect(w, r, bp+"/", http.StatusFound)
		}
	})
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookieName)
		s.mu.Lock()
		exp, ok := s.sessions[cValue(c, err)]
		s.mu.Unlock()
		if !ok || time.Now().After(exp) {
			writeJSON(w, 401, map[string]string{"error": "unauthorized"})
			return
		}
		// простая CSRF-защита: мутации с телом только через JSON
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.ContentLength != 0 &&
			!strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			writeJSON(w, 415, map[string]string{"error": "application/json required"})
			return
		}
		next(w, r)
	}
}

func cValue(c *http.Cookie, err error) string {
	if err != nil || c == nil {
		return ""
	}
	return c.Value
}

func (s *Server) gc() {
	for range time.Tick(10 * time.Minute) {
		now := time.Now()
		s.mu.Lock()
		for k, v := range s.sessions {
			if now.After(v) {
				delete(s.sessions, k)
			}
		}
		for _, m := range []map[string][]time.Time{s.attempts, s.rl} {
			for k, ts := range m {
				keep := ts[:0]
				for _, t := range ts {
					if now.Sub(t) < 15*time.Minute {
						keep = append(keep, t)
					}
				}
				if len(keep) == 0 {
					delete(m, k)
				} else {
					m[k] = keep
				}
			}
		}
		s.mu.Unlock()
	}
}

// rateLimit: не более max обращений за 15 минут на ключ; регистрирует попытку.
func (s *Server) rateLimit(key string, max int) bool {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	ts := s.rl[key]
	keep := ts[:0]
	for _, t := range ts {
		if now.Sub(t) < 15*time.Minute {
			keep = append(keep, t)
		}
	}
	if len(keep) >= max {
		s.rl[key] = keep
		return false
	}
	s.rl[key] = append(keep, now)
	return true
}

// ─────────── auth handlers ───────────

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	s.mu.Lock()
	n := len(s.attempts[ip])
	s.mu.Unlock()
	if n >= 8 {
		writeJSON(w, 429, map[string]string{"error": "слишком много попыток, подождите 15 минут"})
		return
	}

	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad json"})
		return
	}
	if subtle.ConstantTimeCompare([]byte(body.Password), []byte(s.env.AdminPassword)) != 1 {
		s.mu.Lock()
		s.attempts[ip] = append(s.attempts[ip], time.Now())
		s.mu.Unlock()
		time.Sleep(700 * time.Millisecond)
		writeJSON(w, 401, map[string]string{"error": "неверный пароль"})
		return
	}

	buf := make([]byte, 32)
	rand.Read(buf)
	sid := hex.EncodeToString(buf)
	s.mu.Lock()
	s.sessions[sid] = time.Now().Add(7 * 24 * time.Hour)
	delete(s.attempts, ip)
	s.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: sid, Path: s.env.BasePath + "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure:  strings.HasPrefix(s.env.PublicBaseURL, "https://"),
		Expires: time.Now().Add(7 * 24 * time.Hour),
	})
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.mu.Lock()
		delete(s.sessions, c.Value)
		s.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: s.env.BasePath + "/", MaxAge: -1})
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(cookieName)
	s.mu.Lock()
	exp, ok := s.sessions[cValue(c, err)]
	s.mu.Unlock()
	writeJSON(w, 200, map[string]any{
		"authenticated": ok && time.Now().Before(exp),
		"basePath":      s.env.BasePath,
	})
}

// ─────────── static / SPA ───────────

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/")
	if strings.HasPrefix(p, "api/") {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if p != "" && p != "index.html" {
		full := filepath.Join(s.env.StaticDir, filepath.Clean("/"+p))
		if strings.HasPrefix(full, s.env.StaticDir) {
			if fi, err := os.Stat(full); err == nil && !fi.IsDir() {
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				http.ServeFile(w, r, full)
				return
			}
		}
	}
	if strings.HasPrefix(p, "assets/") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(s.index)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func clientIP(r *http.Request) string {
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		return strings.TrimSpace(strings.Split(v, ",")[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
