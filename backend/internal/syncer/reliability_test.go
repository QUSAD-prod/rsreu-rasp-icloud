package syncer

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/local/rsreu-schedule/internal/model"
	"github.com/local/rsreu-schedule/internal/rsreu"
	"github.com/local/rsreu-schedule/internal/store"
)

func reliabilityStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := model.DefaultSettings()
	cfg.Retries = 0
	cfg.MirrorDelayMS = 0
	if err := st.InitSettings(cfg); err != nil {
		t.Fatal(err)
	}
	return st
}

const catalogHTML = `<select name="faculty"><option value="4">ФВТ</option></select>
<div data-component="SelectAutocomplete" :options='[{"value":882,"label":"447"},{"value":883,"label":"448"}]'></div>`

func groupHTML(date, subject string) string {
	text := fmt.Sprintf(`<select name="faculty"><option value="4">ФВТ</option></select><select name="date"><option selected value="%s">неделя</option></select>`, date)
	if subject != "" {
		text += `<table><tr><th>Время</th><th>Пн</th></tr><tr><td>08:10–09:45</td><td>Лек. ` + subject + `</td></tr></table>`
	}
	return text
}

func TestPartialWeekNeverReplacesLastGoodCalendar(t *testing.T) {
	st := reliabilityStore(t)
	monday := rsreu.MondayOf(time.Now().UTC())
	day := monday.Format(model.DateFormat)
	var broken atomic.Bool
	var okHits atomic.Int32
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("group") {
		case "":
			fmt.Fprint(w, catalogHTML)
		case "883":
			okHits.Add(1)
			fmt.Fprint(w, groupHTML(day, "Связь"))
		default:
			if broken.Load() {
				fmt.Fprint(w, groupHTML(day, ""))
				return
			}
			fmt.Fprint(w, groupHTML(day, "Теория графов"))
		}
	}))
	defer src.Close()
	svc := testService(t, src.URL, st)
	defer svc.Stop()
	sub, _, err := st.EnsureSubscription("4", "882", "447", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	svc.MirrorPass("cron", []string{"4"}, MirrorOpts{})
	path := svc.FeedPath(sub.Faculty, sub.Group)
	prev, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(prev), "Теория графов") {
		t.Fatalf("нет исходного расписания: %v", err)
	}
	lastOK := "2025-11-03T02:05:00Z"
	if err := st.KVSet("mirror:last_ok", lastOK); err != nil {
		t.Fatal(err)
	}
	broken.Store(true)
	svc.MirrorPass("cron", []string{"4"}, MirrorOpts{})
	ms, _ := svc.MirrorState()
	if ms.WeeksFailed != 1 || ms.GroupsFailed != 1 || svc.State().SourceState == "ok" {
		t.Errorf("сбой не отражён в статусе: %+v", ms)
	}
	if got, _ := st.KVGet("mirror:last_ok"); got != lastOK {
		t.Errorf("сбой затёр последний успех: %q", got)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != string(prev) {
		t.Errorf("потерян последний календарь: %v %s", err, data)
	}
	if events, err := st.Active(day, day, "4", "882"); err != nil || len(events) != 1 {
		t.Errorf("потеряны занятия: %v, %v", events, err)
	}
	if got := okHits.Load(); got != 2 {
		t.Fatalf("запросов рабочей группы: %d", got)
	}
}

func TestOutOfRangeWeekIsNotCommitted(t *testing.T) {
	st := reliabilityStore(t)
	lesson := model.Lesson{Date: "2026-09-30", Start: "18:50", End: "20:15", Subject: "Тест"}
	if _, _, _, err := st.ReplaceWeek([]model.Lesson{lesson}, "4", "882", "2026-10-05", "2026-10-11"); err == nil {
		t.Error("нельзя подменять неделю чужими датами")
	}
	if total, _ := st.CoverageSummary(); total != 0 {
		t.Errorf("ошибочно покрыто недель: %d", total)
	}
}

