package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/local/rsreu-schedule/internal/model"
	"github.com/local/rsreu-schedule/internal/rsreu"
)

func newToken() string {
	b := make([]byte, 20)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) subFeedURL(sub model.Subscription) (string, string) {
	httpURL := s.env.PublicBaseURL + "/feed/" + sub.Token + ".ics"
	return httpURL, "webcal://" + strings.TrimPrefix(strings.TrimPrefix(httpURL, "https://"), "http://")
}

// getCatalog: kv-кэш TTL 24ч, один поход за раз, при сбое — просроченный кэш.
func (s *Server) getCatalog(faculty string) (rsreu.CatalogCache, bool, error) {
	key := "catalog:" + faculty
	fresh := func() (rsreu.CatalogCache, bool) {
		if raw, ok := s.st.KVGet(key); ok {
			var c rsreu.CatalogCache
			if json.Unmarshal([]byte(raw), &c) == nil && len(c.Groups) > 0 && time.Since(c.FetchedAt) < 24*time.Hour {
				return c, true
			}
		}
		return rsreu.CatalogCache{}, false
	}
	if c, ok := fresh(); ok {
		return c, false, nil
	}
	s.catMu.Lock()
	defer s.catMu.Unlock()
	if c, ok := fresh(); ok {
		return c, false, nil
	}
	client := rsreu.New(s.env.SourceURL, s.env.UserAgent, 25*time.Second, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	faculties, groups, err := client.FetchCatalog(ctx, faculty)
	if err != nil {
		if raw, ok := s.st.KVGet(key); ok {
			var c rsreu.CatalogCache
			if json.Unmarshal([]byte(raw), &c) == nil && len(c.Groups) > 0 {
				return c, true, nil
			}
		}
		return rsreu.CatalogCache{}, false, err
	}
	c := rsreu.CatalogCache{FetchedAt: time.Now(), Faculties: faculties, Groups: groups}
	if b, err := json.Marshal(c); err == nil {
		s.st.KVSet(key, string(b))
	}
	if len(faculties) > 0 {
		if b, err := json.Marshal(faculties); err == nil {
			s.st.KVSet("catalog:faculties", string(b))
		}
	}
	return c, false, nil
}

func (s *Server) faculties() []rsreu.CatalogOption {
	if raw, ok := s.st.KVGet("catalog:faculties"); ok {
		var f []rsreu.CatalogOption
		if json.Unmarshal([]byte(raw), &f) == nil && len(f) > 0 {
			return f
		}
	}
	return rsreu.DefaultFaculties
}

func isDigits(v string) bool {
	if v == "" || len(v) > 6 {
		return false
	}
	for _, c := range v {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// GET /api/catalog?faculty=N — публично
func (s *Server) catalog(w http.ResponseWriter, r *http.Request) {
	if !s.rateLimit("catalog|"+clientIP(r), 30) {
		writeJSON(w, 429, map[string]string{"error": "слишком много запросов, подождите"})
		return
	}
	faculty := r.URL.Query().Get("faculty")
	if faculty == "" {
		writeJSON(w, 200, map[string]any{"faculties": s.faculties(), "groups": []rsreu.CatalogOption{}})
		return
	}
	if !isDigits(faculty) {
		writeJSON(w, 422, map[string]string{"error": "faculty должен быть числом"})
		return
	}
	c, stale, err := s.getCatalog(faculty)
	if err != nil {
		writeJSON(w, 502, map[string]string{"error": "каталог недоступен: " + err.Error()})
		return
	}
	faculties := s.faculties()
	if len(c.Faculties) > 0 {
		faculties = c.Faculties
	}
	writeJSON(w, 200, map[string]any{
		"faculties": faculties, "groups": c.Groups,
		"stale": stale, "fetched_at": c.FetchedAt.Format(time.RFC3339),
	})
}

// POST /api/register {faculty, group} — публично, одна ссылка на группу
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if !s.rateLimit("register|"+clientIP(r), 10) {
		writeJSON(w, 429, map[string]string{"error": "слишком много регистраций, подождите 15 минут"})
		return
	}
	var body struct {
		Faculty string `json:"faculty"`
		Group   string `json:"group"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad json"})
		return
	}
	body.Faculty = strings.TrimSpace(body.Faculty)
	body.Group = strings.TrimSpace(body.Group)
	if !isDigits(body.Faculty) || !isDigits(body.Group) {
		writeJSON(w, 422, map[string]string{"error": "faculty и group — числа из каталога"})
		return
	}
	c, _, err := s.getCatalog(body.Faculty)
	if err != nil {
		writeJSON(w, 502, map[string]string{"error": "каталог недоступен, попробуйте позже"})
		return
	}
	label := ""
	for _, g := range c.Groups {
		if strconv.Itoa(g.Value) == body.Group {
			label = g.Label
			break
		}
	}
	if label == "" {
		writeJSON(w, 422, map[string]string{"error": "группа не найдена в каталоге факультета"})
		return
	}
	sub, created, err := s.st.EnsureSubscription(body.Faculty, body.Group, label, newToken())
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	if created {
		s.svc.TriggerGroup(sub)
	}
	url, webcal := s.subFeedURL(sub)
	writeJSON(w, 200, map[string]any{
		"url": url, "webcal": webcal, "label": sub.Label,
		"faculty": sub.Faculty, "group": sub.Group, "created": created,
	})
}

// GET /api/subscriptions — админ
func (s *Server) subscriptions(w http.ResponseWriter, r *http.Request) {
	subs, err := s.st.Subscriptions()
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	counts, _ := s.st.EventCountsByGroup()
	out := make([]map[string]any, 0, len(subs))
	for _, sub := range subs {
		url, webcal := s.subFeedURL(sub)
		out = append(out, map[string]any{
			"id": sub.ID, "faculty": sub.Faculty, "group": sub.Group, "label": sub.Label,
			"token": sub.Token, "created_at": sub.CreatedAt, "last_sync_at": sub.LastSyncAt,
			"events": counts[sub.Faculty+"|"+sub.Group], "url": url, "webcal": webcal,
		})
	}
	writeJSON(w, 200, out)
}

// DELETE /api/subscriptions/{id} — админ; события остаются в архиве
func (s *Server) deleteSubscription(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad id"})
		return
	}
	subs, err := s.st.Subscriptions()
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	var target *model.Subscription
	for i := range subs {
		if subs[i].ID == id {
			target = &subs[i]
			break
		}
	}
	if target == nil {
		writeJSON(w, 404, map[string]string{"error": "подписка не найдена"})
		return
	}
	cfg := s.st.Settings()
	if target.Faculty == cfg.Faculty && target.Group == cfg.Group {
		writeJSON(w, 422, map[string]string{"error": "это группа админ-панели — сначала смените её в настройках"})
		return
	}
	if err := s.st.DeleteSubscription(id); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.svc.RemoveFeed(target.Faculty, target.Group)
	writeJSON(w, 200, map[string]any{"ok": true})
}
