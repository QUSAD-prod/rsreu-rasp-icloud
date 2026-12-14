package syncer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/local/rsreu-schedule/internal/catalog"
	"github.com/local/rsreu-schedule/internal/config"
	"github.com/local/rsreu-schedule/internal/model"
	"github.com/local/rsreu-schedule/internal/rsreu"
	"github.com/local/rsreu-schedule/internal/store"
)

// зеркало коммитит обнаруженные недели: текущая — из первой страницы,
// пустые недели (каникулы) — как пустой коммит, без ошибок источника.
func TestMirrorGroupCommitsDiscoveredWeeks(t *testing.T) {
	page, err := os.ReadFile("../rsreu/testdata/week-2026-12-07.html")
	if err != nil {
		t.Fatal(err)
	}
	empty := []byte(`<html><body><select name="faculty"><option value="4">ФВТ</option></select></body></html>`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("date") == "" {
			w.Write(page)
			return
		}
		w.Write(empty)
	}))
	defer ts.Close()

	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	env := config.Env{DataDir: dir, Loc: time.UTC, SourceURL: ts.URL}
	s := New(env, st, catalog.New(st, ts.URL, "test"))
	client := rsreu.New(ts.URL, "test", 5*time.Second, 0)

	a, u, d, wok, wfail, ok := s.mirrorGroup(context.Background(), client, "4", "882", 0, mirrorScope{mode: "full"})
	if !ok {
		t.Fatal("группа должна была обработаться")
	}
	if a != 23 || u != 0 || d != 0 {
		t.Fatalf("added=%d updated=%d removed=%d, хочу 23/0/0", a, u, d)
	}
	if wok != 20 || wfail != 0 {
		t.Fatalf("weeks ok=%d fail=%d, хочу 20/0", wok, wfail)
	}
	_, total, err := st.Events(store.Filter{Faculty: "4", Group: "882"})
	if err != nil || total != 23 {
		t.Fatalf("в архиве %d (err %v), хочу 23", total, err)
	}
}

// считает запросы с date (отдельные недели), отдаёт фикстуру для страницы группы
// и пустую валидную неделю для остальных дат.
func fixtureServer(t *testing.T, page []byte, dated *atomic.Int64) *httptest.Server {
	t.Helper()
	empty := []byte(`<html><body><select name="faculty"><option value="4">ФВТ</option></select></body></html>`)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("date") == "" {
			w.Write(page)
			return
		}
		dated.Add(1)
		w.Write(empty)
	}))
}

func testService(t *testing.T, sourceURL string, st *store.Store) *Service {
	t.Helper()
	env := config.Env{DataDir: t.TempDir(), Loc: time.UTC, SourceURL: sourceURL}
	return New(env, st, catalog.New(st, sourceURL, "test"))
}

// инкрементальный проход не переспрашивает покрытые прошлые недели:
// текущая берётся со страницы группы, будущие и непокрытые — запросами.
func TestMirrorIncrementalSkipsCoveredPastWeeks(t *testing.T) {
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
	s := testService(t, ts.URL, st)
	client := rsreu.New(ts.URL, "test", 5*time.Second, 0)
	ctx := context.Background()

	if _, _, _, wok, _, ok := s.mirrorGroup(ctx, client, "4", "882", 0, mirrorScope{mode: "full"}); !ok || wok != 20 {
		t.Fatalf("полный проход: ok=%v weeks=%d", ok, wok)
	}
	weeks, selected := rsreu.WeekSelection(string(page))
	curMonday := rsreu.MondayOf(time.Now().In(time.UTC)).Format(model.DateFormat)
	wantDated, wantCommits := 0, 0
	for _, w := range weeks {
		if w >= curMonday && w != selected {
			wantDated++
		}
		if w >= curMonday {
			wantCommits++
		}
	}
	before := dated.Load()
	_, _, _, wok2, wfail2, ok2 := s.mirrorGroup(ctx, client, "4", "882", 0, mirrorScope{mode: "incremental"})
	if !ok2 || wfail2 != 0 {
		t.Fatalf("инкрементальный проход: ok=%v fail=%d", ok2, wfail2)
	}
	if got := int(dated.Load() - before); got != wantDated {
		t.Fatalf("запросов отдельных недель %d, хочу %d (только будущие)", got, wantDated)
	}
	if wok2 != wantCommits {
		t.Fatalf("недель закоммичено %d, хочу %d", wok2, wantCommits)
	}
}