func TestRetryAfterRestartOnlyRepairsFailedWeeks(t *testing.T) {
	st := reliabilityStore(t)
	monday := rsreu.MondayOf(time.Now().UTC())
	day, next := monday.Format(model.DateFormat), monday.AddDate(0, 0, 7).Format(model.DateFormat)
	var healthyHits, groupHits, weekHits atomic.Int32
	var broken atomic.Bool
	broken.Store(true)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case q.Get("group") == "":
			fmt.Fprint(w, catalogHTML)
		case q.Get("group") == "883":
			healthyHits.Add(1)
			fmt.Fprint(w, groupHTML(day, "Связь"))
		case q.Get("date") == "":
			groupHits.Add(1)
			fmt.Fprint(w, strings.Replace(groupHTML(day, "Физика"), "</select><table>", `<option value="`+next+`">следующая</option></select><table>`, 1))
		case q.Get("date") == next:
			weekHits.Add(1)
			if broken.Load() {
				w.WriteHeader(503)
				return
			}
			fmt.Fprint(w, groupHTML(next, "Математика"))
		default:
			t.Errorf("лишняя неделя: %q", q.Get("date"))
		}
	}))
	defer src.Close()
	svc := testService(t, src.URL, st)
	sub, _, err := st.EnsureSubscription("4", "882", "447", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	svc.MirrorPass("cron", []string{"4"}, MirrorOpts{})
	ms, _ := svc.MirrorState()
	if ms.WeeksOK != 2 || ms.WeeksFailed != 1 || ms.GroupsFailed != 1 || svc.State().MirrorRetryAt == "" {
		t.Fatalf("нет автоповтора: %+v", ms)
	}
	if _, ok := st.KVGet("mirror:last_ok"); ok {
		t.Fatal("неполный проход отмечен полным")
	}
	svc.Stop()
	svc = New(svc.env, st, svc.cat)
	defer svc.Stop()
	if svc.State().SourceState != "partial" || svc.State().MirrorRetryAt == "" {
		t.Fatalf("потерян план повтора: %+v", svc.State())
	}
	svc.recoverDue(time.Now())
	if weekHits.Load() != 1 {
		t.Fatal("проигнорирована пауза перед повтором")
	}
	broken.Store(false)
	svc.recoverDue(time.Now().Add(6 * time.Minute))
	ms, _ = svc.MirrorState()
	if ms.Trigger != "retry" || ms.GroupsDone != 1 || ms.WeeksOK != 1 || ms.WeeksFailed != 0 || svc.State().MirrorRetryAt != "" || svc.State().SourceState != "ok" {
		t.Fatalf("не восстановлено: %+v %+v", ms, svc.State())
	}
	if healthyHits.Load() != 1 || groupHits.Load() != 2 || weekHits.Load() != 2 {
		t.Fatalf("неадресный повтор: %d/%d/%d", healthyHits.Load(), groupHits.Load(), weekHits.Load())
	}
	b, err := os.ReadFile(svc.FeedPath(sub.Faculty, sub.Group))
	if err != nil || strings.Count(string(b), "BEGIN:VEVENT") != 2 || !strings.Contains(string(b), "Математика") {
		t.Fatalf("фид: %v %s", err, b)
	}
	svc.recoverDue(time.Now().Add(12 * time.Hour))
	if weekHits.Load() != 2 {
		t.Fatal("лишний повтор после успеха")
	}
}

