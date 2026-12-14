package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/local/rsreu-schedule/internal/catalog"
	"github.com/local/rsreu-schedule/internal/config"
	"github.com/local/rsreu-schedule/internal/model"
	"github.com/local/rsreu-schedule/internal/rsreu"
	"github.com/local/rsreu-schedule/internal/store"
	"github.com/local/rsreu-schedule/internal/syncer"
)

func TestCalendarHTTPRecoversFromLostFileAndStoreError(t *testing.T) {
	env := config.Env{DataDir: t.TempDir(), Loc: time.UTC, BasePath: "/schedule"}
	st, err := store.Open(env.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sub, _, err := st.EnsureSubscription("4", "882", "447", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	monday := rsreu.MondayOf(time.Now().UTC())
	from, to := monday.Format(model.DateFormat), monday.AddDate(0, 0, 6).Format(model.DateFormat)
	l := model.Lesson{Date: from, Start: "18:50", End: "20:15", Subject: "Тест"}
	if _, _, _, err := st.ReplaceWeek([]model.Lesson{l}, "4", "882", from, to); err != nil {
		t.Fatal(err)
	}
	svc := syncer.New(env, st, nil)
	defer svc.Stop()
	svc.Run("manual")
	s := Server{env: env, st: st, svc: svc}
	handler := s.Handler()
	get := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/schedule/feed/fixture.ics", nil))
		return w
	}
	initial := get()
	if initial.Code != 200 || !strings.Contains(initial.Body.String(), "SUMMARY:Тест") {
		t.Fatalf("исходный фид: %d %s", initial.Code, initial.Body)
	}
	path := svc.FeedPath(sub.Faculty, sub.Group)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if w := get(); w.Code != 200 || w.Body.String() != initial.Body.String() {
		t.Errorf("потерянный файл не восстановлен: %d %s", w.Code, w.Body)
	}
	if err := os.WriteFile(path, []byte("BEGIN:VCALENDAR\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if w := get(); w.Code != 200 || w.Body.String() != initial.Body.String() {
		t.Errorf("оборванный файл не восстановлен: %d %s", w.Code, w.Body)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	health := httptest.NewRecorder()
	handler.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if health.Code != 503 {
		t.Errorf("healthcheck пропустил закрытую БД: %d", health.Code)
	}
	if w := get(); w.Code != 503 || w.Header().Get("Retry-After") == "" {
		t.Errorf("при недоступной БД нужен временный отказ, не 404: %d", w.Code)
	}
}

// Проверяется тот же путь, которым пользуются сайт, Apple Calendar и панель:
// каталог → регистрация → ICS → обновление → календарная сетка / CSV.
func TestJoinToCalendarAndArchive(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		t.Fatal(err)
	}
	week := rsreu.MondayOf(time.Now().In(loc)).Format(model.DateFormat)
	var changed atomic.Bool
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("group") == "" {
			fmt.Fprint(w, `<select name="faculty"><option value="4">ФВТ</option></select>
      <div data-component="SelectAutocomplete" :options='[{"value":882,"label":"447"}]'></div>`)
			return
		}
		subject := "Тестовые системы"
		if changed.Load() {
			subject = "Тестовые структуры"
		}
		fmt.Fprintf(w, `<select name="date"><option selected value="%s">неделя</option></select>
   <table><tr><th>Время</th><th>Пн</th></tr><tr><td>18:50 – 20:15</td><td>Лек. %s</td></tr></table>`, week, subject)
	}))
	defer src.Close()
	env := config.Env{Loc: loc, TZName: "Europe/Moscow", DataDir: t.TempDir(), BasePath: "/schedule", PublicBaseURL: "http://calendar.test/schedule", SourceURL: src.URL, AdminPassword: "local-test-only"}
	st, err := store.Open(env.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := model.DefaultSettings()
	cfg.Retries = 0
	if err = st.InitSettings(cfg); err != nil {
		t.Fatal(err)
	}
	cat := catalog.New(st, src.URL, "test")
	svc := syncer.New(env, st, cat)
	defer svc.Stop()
	s := Server{env: env, st: st, cat: cat, svc: svc, sessions: map[string]time.Time{}, attempts: map[string][]time.Time{}, rl: map[string][]time.Time{}}
	handler := s.Handler()
	var cookie *http.Cookie
	call := func(method, path, payload string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/schedule"+path, strings.NewReader(payload))
		if payload != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("%s %s → %d %s", method, path, rec.Code, rec.Body)
		}
		return rec
	}
	if rec := call("GET", "/api/catalog?faculty=4", ""); !strings.Contains(rec.Body.String(), "447") {
		t.Fatal("нет тестовой группы")
	}
	register := func() string {
		rec := call("POST", "/api/register", `{"faculty":"4","group":"882"}`)
		var data struct{ URL, Webcal string }
		if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(data.URL, env.PublicBaseURL+"/feed/") || data.Webcal != strings.Replace(data.URL, "http:", "webcal:", 1) {
			t.Fatalf("ссылки: %+v", data)
		}
		return strings.TrimPrefix(data.URL, env.PublicBaseURL)
	}
	path := register()
	deadline := time.Now().Add(4 * time.Second)
	var ics string
	for time.Now().Before(deadline) {
		ics = call("GET", path, "").Body.String()
		subs, _ := st.Subscriptions()
		if strings.Contains(ics, "Тестовые системы") && len(subs) == 1 && subs[0].LastSyncAt != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	uid := (model.Lesson{Date: week, Start: "18:50"}).UID("4", "882")
	if !strings.Contains(ics, "UID:"+uid) || !strings.Contains(ics, "DTSTART;TZID=Europe/Moscow:"+strings.ReplaceAll(week, "-", "")+"T185000") || !strings.Contains(ics, "SEQUENCE:0") {
		t.Fatalf("первый календарь: %s", ics)
	}
	if register() != path {
		t.Fatal("повторная регистрация сменила ссылку")
	}
	changed.Store(true)
	svc.MirrorPass("manual", []string{"4"}, syncer.MirrorOpts{})
	newer := call("GET", path, "")
	if text := newer.Body.String(); strings.Count(text, "BEGIN:VEVENT") != 1 || !strings.Contains(text, "UID:"+uid) || !strings.Contains(text, "SEQUENCE:1") || !strings.Contains(text, "Тестовые структуры") {
		t.Fatalf("обновлённый календарь: %s", text)
	}
	svc.MirrorPass("manual", []string{"4"}, syncer.MirrorOpts{})
	if same := call("GET", path, ""); same.Header().Get("ETag") != newer.Header().Get("ETag") {
		t.Error("идентичное расписание изменило ETag")
	}
	login := call("POST", "/api/login", `{"password":"local-test-only"}`)
	cookie = login.Result().Cookies()[0]
	params := "?faculty=4&group=882&from=" + week + "&to=" + week
	for _, route := range []string{"/api/calendar", "/api/events", "/api/export/csv"} {
		rec := call("GET", route+params, "")
		needle := `"subject":"Тестовые структуры"`
		if route == "/api/export/csv" {
			needle = "Тестовые структуры"
		}
		if strings.Count(rec.Body.String(), needle) != 1 || !strings.Contains(rec.Body.String(), "447") {
			t.Errorf("%s: %s", route, rec.Body)
		}
	}
	status := call("GET", "/api/status", "")
	if !strings.Contains(status.Body.String(), `"source_state":"ok"`) {
		t.Errorf("статус: %s", status.Body)
	}
}