// пробел в покрытии прошлой недели инкрементальный проход догоняет сам.
func TestMirrorIncrementalHealsGaps(t *testing.T) {
	page, err := os.ReadFile("../rsreu/testdata/week-2026-12-07.html")
	if err != nil {
		t.Fatal(err)
	}
	var dated atomic.Int64
	ts := fixtureServer(t, page, &dated)
	defer ts.Close()

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := testService(t, ts.URL, st)
	client := rsreu.New(ts.URL, "test", 5*time.Second, 0)

	weeks, selected := rsreu.WeekSelection(string(page))
	curMonday := rsreu.MondayOf(time.Now().In(time.UTC)).Format(model.DateFormat)
	gap := ""
	wantDated, wantCommits := 0, 0
	for _, w := range weeks {
		if w >= curMonday && w != selected {
			wantDated++
		}
		if w >= curMonday {
			wantCommits++
		}
		if w < curMonday {
			if gap == "" {
				gap = w // эту неделю оставляем непокрытой
				if w != selected {
					wantDated++
				}
				wantCommits++
				continue
			}
			ws, _ := time.ParseInLocation(model.DateFormat, w, time.UTC)
			if _, _, _, err := st.ReplaceWeek(nil, "4", "882", w, ws.AddDate(0, 0, 6).Format(model.DateFormat)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if gap == "" {
		t.Skip("в фикстуре нет прошлых недель относительно текущей даты")
	}
	_, _, _, wok, wfail, ok := s.mirrorGroup(context.Background(), client, "4", "882", 0, mirrorScope{mode: "incremental"})
	if !ok || wfail != 0 {
		t.Fatalf("ok=%v fail=%d", ok, wfail)
	}
	if got := int(dated.Load()); got != wantDated {
		t.Fatalf("запросов недель %d, хочу %d (будущие + пробел %s)", got, wantDated, gap)
	}
	if wok != wantCommits {
		t.Fatalf("коммитов %d, хочу %d", wok, wantCommits)
	}
	if !s.st.CoveredWeeks("4", "882")[gap] {
		t.Fatalf("пробел %s не закрыт", gap)
	}
}

func TestMirrorModeDecision(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := testService(t, "", st)
	now := time.Now().In(time.UTC)
	curMonday := rsreu.MondayOf(now).Format(model.DateFormat)
	ws, _ := time.ParseInLocation(model.DateFormat, curMonday, time.UTC)
	we := ws.AddDate(0, 0, 6).Format(model.DateFormat)

	if full, reason := s.mirrorMode(now); !full || reason != "БД пуста" {
		t.Fatalf("пустая БД: full=%v reason=%q", full, reason)
	}
	// покрыта текущая неделя → инкрементальный
	if _, _, _, err := st.ReplaceWeek(nil, "4", "882", curMonday, we); err != nil {
		t.Fatal(err)
	}
	if full, _ := s.mirrorMode(now); full {
		t.Fatal("свежая БД должна быть incremental")
	}
	// только старая неделя → полный
	st2, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	s2 := testService(t, "", st2)
	if _, _, _, err := st2.ReplaceWeek(nil, "4", "882", "2020-01-06", "2020-01-12"); err != nil {
		t.Fatal(err)
	}
	if full, reason := s2.mirrorMode(now); !full || reason != "БД отстала" {
		t.Fatalf("старая БД: full=%v reason=%q", full, reason)
	}
	// старая неделя, но проход был недавно (каникулы: источник не предлагает
	// текущую неделю) → инкрементальный, без вечного полного прохода
	st2.KVSet("mirror:last_ok", now.Format(time.RFC3339))
	if full, _ := s2.mirrorMode(now); full {
		t.Fatal("недавний успешный проход должен давать incremental")
	}
}

// полный проход пулом воркеров коммитит все группы и пишет прогресс.
func TestMirrorPassParallelWorkers(t *testing.T) {
	now := time.Now().In(time.UTC)
	cur := rsreu.MondayOf(now).Format(model.DateFormat)
	next := rsreu.MondayOf(now).AddDate(0, 0, 7).Format(model.DateFormat)
	catalogPage := fmt.Sprintf(`<html><body><select name="faculty"><option value="4">ФВТ</option></select>
		<div data-component="SelectAutocomplete" :options="[{&quot;value&quot;:882,&quot;label&quot;:&quot;447&quot;},{&quot;value&quot;:883,&quot;label&quot;:&quot;448&quot;},{&quot;value&quot;:884,&quot;label&quot;:&quot;449&quot;}]"></div>
		</body></html>`)
	groupPage := fmt.Sprintf(`<html><body><select name="faculty"><option value="4">ФВТ</option></select>
		<select name="date"><option value="%s">cur</option><option value="%s">next</option></select></body></html>`, cur, next)
	emptyWeek := `<html><body><select name="faculty"><option value="4">ФВТ</option></select></body></html>`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case q.Get("group") == "":
			fmt.Fprint(w, catalogPage)
		case q.Get("date") == "":
			fmt.Fprint(w, groupPage)
		default:
			fmt.Fprint(w, emptyWeek)
		}
	}))
	defer ts.Close()

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.InitSettings(model.Settings{RequestTimeoutSec: 5, Retries: 0, MirrorDelayMS: 0,
		MirrorWorkers: 4, MirrorEnabled: true, MirrorStart: "01:00", WindowBack: 30, WindowForward: 30})
	s := testService(t, ts.URL, st)

	s.MirrorPass("manual", []string{"4"}, MirrorOpts{})

	ms, _ := s.MirrorState()
	if ms.Running || ms.GroupsTotal != 3 || ms.GroupsDone != 3 || ms.GroupsFailed != 0 {
		t.Fatalf("прогресс: %+v", ms)
	}
	if ms.Mode != "full" || ms.Workers != 4 {
		t.Fatalf("режим/воркеры: %+v", ms)
	}
	if ms.WeeksOK != 6 {
		t.Fatalf("недель %d, хочу 6 (3 группы × 2 недели)", ms.WeeksOK)
	}
	if total, newest := st.CoverageSummary(); total != 6 || newest != next {
		t.Fatalf("покрытие %d/%s, хочу 6/%s", total, newest, next)
	}
	if _, ok := st.KVGet("mirror:last_ok"); !ok {
		t.Fatal("mirror:last_ok не записан")
	}
	if s.State().SourceState != "ok" {
		t.Fatalf("source_state=%s", s.State().SourceState)
	}
	// повторный проход — инкрементальный: прошлых недель нет, текущая+будущая
	// уже покрыты, но текущая и будущая переспрашиваются всегда
	s.MirrorPass("cron", []string{"4"}, MirrorOpts{})
	ms2, _ := s.MirrorState()
	if ms2.Mode != "incremental" {
		t.Fatalf("второй проход должен быть incremental: %+v", ms2)
	}
}