func TestRegistrationRecoversWithoutMissingWeeks(t *testing.T) {
	st := reliabilityStore(t)
	monday := rsreu.MondayOf(time.Now().UTC())
	day, next := monday.Format(model.DateFormat), monday.AddDate(0, 0, 7).Format(model.DateFormat)
	var broken atomic.Bool
	broken.Store(true)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("date") == "" {
			fmt.Fprint(w, strings.Replace(groupHTML(day, "Физика"), "</select><table>", `<option value="`+next+`">следующая</option></select><table>`, 1))
		} else if broken.Load() {
			w.WriteHeader(503)
		} else {
			fmt.Fprint(w, groupHTML(next, "Алгебра"))
		}
	}))
	defer src.Close()
	sub, _, err := st.EnsureSubscription("4", "882", "447", "registration")
	if err != nil {
		t.Fatal(err)
	}
	svc := testService(t, src.URL, st)
	svc.TriggerGroup(sub)
	svc.jobs.Wait()
	if svc.State().FeedRetryAt == "" {
		t.Fatal("не запланирована повторная загрузка")
	}
	svc.Stop()
	svc = New(svc.env, st, svc.cat)
	defer svc.Stop()
	if svc.State().FeedRetryAt == "" {
		t.Fatal("потеряна незавершенная регистрация после перезапуска")
	}
	broken.Store(false)
	svc.recoverDue(time.Now().Add(6 * time.Minute))
	if svc.State().FeedError != "" {
		t.Fatalf("регистрация не завершена: %+v", svc.State())
	}
	data, err := svc.ReadFeed(sub)
	if err != nil || strings.Count(string(data), "BEGIN:VEVENT") != 2 {
		t.Fatalf("фид: %v %s", err, data)
	}
}

