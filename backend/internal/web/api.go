package web

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/local/rsreu-schedule/internal/model"
	"github.com/local/rsreu-schedule/internal/store"
	"github.com/local/rsreu-schedule/internal/syncer"
)

func (s *Server) feedURL() (string, string) {
	cfg := s.st.Settings()
	tok := cfg.FeedToken
	if subs, err := s.st.Subscriptions(); err == nil {
		for _, sub := range subs {
			if sub.Faculty == cfg.Faculty && sub.Group == cfg.Group {
				tok = sub.Token
				break
			}
		}
	}
	httpURL := s.env.PublicBaseURL + "/feed/" + tok + ".ics"
	return httpURL, "webcal://" + strings.TrimPrefix(strings.TrimPrefix(httpURL, "https://"), "http://")
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	cfg := s.st.Settings()
	now := time.Now().In(s.env.Loc)
	st, err := s.st.Stats(
		now.AddDate(0, 0, -cfg.WindowBack).Format(model.DateFormat),
		now.AddDate(0, 0, cfg.WindowForward).Format(model.DateFormat),
		now.Format(model.DateFormat), "", "")
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	runs, _ := s.st.Runs(5)
	subs, _ := s.st.Subscriptions()
	url, webcal := s.feedURL()
	writeJSON(w, 200, map[string]any{
		"settings":      cfg,
		"sync":          s.svc.State(),
		"stats":         st,
		"recent":        runs,
		"subscriptions": len(subs),
		"feed":          map[string]any{"url": url, "webcal": webcal},
		"env": map[string]any{
			"basePath": s.env.BasePath, "publicBaseUrl": s.env.PublicBaseURL,
			"timezone": s.env.TZName, "sourceUrl": s.env.SourceURL,
		},
		"server_time": now.Format(time.RFC3339),
	})
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.st.Settings())
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	cur := s.st.Settings()
	var in model.Settings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad json"})
		return
	}
	in.FeedToken = cur.FeedToken // токен меняется отдельным эндпоинтом
	if err := in.Normalize(); err != nil {
		writeJSON(w, 422, map[string]string{"error": err.Error()})
		return
	}
	// группа админки тоже должна иметь подписку (новая — с новым токеном)
	sub, _, err := s.st.EnsureSubscription(in.Faculty, in.Group, "", newToken())
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	in.FeedToken = sub.Token
	if err := s.st.SaveSettings(in); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	if err := s.svc.Reschedule(); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, in)
}

func (s *Server) rotateToken(w http.ResponseWriter, r *http.Request) {
	cfg := s.st.Settings()
	tok := newToken()
	if subs, err := s.st.Subscriptions(); err == nil {
		for _, sub := range subs {
			if sub.Faculty == cfg.Faculty && sub.Group == cfg.Group {
				if err := s.st.SetSubscriptionToken(sub.ID, tok); err != nil {
					writeJSON(w, 500, map[string]string{"error": err.Error()})
					return
				}
				break
			}
		}
	}
	cfg.FeedToken = tok
	if err := s.st.SaveSettings(cfg); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	url, webcal := s.feedURL()
	writeJSON(w, 200, map[string]any{"url": url, "webcal": webcal, "token": cfg.FeedToken})
}

func (s *Server) sync(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.Trigger(); err != nil {
		if errors.Is(err, syncer.ErrBusy) {
			writeJSON(w, 409, map[string]string{"error": "прогон уже выполняется"})
			return
		}
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 202, map[string]any{"started": true})
}

func parseFilter(r *http.Request) store.Filter {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	return store.Filter{
		From: q.Get("from"), To: q.Get("to"), Q: q.Get("q"), Kind: q.Get("kind"),
		Faculty: q.Get("faculty"), Group: q.Get("group"),
		IncludeRemoved: q.Get("removed") == "1",
		Limit:          limit, Offset: offset,
	}
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	f := parseFilter(r)
	items, total, err := s.st.Events(f)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"items": items, "total": total, "limit": f.Limit, "offset": f.Offset})
}

func (s *Server) runs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	runs, err := s.st.Runs(limit)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, runs)
}

func (s *Server) exportCSV(w http.ResponseWriter, r *http.Request) {
	f := parseFilter(r)
	f.Limit, f.Offset = 500, 0
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="rsreu-archive.csv"`)
	w.Write([]byte{0xEF, 0xBB, 0xBF}) // BOM для Excel
	cw := csv.NewWriter(w)
	cw.Write([]string{"Дата", "Начало", "Конец", "Тип", "Предмет", "Подгруппа", "Преподаватель", "Аудитория", "Актуально", "Удалено"})
	for {
		items, _, err := s.st.Events(f)
		if err != nil || len(items) == 0 {
			break
		}
		for _, e := range items {
			active := "да"
			if !e.Active {
				active = "нет"
			}
			cw.Write([]string{e.Date, e.Start, e.End, e.Kind, e.Subject, e.Subgroup, e.Teacher, e.Room, active, e.RemovedAt})
		}
		cw.Flush()
		if len(items) < f.Limit {
			break
		}
		f.Offset += f.Limit
	}
	cw.Flush()
}

// GET /feed/<token>.ics — публичная подписка для Apple Calendar
func (s *Server) feed(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/feed/")
	if !strings.HasSuffix(name, ".ics") {
		http.NotFound(w, r)
		return
	}
	token := strings.TrimSuffix(name, ".ics")
	sub, ok := s.st.SubscriptionByToken(token)
	if !ok {
		http.NotFound(w, r) // не раскрываем существование фида
		return
	}
	path, tag := s.svc.ICSFor(sub.Faculty, sub.Group)
	data, err := os.ReadFile(path)
	if err != nil {
		// отдаём пустой валидный календарь, чтобы подписка не ломалась
		w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
		w.Write([]byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//rsreu-schedule//RU\r\nEND:VCALENDAR\r\n"))
		return
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="rsreu.ics"`)
	w.Header().Set("Cache-Control", "public, max-age=300")
	if tag != "" {
		w.Header().Set("ETag", tag)
	}
	if fi, err := os.Stat(path); err == nil {
		w.Header().Set("Last-Modified", fi.ModTime().UTC().Format(http.TimeFormat))
	}
	if match := r.Header.Get("If-None-Match"); tag != "" && match != "" && strings.Contains(match, tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Write(data)
}