// сбой запроса → общая пауза 5 секунд и повтор.
func TestFetchRetryPausesAndRepeats(t *testing.T) {
	var hits atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(500)
			return
		}
		fmt.Fprint(w, "ok")
	}))
	defer ts.Close()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.InitSettings(model.DefaultSettings())
	s := testService(t, ts.URL, st)

	start := time.Now()
	v, err := fetchRetry(context.Background(), s, func() (string, error) {
		resp, err := http.Get(ts.URL)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			return "", fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		return string(b), nil
	})
	elapsed := time.Since(start)
	if err != nil || v != "ok" {
		t.Fatalf("v=%q err=%v", v, err)
	}
	if hits.Load() != 2 {
		t.Fatalf("попыток %d, хочу 2", hits.Load())
	}
	if elapsed < 5*time.Second {
		t.Fatalf("пауза не выдержана: %v", elapsed)
	}
}

// пауза общая: здоровый воркер тоже ждёт, пока другой словил сбой.
func TestFetchRetryPauseIsGlobal(t *testing.T) {
	var aHits atomic.Int64
	var aFailed, bRan atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a" && aHits.Add(1) == 1 {
			w.WriteHeader(500)
			return
		}
		fmt.Fprint(w, "ok")
	}))
	defer ts.Close()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.InitSettings(model.DefaultSettings())
	s := testService(t, ts.URL, st)

	get := func(path string, failed *atomic.Int64) func() (string, error) {
		return func() (string, error) {
			resp, err := http.Get(ts.URL + path)
			if err != nil {
				return "", err
			}
			defer resp.Body.Close()
			b, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != 200 {
				if failed != nil {
					failed.Store(time.Now().UnixNano())
				}
				return "", fmt.Errorf("HTTP %d", resp.StatusCode)
			}
			return string(b), nil
		}
	}
	done := make(chan error, 1)
	go func() {
		_, err := fetchRetry(context.Background(), s, get("/a", &aFailed))
		done <- err
	}()
	// ждём, пока A словит сбой и выставит общую паузу
	deadline := time.Now().Add(3 * time.Second)
	for aFailed.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if aFailed.Load() == 0 {
		t.Fatal("A не сбойнул")
	}
	_, err = fetchRetry(context.Background(), s, func() (string, error) {
		bRan.Store(time.Now().UnixNano())
		return get("/b", nil)()
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	gap := time.Duration(bRan.Load() - aFailed.Load())
	if gap < 4500*time.Millisecond {
		t.Fatalf("B не подождал общую паузу: %v", gap)
	}
}

// current: только текущая и будущие недели; прошлые пробелы НЕ догоняются.
func TestMirrorCurrentModeSkipsAllPast(t *testing.T) {
	page, err := os.ReadFile("../rsreu/testdata/week-2026-12-07.html")
	if err != nil {
		t.Fatal(err)
	}
	var dated atomic.Int64
	ts := fixtureServer(t, page, &dated)
	defer ts.Close()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := testService(t, ts.URL, st)
	client := rsreu.New(ts.URL, "test", 5*time.Second, 0)

	weeks, selected := rsreu.WeekSelection(string(page))
	curMonday := rsreu.MondayOf(time.Now().In(time.UTC)).Format(model.DateFormat)
	gap := ""
	wantDated, wantCommits := 0, 0
	for _, w := range weeks {
		if w < curMonday && gap == "" {
			gap = w // непокрытая прошлая — current не должен её трогать
			continue
		}
		ws, _ := time.ParseInLocation(model.DateFormat, w, time.UTC)
		if _, _, _, err := st.ReplaceWeek(nil, "4", "882", w, ws.AddDate(0, 0, 6).Format(model.DateFormat)); err != nil {
			t.Fatal(err)
		}
		if w >= curMonday && w != selected {
			wantDated++
		}
		if w >= curMonday {
			wantCommits++
		}
	}
	if gap == "" {
		t.Skip("в фикстуре нет прошлых недель относительно текущей даты")
	}
	_, _, _, wok, wfail, ok := s.mirrorGroup(context.Background(), client, "4", "882", 0, mirrorScope{mode: "current"})
	if !ok || wfail != 0 {
		t.Fatalf("ok=%v fail=%d", ok, wfail)
	}
	if got := int(dated.Load()); got != wantDated {
		t.Fatalf("запросов недель %d, хочу %d (только будущие)", got, wantDated)
	}
	if wok != wantCommits {
		t.Fatalf("коммитов %d, хочу %d", wok, wantCommits)
	}
	if s.st.CoveredWeeks("4", "882")[gap] {
		t.Fatalf("current догнал прошлый пробел %s", gap)
	}
}

// range: недели периода переспрашиваются, даже если уже покрыты; вне периода — нет.
func TestMirrorRangeModeRefetchesPeriod(t *testing.T) {
	page, err := os.ReadFile("../rsreu/testdata/week-2026-12-07.html")
	if err != nil {
		t.Fatal(err)
	}
	var dated atomic.Int64
	ts := fixtureServer(t, page, &dated)
	defer ts.Close()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := testService(t, ts.URL, st)
	client := rsreu.New(ts.URL, "test", 5*time.Second, 0)

	weeks, selected := rsreu.WeekSelection(string(page))
	curMonday := rsreu.MondayOf(time.Now().In(time.UTC)).Format(model.DateFormat)
	past := []string{}
	for _, w := range weeks {
		if w < curMonday {
			past = append(past, w)
		}
		ws, _ := time.ParseInLocation(model.DateFormat, w, time.UTC)
		if _, _, _, err := st.ReplaceWeek(nil, "4", "882", w, ws.AddDate(0, 0, 6).Format(model.DateFormat)); err != nil {
			t.Fatal(err)
		}
	}
	if len(past) < 2 {
		t.Skip("в фикстуре меньше двух прошлых недель относительно текущей даты")
	}
	from, to := past[0], past[1]
	wantDated, wantCommits := 0, 0
	for _, w := range weeks {
		ws, _ := time.ParseInLocation(model.DateFormat, w, time.UTC)
		if w <= to && ws.AddDate(0, 0, 6).Format(model.DateFormat) >= from {
			wantCommits++
			if w != selected {
				wantDated++
			}
		}
	}
	_, _, _, wok, wfail, ok := s.mirrorGroup(context.Background(), client, "4", "882", 0,
		mirrorScope{mode: "range", from: from, to: to})
	if !ok || wfail != 0 {
		t.Fatalf("ok=%v fail=%d", ok, wfail)
	}
	if got := int(dated.Load()); got != wantDated {
		t.Fatalf("запросов недель %d, хочу %d (период %s..%s)", got, wantDated, from, to)
	}
	if wok != wantCommits {
		t.Fatalf("коммитов %d, хочу %d", wok, wantCommits)
	}
}

// full: покрытые прошлые недели переспрашиваются заново.
func TestMirrorFullRefetchesCoveredPast(t *testing.T) {
	page, err := os.ReadFile("../rsreu/testdata/week-2026-12-07.html")
	if err != nil {
		t.Fatal(err)
	}
	var dated atomic.Int64
	ts := fixtureServer(t, page, &dated)
	defer ts.Close()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := testService(t, ts.URL, st)
	client := rsreu.New(ts.URL, "test", 5*time.Second, 0)

	weeks, selected := rsreu.WeekSelection(string(page))
	wantDated := 0
	for _, w := range weeks {
		ws, _ := time.ParseInLocation(model.DateFormat, w, time.UTC)
		if _, _, _, err := st.ReplaceWeek(nil, "4", "882", w, ws.AddDate(0, 0, 6).Format(model.DateFormat)); err != nil {
			t.Fatal(err)
		}
		if w != selected {
			wantDated++
		}
	}
	_, _, _, wok, wfail, ok := s.mirrorGroup(context.Background(), client, "4", "882", 0, mirrorScope{mode: "full"})
	if !ok || wfail != 0 {
		t.Fatalf("ok=%v fail=%d", ok, wfail)
	}
	if got := int(dated.Load()); got != wantDated {
		t.Fatalf("запросов недель %d, хочу %d (все кроме текущей со страницы)", got, wantDated)
	}
	if wok != len(weeks) {
		t.Fatalf("коммитов %d, хочу %d", wok, len(weeks))
	}
}

// HTTP 4xx не ретраим и не паузим.
func TestFetchRetryNoRetryOn4xx(t *testing.T) {
	var hits atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(404)
	}))
	defer ts.Close()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.InitSettings(model.DefaultSettings())
	s := testService(t, ts.URL, st)
	client := rsreu.New(ts.URL, "test", 5*time.Second, 0)

	start := time.Now()
	_, err = fetchRetry(context.Background(), s, func() (string, error) {
		return client.FetchGroupPage(context.Background(), "4", "882")
	})
	if !errors.Is(err, rsreu.ErrClientError) {
		t.Fatalf("err=%v, хочу ErrClientError", err)
	}
	if hits.Load() != 1 || time.Since(start) > 2*time.Second {
		t.Fatalf("4xx ретраился: hits=%d elapsed=%v", hits.Load(), time.Since(start))
	}
}
