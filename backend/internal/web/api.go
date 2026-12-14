package web

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/local/rsreu-schedule/internal/model"
	"github.com/local/rsreu-schedule/internal/store"
	"github.com/local/rsreu-schedule/internal/syncer"
)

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
	labels := s.st.GroupLabels()
	for i := range runs {
		runs[i].Label = labels[runs[i].Faculty+"|"+runs[i].Group]
	}
	subs, _ := s.st.Subscriptions()
	ms, _ := s.svc.MirrorState()
	writeJSON(w, 200, map[string]any{
		"settings":      cfg,
		"sync":          s.svc.State(),
		"stats":         st,
		"recent":        runs,
		"subscriptions": len(subs),
		"mirror":        ms,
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
	var in model.Settings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad json"})
		return
	}
	if err := in.Normalize(); err != nil {
		writeJSON(w, 422, map[string]string{"error": err.Error()})
		return
	}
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

func enrichLabels(items []model.Event, labels map[string]string) {
	for i := range items {
		if len(items[i].Groups) > 0 {
			for j := range items[i].Groups {
				g := &items[i].Groups[j]
				g.Label = labels[g.Faculty+"|"+g.Group]
			}
			continue
		}
		items[i].Label = labels[items[i].Faculty+"|"+items[i].Group]
	}
}

// groupColumn — колонка «Группа» для CSV: одиночная «447 (id: 882)» или
// объединённая «447, 448 (id: 882, 883)».
func groupColumn(e model.Event) string {
	if len(e.Groups) > 0 {
		labels := make([]string, 0, len(e.Groups))
		ids := make([]string, 0, len(e.Groups))
		for _, g := range e.Groups {
			if g.Label != "" {
				labels = append(labels, g.Label)
			}
			ids = append(ids, g.Group)
		}
		if len(labels) > 0 {
			return strings.Join(labels, ", ") + " (id: " + strings.Join(ids, ", ") + ")"
		}
		return "(id: " + strings.Join(ids, ", ") + ")"
	}
	if e.Label != "" {
		return e.Label + " (id: " + e.Group + ")"
	}
	return "(id: " + e.Group + ")"
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	f := parseFilter(r)
	items, total, err := s.st.Events(f)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	enrichLabels(items, s.st.GroupLabels())
	writeJSON(w, 200, map[string]any{"items": items, "total": total, "limit": f.Limit, "offset": f.Offset})
}

// GET /api/calendar — агрегаты по дням для календарной сетки
func (s *Server) calendar(w http.ResponseWriter, r *http.Request) {
	f := parseFilter(r)
	days, total, err := s.st.Calendar(f, 4)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	labels := s.st.GroupLabels()
	for i := range days {
		enrichLabels(days[i].Items, labels)
	}
	writeJSON(w, 200, map[string]any{"days": days, "total": total})
}

func (s *Server) runs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	runs, err := s.st.Runs(limit)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	labels := s.st.GroupLabels()
	for i := range runs {
		runs[i].Label = labels[runs[i].Faculty+"|"+runs[i].Group]
	}
	writeJSON(w, 200, runs)
}

func (s *Server) exportCSV(w http.ResponseWriter, r *http.Request) {
	f := parseFilter(r)
	f.Limit, f.Offset = 500, 0
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="rsreu-archive.csv"`)
	w.Write([]byte{0xEF, 0xBB, 0xBF}) // BOM для Excel
	labels := s.st.GroupLabels()
	cw := csv.NewWriter(w)
	cw.Write([]string{"Дата", "Начало", "Конец", "Тип", "Предмет", "Подгруппа", "Преподаватель", "Аудитория", "Группа", "Актуально", "Удалено"})
	for {
		items, _, err := s.st.Events(f)
		if err != nil {
			log.Printf("CSV: %v", err)
			break
		}
		if len(items) == 0 {
			break
		}
		enrichLabels(items, labels)
		for _, e := range items {
			active := "да"
			if !e.Active {
				active = "нет"
			}
			cw.Write([]string{e.Date, e.Start, e.End, e.Kind, e.Subject, e.Subgroup, e.Teacher, e.Room, groupColumn(e), active, e.RemovedAt})
		}
		cw.Flush()
		if len(items) < f.Limit {
			break
		}
		f.Offset += f.Limit
	}
	cw.Flush()
}

// GET /api/mirror — прогресс и история проходов зеркала
func (s *Server) mirror(w http.ResponseWriter, r *http.Request) {
	st, hist := s.svc.MirrorState()
	writeJSON(w, 200, map[string]any{"state": st, "history": hist})
}

// POST /api/mirror — ручной проход: {mode: full|current|range, from, to}.
// Пустое тело → авто (full/incremental по покрытию БД).
func (s *Server) mirrorRun(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mode string `json:"mode"`
		From string `json:"from"`
		To   string `json:"to"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]string{"error": "bad json"})
			return
		}
	}
	switch in.Mode {
	case "", "full", "current":
	case "range":
		from, err1 := time.Parse(model.DateFormat, in.From)
		to, err2 := time.Parse(model.DateFormat, in.To)
		if err1 != nil || err2 != nil || from.After(to) {
			writeJSON(w, 422, map[string]string{"error": "период: нужны даты from и to (ГГГГ-ММ-ДД), from не позже to"})
			return
		}
	default:
		writeJSON(w, 422, map[string]string{"error": "неизвестный режим: full, current или range"})
		return
	}
	if err := s.svc.TriggerMirror(syncer.MirrorOpts{Mode: in.Mode, From: in.From, To: in.To}); err != nil {
		writeJSON(w, 409, map[string]string{"error": "проход зеркала уже выполняется"})
		return
	}
	writeJSON(w, 202, map[string]any{"started": true})
}

// GET /feed/<token>.ics — публичная подписка для Apple Calendar
func (s *Server) feed(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/feed/")
	if !strings.HasSuffix(name, ".ics") {
		http.NotFound(w, r)
		return
	}
	token := strings.TrimSuffix(name, ".ics")
	sub, err := s.st.LookupSubscription(token)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r) // не раскрываем существование фида
		return
	}
	unavailable := func() {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Retry-After", "60")
		http.Error(w, "календарь временно недоступен", http.StatusServiceUnavailable)
	}
	if err != nil {
		log.Printf("ICS: поиск подписки: %v", err)
		unavailable()
		return
	}
	data, err := s.svc.ReadFeed(sub)
	if err != nil {
		log.Printf("ICS: %v", err)
		unavailable()
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="rsreu.ics"`)
	tag := sha256.Sum256(data)
	w.Header().Set("ETag", fmt.Sprintf(`"%x"`, tag))
	http.ServeContent(w, r, "rsreu.ics", time.Time{}, bytes.NewReader(data))
}
