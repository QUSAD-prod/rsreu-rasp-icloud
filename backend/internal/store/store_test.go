package store

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/local/rsreu-schedule/internal/model"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.InitSettings(model.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	return st
}

func lesson(date, start, subject string, slot int) model.Lesson {
	return model.Lesson{Date: date, Start: start, End: "09:45", Kind: "Лек", Subject: subject, Slot: slot}
}

func TestReplaceWeekGroupIsolation(t *testing.T) {
	st := openTest(t)
	a := []model.Lesson{lesson("2026-12-07", "08:10", "Матан", 0)}
	b := []model.Lesson{lesson("2026-12-07", "08:10", "Физика", 0)}

	if _, _, _, err := st.ReplaceWeek(a, "4", "882", "2026-12-07", "2026-12-13"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.ReplaceWeek(b, "4", "883", "2026-12-07", "2026-12-13"); err != nil {
		t.Fatal(err)
	}

	// неделя группы 882 опустела — события 883 не должны быть сняты
	_, _, rem, err := st.ReplaceWeek(nil, "4", "882", "2026-12-07", "2026-12-13")
	if err != nil {
		t.Fatal(err)
	}
	if rem != 1 {
		t.Fatalf("removed=%d, want 1", rem)
	}
	items, total, err := st.Events(Filter{Faculty: "4", Group: "883"})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || !items[0].Active || items[0].Subject != "Физика" {
		t.Fatalf("группа 883 пострадала: total=%d items=%+v", total, items)
	}
	items, total, _ = st.Events(Filter{Faculty: "4", Group: "882", IncludeRemoved: true})
	if total != 1 || items[0].Active {
		t.Fatalf("882 должна быть снята: total=%d items=%+v", total, items)
	}

	// повторный возврат той же пары оживляет её без дубля
	add, _, _, err := st.ReplaceWeek(a, "4", "882", "2026-12-07", "2026-12-13")
	if err != nil {
		t.Fatal(err)
	}
	if add != 1 {
		t.Fatalf("add=%d, want 1 (reactivation)", add)
	}
	_, total, _ = st.Events(Filter{Faculty: "4", Group: "882", IncludeRemoved: true})
	if total != 1 {
		t.Fatalf("дубль при возврате пары: total=%d", total)
	}
}

func TestReplaceWeekSequence(t *testing.T) {
	st := openTest(t)
	l := lesson("2026-12-07", "08:10", "Матан", 0)
	st.ReplaceWeek([]model.Lesson{l}, "4", "882", "2026-12-07", "2026-12-13")
	l.Room = "ауд. 100"
	_, upd, _, err := st.ReplaceWeek([]model.Lesson{l}, "4", "882", "2026-12-07", "2026-12-13")
	if err != nil || upd != 1 {
		t.Fatalf("upd=%d err=%v, want 1", upd, err)
	}
	items, _, _ := st.Events(Filter{Group: "882"})
	if items[0].Sequence != 1 {
		t.Fatalf("sequence=%d, want 1", items[0].Sequence)
	}
}

func TestEnsureSubscriptionIdempotent(t *testing.T) {
	st := openTest(t)
	s1, created, err := st.EnsureSubscription("4", "882", "447", "tok-1")
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	s2, created, err := st.EnsureSubscription("4", "882", "447", "tok-2")
	if err != nil || created {
		t.Fatalf("повторная регистрация должна вернуть существующую: created=%v err=%v", created, err)
	}
	if s2.Token != s1.Token || s2.ID != s1.ID {
		t.Fatalf("токен изменился: %q → %q", s1.Token, s2.Token)
	}
	got, ok := st.SubscriptionByToken("tok-1")
	if !ok || got.ID != s1.ID {
		t.Fatal("SubscriptionByToken не нашёл")
	}
	if _, ok := st.SubscriptionByToken("nope"); ok {
		t.Fatal("чужой токен найден")
	}
	if err := st.DeleteSubscription(s1.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.SubscriptionByToken("tok-1"); ok {
		t.Fatal("подписка не удалилась")
	}
}

func TestCalendarAggregates(t *testing.T) {
	st := openTest(t)
	lessons := []model.Lesson{
		lesson("2026-12-07", "08:10", "Матан", 0),
		lesson("2026-12-07", "09:55", "Физика", 0),
		lesson("2026-12-07", "11:40", "Химия", 0),
		lesson("2026-12-07", "13:35", "Биология", 0),
		lesson("2026-12-07", "15:20", "История", 0),
		lesson("2026-12-08", "08:10", "Матан", 0),
	}
	if _, _, _, err := st.ReplaceWeek(lessons, "4", "882", "2026-12-07", "2026-12-13"); err != nil {
		t.Fatal(err)
	}
	days, total, err := st.Calendar(Filter{From: "2026-12-01", To: "2026-12-31"}, 4)
	if err != nil || total != 6 {
		t.Fatalf("total=%d err=%v", total, err)
	}
	if len(days) != 2 {
		t.Fatalf("дней %d, хочу 2", len(days))
	}
	if days[0].Date != "2026-12-07" || days[0].Total != 5 || len(days[0].Items) != 4 {
		t.Fatalf("агрегат дня: %+v", days[0])
	}
	if days[0].Items[0].Subject != "Матан" {
		t.Fatalf("sample не по времени: %+v", days[0].Items[0])
	}
}

func TestGroupLabels(t *testing.T) {
	st := openTest(t)
	st.EnsureSubscription("4", "882", "447", "tok")
	st.KVSet("catalog:4", `{"groups":[{"value":883,"label":"448"}]}`)
	labels := st.GroupLabels()
	if labels["4|882"] != "447" || labels["4|883"] != "448" {
		t.Fatalf("labels: %v", labels)
	}
}

func TestMigrateOldSchemaBackfill(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "schedule.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	old := `
	CREATE TABLE kv (key TEXT PRIMARY KEY, value TEXT NOT NULL);
	CREATE TABLE events (
	  id INTEGER PRIMARY KEY AUTOINCREMENT, uid TEXT NOT NULL UNIQUE,
	  date TEXT NOT NULL, start_time TEXT NOT NULL, end_time TEXT NOT NULL,
	  kind TEXT DEFAULT '', subject TEXT DEFAULT '', subgroup TEXT DEFAULT '',
	  teacher TEXT DEFAULT '', room TEXT DEFAULT '', raw TEXT DEFAULT '',
	  hash TEXT NOT NULL, sequence INTEGER NOT NULL DEFAULT 0,
	  first_seen TEXT NOT NULL, last_seen TEXT NOT NULL, removed_at TEXT,
	  is_active INTEGER NOT NULL DEFAULT 1
	);
	CREATE TABLE runs (
	  id INTEGER PRIMARY KEY AUTOINCREMENT, started_at TEXT NOT NULL, finished_at TEXT,
	  status TEXT NOT NULL, trigger TEXT NOT NULL DEFAULT '', message TEXT NOT NULL DEFAULT '',
	  weeks_ok INTEGER NOT NULL DEFAULT 0, weeks_failed INTEGER NOT NULL DEFAULT 0,
	  added INTEGER NOT NULL DEFAULT 0, updated INTEGER NOT NULL DEFAULT 0, removed INTEGER NOT NULL DEFAULT 0
	);`
	if _, err := db.Exec(old); err != nil {
		t.Fatal(err)
	}
	db.Exec(`INSERT INTO kv(key,value) VALUES('settings','{"faculty":"4","group":"882"}')`)
	db.Exec(`INSERT INTO events(uid,date,start_time,end_time,hash,first_seen,last_seen)
		VALUES('old-uid','2026-12-07','08:10','09:45','h','t','t')`)
	db.Close()

	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	items, total, err := st.Events(Filter{Faculty: "4", Group: "882", IncludeRemoved: true})
	if err != nil || total != 1 {
		t.Fatalf("backfill не сработал: total=%d err=%v", total, err)
	}
	if items[0].UID != "old-uid" {
		t.Fatalf("потеряна старая строка: %+v", items[0])
	}
}

func TestReplaceWeekRecordsCoverage(t *testing.T) {
	st := openTest(t)
	if _, _, _, err := st.ReplaceWeek([]model.Lesson{lesson("2026-12-07", "08:10", "Матан", 0)},
		"4", "882", "2026-12-07", "2026-12-13"); err != nil {
		t.Fatal(err)
	}
	cov := st.CoveredWeeks("4", "882")
	if !cov["2026-12-07"] || len(cov) != 1 {
		t.Fatalf("покрытие: %v", cov)
	}
	total, newest := st.CoverageSummary()
	if total != 1 || newest != "2026-12-07" {
		t.Fatalf("summary=%d/%s, хочу 1/2026-12-07", total, newest)
	}
	// пустая неделя (каникулы) тоже покрывается
	if _, _, _, err := st.ReplaceWeek(nil, "4", "882", "2026-12-14", "2026-12-20"); err != nil {
		t.Fatal(err)
	}
	total, newest = st.CoverageSummary()
	if total != 2 || newest != "2026-12-14" {
		t.Fatalf("после пустой недели summary=%d/%s, хочу 2/2026-12-14", total, newest)
	}
	// повторный коммит той же недели не плодит строк
	if _, _, _, err := st.ReplaceWeek(nil, "4", "882", "2026-12-07", "2026-12-13"); err != nil {
		t.Fatal(err)
	}
	if total, _ = st.CoverageSummary(); total != 2 {
		t.Fatalf("дубль покрытия: total=%d", total)
	}
	if cov := st.CoveredWeeks("4", "999"); len(cov) != 0 {
		t.Fatalf("чужая группа покрыта: %v", cov)
	}
}

// старые настройки (с подписочными полями, без mirror_workers) переживают обновление.
func TestInitSettingsOldFormatMigration(t *testing.T) {
	st := openTest(t)
	old := `{"enabled":true,"schedule_mode":"times","times":["06:00"],"checks_per_day":1,
		"start_time":"06:00","window_back":14,"window_forward":21,"failure_policy":"warn",
		"request_timeout_sec":30,"retries":2,"week_delay_ms":900,"alarm_minutes":10,
		"archive_retention_days":0,"backup_keep":5,"mirror_enabled":true,
		"mirror_start":"02:30","mirror_delay_ms":500}`
	if err := st.KVSet("settings", old); err != nil {
		t.Fatal(err)
	}
	if err := st.InitSettings(model.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	cfg := st.Settings()
	if cfg.WindowBack != 14 || cfg.WindowForward != 21 ||
		cfg.RequestTimeoutSec != 30 || cfg.Retries != 2 || cfg.AlarmMinutes != 10 {
		t.Fatalf("старые значения потеряны: %+v", cfg)
	}
	if !cfg.MirrorEnabled || cfg.MirrorStart != "02:30" || cfg.MirrorDelayMS != 500 {
		t.Fatalf("mirror-настройки потеряны: %+v", cfg)
	}
	if cfg.MirrorWorkers != 6 {
		t.Fatalf("mirror_workers не добит дефолтом: %d", cfg.MirrorWorkers)
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("Normalize после миграции: %v", err)
	}
	// совсем старая БД без mirror-полей
	if err := st.KVSet("settings", `{"enabled":true,"window_back":30}`); err != nil {
		t.Fatal(err)
	}
	if err := st.InitSettings(model.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	cfg = st.Settings()
	if !cfg.MirrorEnabled || cfg.MirrorStart != "01:00" || cfg.MirrorDelayMS != 400 || cfg.MirrorWorkers != 6 {
		t.Fatalf("mirror-дефолты не проставлены: %+v", cfg)
	}
}

// обновление со старой версии: покрытие недель восстанавливается из events,
// чтобы первый проход после апдейта не был полным заново.
func TestBackfillCoverageFromEvents(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.ReplaceWeek([]model.Lesson{
		lesson("2026-12-07", "08:10", "Матан", 0),
		lesson("2026-12-09", "10:00", "Физика", 0),
	}, "4", "882", "2026-12-07", "2026-12-13"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.ReplaceWeek(nil, "4", "882", "2026-12-14", "2026-12-20"); err != nil {
		t.Fatal(err)
	}
	// имитируем старую БД: события есть, таблицы покрытия нет
	if _, err := st.db.Exec(`DELETE FROM mirror_weeks`); err != nil {
		t.Fatal(err)
	}
	st.Close()

	st2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	cov := st2.CoveredWeeks("4", "882")
	if !cov["2026-12-07"] {
		t.Fatalf("неделя с парами не восстановлена: %v", cov)
	}
	if cov["2026-12-14"] {
		t.Fatal("пустая неделя не должна выводиться из events")
	}
	total, newest := st2.CoverageSummary()
	if total != 1 || newest != "2026-12-07" {
		t.Fatalf("summary=%d/%s, хочу 1/2026-12-07", total, newest)
	}
	// повторное открытие не плодит строк
	st2.Close()
	st3, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st3.Close()
	if total, _ := st3.CoverageSummary(); total != 1 {
		t.Fatalf("дубли при повторной миграции: %d", total)
	}
}

func mergeLesson(teacher, room, subgroup string) model.Lesson {
	return model.Lesson{Date: "2026-12-07", Start: "08:10", End: "09:40", Kind: "Лек",
		Subject: "Матанализ", Subgroup: subgroup, Teacher: teacher, Room: room, Slot: 0}
}

// одинаковые пары разных групп объединяются в одну со списком групп.
func TestEventsMergesIdenticalLessonsAcrossGroups(t *testing.T) {
	st := openTest(t)
	d := "2026-12-07"
	for _, g := range []string{"882", "883"} {
		if _, _, _, err := st.ReplaceWeek([]model.Lesson{mergeLesson("Иванов", "ауд. 115", "")}, "4", g, d, d); err != nil {
			t.Fatal(err)
		}
	}
	// другой препод → отдельная пара
	if _, _, _, err := st.ReplaceWeek([]model.Lesson{mergeLesson("Петров", "ауд. 115", "")}, "4", "884", d, d); err != nil {
		t.Fatal(err)
	}
	items, total, err := st.Events(Filter{From: d, To: d})
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("объединение: total=%d items=%d, хочу 2/2", total, len(items))
	}
	var merged *model.Event
	for i := range items {
		if len(items[i].Groups) == 2 {
			merged = &items[i]
		}
	}
	if merged == nil {
		t.Fatalf("нет объединённой пары из 2 групп: %+v", items)
	}
	seen := map[string]bool{}
	for _, g := range merged.Groups {
		seen[g.Group] = true
		if g.Faculty != "4" {
			t.Fatalf("факультет группы потерян: %+v", g)
		}
	}
	if !seen["882"] || !seen["883"] {
		t.Fatalf("состав групп неверный: %+v", merged.Groups)
	}
	if merged.Subject != "Матанализ" || merged.Teacher != "Иванов" {
		t.Fatalf("поля объединённой пары: %+v", merged)
	}
	// конкретная группа → без объединения
	one, totalOne, err := st.Events(Filter{From: d, To: d, Group: "882"})
	if err != nil || totalOne != 1 || len(one) != 1 || len(one[0].Groups) != 0 || one[0].Group != "882" {
		t.Fatalf("фильтр по группе: total=%d items=%+v err=%v", totalOne, one, err)
	}
}

// разные подгруппы не объединяются.
func TestEventsDoesNotMergeDifferentSubgroups(t *testing.T) {
	st := openTest(t)
	d := "2026-12-07"
	st.ReplaceWeek([]model.Lesson{mergeLesson("Иванов", "ауд. 115", "1")}, "4", "882", d, d)
	st.ReplaceWeek([]model.Lesson{mergeLesson("Иванов", "ауд. 115", "2")}, "4", "883", d, d)
	_, total, err := st.Events(Filter{From: d, To: d})
	if err != nil || total != 2 {
		t.Fatalf("разные подгруппы слились: total=%d err=%v", total, err)
	}
}

// снятая и активная одинаковые пары не смешиваются.
func TestEventsMergedKeepsActiveRemovedApart(t *testing.T) {
	st := openTest(t)
	d := "2026-12-07"
	st.ReplaceWeek([]model.Lesson{mergeLesson("Иванов", "ауд. 115", "")}, "4", "882", d, d)
	st.ReplaceWeek([]model.Lesson{mergeLesson("Иванов", "ауд. 115", "")}, "4", "883", d, d)
	st.ReplaceWeek(nil, "4", "883", d, d) // снимаем пару 883

	active, totalActive, err := st.Events(Filter{From: d, To: d})
	if err != nil || totalActive != 1 || active[0].Group != "882" || len(active[0].Groups) != 0 {
		t.Fatalf("активные: total=%d items=%+v err=%v", totalActive, active, err)
	}
	all, totalAll, err := st.Events(Filter{From: d, To: d, IncludeRemoved: true})
	if err != nil || totalAll != 2 {
		t.Fatalf("со снятыми: total=%d err=%v", totalAll, err)
	}
	for _, e := range all {
		if len(e.Groups) != 0 {
			t.Fatalf("активная и снятая слились: %+v", e)
		}
	}
}

// календарь месяца считает объединённые пары.
func TestCalendarMergedCounts(t *testing.T) {
	st := openTest(t)
	d := "2026-12-07"
	ivanov := mergeLesson("Иванов", "ауд. 115", "")
	petrov := mergeLesson("Петров", "ауд. 117", "")
	petrov.Slot = 1 // другой слот, иначе UID пары 882 совпадёт с Ивановым
	// у 882 две пары в неделе — передаём вместе (ReplaceWeek заменяет неделю целиком)
	st.ReplaceWeek([]model.Lesson{ivanov, petrov}, "4", "882", d, d)
	st.ReplaceWeek([]model.Lesson{ivanov}, "4", "883", d, d)
	st.ReplaceWeek([]model.Lesson{ivanov}, "4", "884", d, d)
	days, total, err := st.Calendar(Filter{From: d, To: d}, 4)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(days) != 1 || days[0].Total != 2 {
		t.Fatalf("календарь: total=%d days=%+v", total, days)
	}
	found := false
	for _, e := range days[0].Items {
		if len(e.Groups) == 3 {
			found = true
		}
	}
	if !found {
		t.Fatalf("sample без объединённой пары из 3 групп: %+v", days[0].Items)
	}
}

func TestConcurrentEnsureSubscription(t *testing.T) {
	st := openTest(t)
	type result struct {
		sub     model.Subscription
		created bool
		err     error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for _, token := range []string{"token-one", "token-two"} {
		go func() {
			<-start
			sub, created, err := st.EnsureSubscription("4", "882", "447", token)
			results <- result{sub, created, err}
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a.err != nil || b.err != nil || a.created == b.created ||
		a.sub.ID != b.sub.ID || a.sub.Token != b.sub.Token {
		t.Fatalf("concurrent registrations: %+v %+v", a, b)
	}
}
