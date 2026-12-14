package syncer

import (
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
)

// Run пересобирает фиды из БД и не ходит на источник.
func TestRunRebuildsFromDBWithoutSource(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("Run не должен ходить на источник: %s", r.URL)
	}))
	defer ts.Close()

	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.InitSettings(model.DefaultSettings())
	cur := rsreu.MondayOf(time.Now().In(time.UTC)).Format(model.DateFormat)
	ws, _ := time.ParseInLocation(model.DateFormat, cur, time.UTC)
	lessons := []model.Lesson{{Date: cur, Start: "08:10", End: "09:40", Kind: "Лек", Subject: "Матанализ", Slot: 0}}
	if _, _, _, err := st.ReplaceWeek(lessons, "4", "882", cur, ws.AddDate(0, 0, 6).Format(model.DateFormat)); err != nil {
		t.Fatal(err)
	}
	sub, _, err := st.EnsureSubscription("4", "882", "447", "tok-test")
	if err != nil {
		t.Fatal(err)
	}
	env := config.Env{DataDir: dir, Loc: time.UTC, SourceURL: ts.URL}
	s := New(env, st, catalog.New(st, ts.URL, "test"))

	s.Run("manual")

	data, err := os.ReadFile(s.FeedPath(sub.Faculty, sub.Group))
	if err != nil {
		t.Fatalf("фид не создан: %v", err)
	}
	if !strings.Contains(string(data), "Матанализ") || !strings.Contains(string(data), "Расписание 447") {
		t.Fatalf("фид неверный:\n%s", data)
	}
	runs, _ := st.Runs(1)
	if len(runs) != 1 || runs[0].Status != "success" || runs[0].Trigger != "manual" {
		t.Fatalf("runs: %+v", runs)
	}
}

// новая подписка на покрытую группу: фид сразу из БД, без источника.
func TestTriggerGroupFromCoverage(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("догон покрытой группы не должен ходить на источник: %s", r.URL)
	}))
	defer ts.Close()

	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.InitSettings(model.DefaultSettings())
	cur := rsreu.MondayOf(time.Now().In(time.UTC)).Format(model.DateFormat)
	ws, _ := time.ParseInLocation(model.DateFormat, cur, time.UTC)
	lessons := []model.Lesson{{Date: cur, Start: "08:10", End: "09:40", Kind: "Лек", Subject: "Физика", Slot: 0}}
	if _, _, _, err := st.ReplaceWeek(lessons, "4", "882", cur, ws.AddDate(0, 0, 6).Format(model.DateFormat)); err != nil {
		t.Fatal(err)
	}
	sub, _, err := st.EnsureSubscription("4", "882", "447", "tok-test")
	if err != nil {
		t.Fatal(err)
	}
	env := config.Env{DataDir: dir, Loc: time.UTC, SourceURL: ts.URL}
	s := New(env, st, catalog.New(st, ts.URL, "test"))

	s.TriggerGroup(sub)
	waitRegistration(t, s)
	data, err := os.ReadFile(s.FeedPath(sub.Faculty, sub.Group))
	if err != nil || !strings.Contains(string(data), "Физика") {
		t.Fatalf("фид не пересобран из БД: %v", err)
	}
}

// новая подписка на непокрытую группу: одиночный проход по источнику.
func TestTriggerGroupFetchesUncovered(t *testing.T) {
	page, err := os.ReadFile("../rsreu/testdata/week-2026-12-07.html")
	if err != nil {
		t.Fatal(err)
	}
	var dated atomic.Int64
	ts := fixtureServer(t, page, &dated)
	defer ts.Close()

	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.InitSettings(model.Settings{RequestTimeoutSec: 5, Retries: 0, MirrorDelayMS: 0,
		MirrorWorkers: 4, MirrorEnabled: true, MirrorStart: "01:00", WindowBack: 30, WindowForward: 30})
	sub, _, err := st.EnsureSubscription("4", "882", "447", "tok-test")
	if err != nil {
		t.Fatal(err)
	}
	env := config.Env{DataDir: dir, Loc: time.UTC, SourceURL: ts.URL}
	s := New(env, st, catalog.New(st, ts.URL, "test"))

	s.TriggerGroup(sub)
	waitRegistration(t, s)
	if _, total, _ := st.Events(store.Filter{Faculty: "4", Group: "882"}); total != 23 {
		t.Fatalf("событий %d, хочу 23", total)
	}
	if _, err := os.Stat(s.FeedPath(sub.Faculty, sub.Group)); err != nil {
		t.Fatalf("фид не создан: %v", err)
	}
	runs, _ := st.Runs(1)
	if len(runs) != 1 || runs[0].Trigger != "register" || runs[0].Status != "success" {
		t.Fatalf("runs: %+v", runs)
	}
}

// Первая записанная неделя больше не означает, что фид и журнал уже готовы.
func waitRegistration(t *testing.T, s *Service) {
	t.Helper()
	done := make(chan struct{})
	go func() { s.jobs.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		s.Stop()
		t.Fatal("не завершена фоновая регистрация")
	}
}