func TestFeedWriteFailureRetriesOnlyLocalData(t *testing.T) {
	st := reliabilityStore(t)
	svc := testService(t, "", st)
	defer svc.Stop()
	sub, _, err := st.EnsureSubscription("4", "882", "447", "offline")
	if err != nil {
		t.Fatal(err)
	}
	monday := rsreu.MondayOf(time.Now().UTC())
	from, to := monday.Format(model.DateFormat), monday.AddDate(0, 0, 6).Format(model.DateFormat)
	if _, _, _, err := st.ReplaceWeek([]model.Lesson{{Date: from, Start: "10:00", End: "11:00", Subject: "Сети"}}, "4", "882", from, to); err != nil {
		t.Fatal(err)
	}
	path := svc.FeedPath("4", "882")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	svc.Run("manual")
	subs, _ := st.Subscriptions()
	if svc.State().FeedRetryAt == "" || subs[0].LastSyncAt != "" {
		t.Fatalf("сбой записи не замечен: %+v", svc.State())
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	svc.recoverDue(time.Now().Add(6 * time.Minute))
	data, err := os.ReadFile(svc.FeedPath(sub.Faculty, sub.Group))
	if err != nil || !strings.Contains(string(data), "Сети") || svc.State().FeedRetryAt != "" {
		t.Fatalf("автовосстановление: %v %+v", err, svc.State())
	}
}

func TestInterruptedStartupHonorsDisabledMirror(t *testing.T) {
	st := reliabilityStore(t)
	cfg := st.Settings()
	cfg.MirrorEnabled = false
	if err := st.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	if err := st.KVSet("mirror:state", `{"running":true,"mode":"full"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddRun(model.Run{Status: "running", Trigger: "register"}); err != nil {
		t.Fatal(err)
	}
	src := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("выключенное зеркало пошло к источнику")
	}))
	defer src.Close()
	svc := testService(t, src.URL, st)
	svc.Start()
	defer svc.Stop()
	svc.startup()
	svc.recoverDue(time.Now().Add(time.Hour))
	ms, _ := svc.MirrorState()
	if ms.Running || !ms.Interrupted || svc.State().MirrorRetryAt != "" {
		t.Fatalf("неверный статус %+v", ms)
	}
	runs, _ := st.Runs(10)
	for _, r := range runs {
		if r.Status == "running" {
			t.Fatal("зависшая запись в журнале")
		}
	}
}

func TestStopCancelsAnInFlightMirror(t *testing.T) {
	st := reliabilityStore(t)
	if err := st.KVSet("catalog:faculties", `[{"value":4,"label":"ФВТ"}]`); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 1)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("group") == "" {
			fmt.Fprint(w, catalogHTML)
			return
		}
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer src.Close()
	svc := testService(t, src.URL, st)
	if err := svc.TriggerMirror(MirrorOpts{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("проход не стартовал")
	}
	done := make(chan struct{})
	go func() { svc.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop не дождался отмены запросов")
	}
	ms, _ := svc.MirrorState()
	if ms.Running || !ms.Interrupted || svc.State().MirrorRetryAt == "" {
		t.Fatalf("прерванный проход без повтора %+v", ms)
	}
}

func TestIdenticalSlotsAreIdempotentAndConflictsRollBack(t *testing.T) {
	st := reliabilityStore(t)
	a := model.Lesson{Date: "2026-09-30", Start: "18:50", End: "20:15", Subject: "Системы"}
	b := a
	b.Subject = "Другая пара"
	if add, _, _, err := st.ReplaceWeek([]model.Lesson{a, a}, "4", "882", "2026-09-28", "2026-10-04"); err != nil || add != 1 {
		t.Fatalf("дубль: %v %d", err, add)
	}
	if _, _, _, err := st.ReplaceWeek([]model.Lesson{b, a}, "4", "882", "2026-09-28", "2026-10-04"); err == nil {
		t.Fatal("неоднозначный слот принят")
	}
	events, err := st.Active(a.Date, a.Date, "4", "882")
	if err != nil || len(events) != 1 || events[0].Subject != a.Subject || events[0].Sequence != 0 {
		t.Fatalf("частичная запись: %+v (%v)", events, err)
	}
}

func TestSameFeedIgnoresOnlyVolatileTimes(t *testing.T) {
	a := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:one\r\nDTSTAMP:20260901T121212Z\r\nLAST-MODIFIED:20260901T121212Z\r\nSEQUENCE:0\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	b := strings.ReplaceAll(a, "20260901", "20260909")
	if !sameFeed([]byte(a), []byte(b)) {
		t.Fatal("метки последнего обхода меняют фид")
	}
	if sameFeed([]byte(a), []byte(strings.ReplaceAll(b, "SEQUENCE:0", "SEQUENCE:1"))) {
		t.Fatal("пропущено изменение версии события")
	}
}

func TestStartupCatchesMissedNightWithFutureCoverage(t *testing.T) {
	st := reliabilityStore(t)
	now := time.Now().UTC()
	week := rsreu.MondayOf(now)
	next := week.AddDate(0, 0, 7)
	if _, _, _, err := st.ReplaceWeek(nil, "4", "882", next.Format(model.DateFormat), next.AddDate(0, 0, 6).Format(model.DateFormat)); err != nil {
		t.Fatal(err)
	}
	if err := st.KVSet("mirror:last_ok", now.Add(-48*time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if err := st.KVSet("catalog:faculties", `[{"value":4,"label":"ФВТ"}]`); err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("group") == "" {
			fmt.Fprint(w, catalogHTML)
			return
		}
		hits.Add(1)
		fmt.Fprint(w, groupHTML(week.Format(model.DateFormat), "История"))
	}))
	defer src.Close()
	svc := testService(t, src.URL, st)
	defer svc.Stop()
	svc.startup()
	if hits.Load() != 2 || svc.State().SourceState != "ok" {
		t.Fatalf("нет догона пропущенной ночи: %d %+v", hits.Load(), svc.State())
	}
	svc.startup()
	if hits.Load() != 2 {
		t.Fatal("повторный старт дублировал уже завершённый обход")
	}
	loc := time.FixedZone("MSK", 3*60*60)
	before := time.Date(2026, 12, 14, 0, 15, 0, 0, loc)
	if missedNightly(before, "01:00", "2026-12-13T01:00:00+03:00") {
		t.Fatal("раньше планового времени запуск не нужен")
	}
	if !missedNightly(before.Add(time.Hour), "01:00", "2026-12-13T01:00:00+03:00") {
		t.Fatal("пропущен сегодняшний слот")
	}
}
