package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/local/rsreu-schedule/internal/model"
)

type Store struct {
	db   *sql.DB
	path string
	mu   sync.RWMutex
	cfg  *model.Settings
}

const schema = `
CREATE TABLE IF NOT EXISTS kv (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS events (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  uid        TEXT NOT NULL UNIQUE,
  faculty    TEXT NOT NULL DEFAULT '',
  group_id   TEXT NOT NULL DEFAULT '',
  date       TEXT NOT NULL,
  start_time TEXT NOT NULL,
  end_time   TEXT NOT NULL,
  kind       TEXT DEFAULT '',
  subject    TEXT DEFAULT '',
  subgroup   TEXT DEFAULT '',
  teacher    TEXT DEFAULT '',
  room       TEXT DEFAULT '',
  raw        TEXT DEFAULT '',
  hash       TEXT NOT NULL,
  sequence   INTEGER NOT NULL DEFAULT 0,
  first_seen TEXT NOT NULL,
  last_seen  TEXT NOT NULL,
  removed_at TEXT,
  is_active  INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX IF NOT EXISTS ix_events_date   ON events(date);
CREATE INDEX IF NOT EXISTS ix_events_active ON events(is_active, date);
CREATE TABLE IF NOT EXISTS runs (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  faculty      TEXT NOT NULL DEFAULT '',
  group_id     TEXT NOT NULL DEFAULT '',
  started_at   TEXT NOT NULL,
  finished_at  TEXT,
  status       TEXT NOT NULL,
  trigger      TEXT NOT NULL DEFAULT '',
  message      TEXT NOT NULL DEFAULT '',
  weeks_ok     INTEGER NOT NULL DEFAULT 0,
  weeks_failed INTEGER NOT NULL DEFAULT 0,
  added        INTEGER NOT NULL DEFAULT 0,
  updated      INTEGER NOT NULL DEFAULT 0,
  removed      INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS subscriptions (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  faculty      TEXT NOT NULL,
  group_id     TEXT NOT NULL,
  label        TEXT NOT NULL DEFAULT '',
  token        TEXT NOT NULL UNIQUE,
  created_at   TEXT NOT NULL,
  last_sync_at TEXT NOT NULL DEFAULT '',
  UNIQUE(faculty, group_id)
);
CREATE TABLE IF NOT EXISTS mirror_weeks (
  faculty    TEXT NOT NULL,
  group_id   TEXT NOT NULL,
  week_start TEXT NOT NULL,
  fetched_at TEXT NOT NULL,
  lessons    INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (faculty, group_id, week_start)
);
`

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "schedule.db")
	dsn := "file:" + path +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)" +
		"&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(on)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite: один писатель, простая и быстрая модель
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db: db, path: path}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("миграция: %w", err)
	}
	return s, nil
}

// Проверяем чтение таблицы, а не только открытое TCP-соединение с веб-сервером.
func (s *Store) Check(ctx context.Context) error {
	var n int
	return s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kv LIMIT 1)").Scan(&n)
}

func (s *Store) Close() error { return s.db.Close() }
func (s *Store) Path() string { return s.path }

// ─────────── миграции ───────────

func tableCols(db *sql.DB, table string) (map[string]bool, error) {
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return nil, err
		}
		cols[name] = true
	}
	return cols, rows.Err()
}

func (s *Store) migrate() error {
	evCols, err := tableCols(s.db, "events")
	if err != nil {
		return err
	}
	if !evCols["faculty"] || !evCols["group_id"] {
		if !evCols["faculty"] {
			if _, err := s.db.Exec(`ALTER TABLE events ADD COLUMN faculty TEXT NOT NULL DEFAULT ''`); err != nil {
				return err
			}
		}
		if !evCols["group_id"] {
			if _, err := s.db.Exec(`ALTER TABLE events ADD COLUMN group_id TEXT NOT NULL DEFAULT ''`); err != nil {
				return err
			}
		}
		var raw string
		if err := s.db.QueryRow(`SELECT value FROM kv WHERE key='settings'`).Scan(&raw); err == nil {
			// старые настройки содержали faculty/group админ-группы
			var old struct {
				Faculty string `json:"faculty"`
				Group   string `json:"group"`
			}
			if json.Unmarshal([]byte(raw), &old) == nil && old.Group != "" {
				if _, err := s.db.Exec(`UPDATE events SET faculty=?, group_id=? WHERE group_id=''`, old.Faculty, old.Group); err != nil {
					return err
				}
			}
		}
	}
	runCols, err := tableCols(s.db, "runs")
	if err != nil {
		return err
	}
	if !runCols["faculty"] {
		if _, err := s.db.Exec(`ALTER TABLE runs ADD COLUMN faculty TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if !runCols["group_id"] {
		if _, err := s.db.Exec(`ALTER TABLE runs ADD COLUMN group_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if _, err := s.db.Exec(`
		CREATE INDEX IF NOT EXISTS ix_events_group ON events(group_id, is_active, date);
		CREATE INDEX IF NOT EXISTS ix_events_fg    ON events(faculty, group_id, date);`); err != nil {
		return err
	}
	if err := s.backfillCoverage(); err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO kv(key,value) VALUES('schema_version','3')
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`)
	return err
}

// backfillCoverage — при обновлении со старой версии: недели, уже сохранённые
// в events, помечаем покрытыми, чтобы первый проход не был полным заново.
// Пустые недели (каникулы) из events не вывести — их догонит инкрементальный проход.
func (s *Store) backfillCoverage() error {
	var mw, ev int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM mirror_weeks`).Scan(&mw); err != nil {
		return err
	}
	if mw > 0 {
		return nil
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM events`).Scan(&ev); err != nil {
		return err
	}
	if ev == 0 {
		return nil
	}
	rows, err := s.db.Query(`SELECT DISTINCT faculty, group_id, date FROM events WHERE faculty != '' AND group_id != ''`)
	if err != nil {
		return err
	}
	type key struct{ f, g, w string }
	counts := map[key]int{}
	for rows.Next() {
		var f, g, d string
		if err := rows.Scan(&f, &g, &d); err != nil {
			rows.Close()
			return err
		}
		t, err := time.Parse(model.DateFormat, d)
		if err != nil {
			continue
		}
		monday := t.AddDate(0, 0, -((int(t.Weekday()) + 6) % 7)).Format(model.DateFormat)
		counts[key{f, g, monday}]++
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for k, n := range counts {
		if _, err := s.db.Exec(`INSERT OR IGNORE INTO mirror_weeks(faculty,group_id,week_start,fetched_at,lessons)
			VALUES(?,?,?,?,?)`, k.f, k.g, k.w, now, n); err != nil {
			return err
		}
	}
	return nil
}

// ─────────── settings ───────────

func (s *Store) InitSettings(def model.Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var raw string
	err := s.db.QueryRow(`SELECT value FROM kv WHERE key='settings'`).Scan(&raw)
	if err == nil {
		var cur model.Settings
		if err := json.Unmarshal([]byte(raw), &cur); err != nil {
			return fmt.Errorf("повреждены настройки: %w", err)
		} else {
			// старые БД без mirror-полей: зеркало включено по умолчанию
			if !strings.Contains(raw, `"mirror_enabled"`) {
				cur.MirrorEnabled = true
			}
			if cur.MirrorStart == "" {
				cur.MirrorStart = def.MirrorStart
			}
			if cur.MirrorDelayMS == 0 {
				cur.MirrorDelayMS = def.MirrorDelayMS
			}
			if cur.MirrorWorkers == 0 {
				cur.MirrorWorkers = def.MirrorWorkers
			}
			s.cfg = &cur
			return nil
		}
	}
	if err != sql.ErrNoRows {
		return err
	}
	b, _ := json.Marshal(def)
	_, err = s.db.Exec(`INSERT INTO kv(key,value) VALUES('settings',?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, string(b))
	if err == nil {
		c := def
		s.cfg = &c
	}
	return err
}

func (s *Store) Settings() model.Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.cfg == nil {
		return model.DefaultSettings()
	}
	return *s.cfg
}

func (s *Store) SaveSettings(v model.Settings) error {
	if err := v.Normalize(); err != nil {
		return err
	}
	b, _ := json.Marshal(v)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(`INSERT INTO kv(key,value) VALUES('settings',?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, string(b)); err != nil {
		return err
	}
	s.cfg = &v
	return nil
}

// ─────────── kv (кэш каталога и пр.) ───────────

func (s *Store) KVGet(key string) (string, bool) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM kv WHERE key=?`, key).Scan(&v)
	return v, err == nil
}

func (s *Store) KVSet(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO kv(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// ─────────── subscriptions ───────────

const subCols = `id,faculty,group_id,label,token,created_at,last_sync_at`

func scanSub(sc interface{ Scan(...any) error }) (model.Subscription, error) {
	var sub model.Subscription
	err := sc.Scan(&sub.ID, &sub.Faculty, &sub.Group, &sub.Label, &sub.Token, &sub.CreatedAt, &sub.LastSyncAt)
	return sub, err
}

// EnsureSubscription возвращает существующую подписку пары faculty+group
// или создаёт новую с переданным токеном. created=false → ссылка уже была.
func (s *Store) EnsureSubscription(faculty, group, label, token string) (model.Subscription, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return model.Subscription{}, false, err
	}
	defer tx.Rollback()

	now := time.Now().UTC().Format(time.RFC3339)
	res, err := tx.Exec(`INSERT INTO subscriptions(faculty,group_id,label,token,created_at)
		VALUES(?,?,?,?,?) ON CONFLICT(faculty,group_id) DO NOTHING`, faculty, group, label, token, now)
	if err != nil {
		return model.Subscription{}, false, err
	}
	inserted, err := res.RowsAffected()
	if err != nil {
		return model.Subscription{}, false, err
	}
	if inserted == 0 && label != "" {
		if _, err := tx.Exec(`UPDATE subscriptions SET label=? WHERE faculty=? AND group_id=? AND label<>?`,
			label, faculty, group, label); err != nil {
			return model.Subscription{}, false, err
		}
	}
	sub, err := scanSub(tx.QueryRow(`SELECT `+subCols+` FROM subscriptions WHERE faculty=? AND group_id=?`, faculty, group))
	if err != nil {
		return model.Subscription{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return model.Subscription{}, false, err
	}
	return sub, inserted == 1, nil
}

func (s *Store) Subscriptions() ([]model.Subscription, error) {
	rows, err := s.db.Query(`SELECT ` + subCols + ` FROM subscriptions ORDER BY faculty, group_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Subscription{}
	for rows.Next() {
		sub, err := scanSub(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

func (s *Store) SubscriptionByToken(token string) (model.Subscription, bool) {
	sub, err := s.LookupSubscription(token)
	return sub, err == nil
}

// LookupSubscription отличает неизвестный токен от временного отказа SQLite.
func (s *Store) LookupSubscription(token string) (model.Subscription, error) {
	return scanSub(s.db.QueryRow(`SELECT `+subCols+` FROM subscriptions WHERE token=?`, token))
}

func (s *Store) DeleteSubscription(id int64) error {
	_, err := s.db.Exec(`DELETE FROM subscriptions WHERE id=?`, id)
	return err
}

func (s *Store) TouchSubscription(id int64, ts string) error {
	_, err := s.db.Exec(`UPDATE subscriptions SET last_sync_at=? WHERE id=?`, ts, id)
	return err
}

func (s *Store) SetSubscriptionToken(id int64, token string) error {
	_, err := s.db.Exec(`UPDATE subscriptions SET token=? WHERE id=?`, token, id)
	return err
}

func (s *Store) SetSubscriptionLabel(id int64, label string) error {
	_, err := s.db.Exec(`UPDATE subscriptions SET label=? WHERE id=?`, label, id)
	return err
}

func (s *Store) EventCountsByGroup() (map[string]int, error) {
	rows, err := s.db.Query(`SELECT faculty, group_id, COUNT(*) FROM events GROUP BY faculty, group_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var f, g string
		var n int
		if err := rows.Scan(&f, &g, &n); err != nil {
			return nil, err
		}
		out[f+"|"+g] = n
	}
	return out, rows.Err()
}

// ─────────── events ───────────

// ReplaceWeek атомарно обновляет неделю ОДНОЙ группы: новые → insert,
// изменённые → sequence+1, исчезнувшие → soft-delete (архив навсегда).
func (s *Store) ReplaceWeek(lessons []model.Lesson, faculty, group, from, to string) (int, int, int, error) {
	return s.ReplaceSourceWeek(lessons, faculty, group, from, to, false)
}

// ReplaceSourceWeek запрещает использовать неполную страницу без таблицы
// как подтверждение отмены ранее загруженных занятий. Проверка и запись атомарны.
func (s *Store) ReplaceSourceWeek(lessons []model.Lesson, faculty, group, from, to string, missingTable bool) (int, int, int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, 0, 0, err
	}
	defer tx.Rollback()

	type prev struct {
		id   int64
		hash string
	}
	existing := map[string]prev{}
	rows, err := tx.Query(`SELECT id,uid,hash FROM events
		WHERE date>=? AND date<=? AND is_active=1 AND faculty=? AND group_id=?`, from, to, faculty, group)
	if err != nil {
		return 0, 0, 0, err
	}
	for rows.Next() {
		var p prev
		var uid string
		if err := rows.Scan(&p.id, &uid, &p.hash); err != nil {
			rows.Close()
			return 0, 0, 0, err
		}
		existing[uid] = p
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, 0, 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, 0, 0, err
	}
	if missingTable && len(existing) > 0 {
		return 0, 0, 0, fmt.Errorf("неделя %s: таблица исчезла, сохраняю расписание", from)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	added, updated, removed := 0, 0, 0
	seen := make(map[string]string, len(lessons))

	for _, l := range lessons {
		uid, hash := l.UID(faculty, group), l.Hash()
		if l.Date < from || l.Date > to {
			return 0, 0, 0, fmt.Errorf("дата %s вне недели %s…%s", l.Date, from, to)
		}
		if prevHash, ok := seen[uid]; ok {
			if prevHash != hash {
				return 0, 0, 0, fmt.Errorf("разные занятия в одном слоте: %s %s", l.Date, l.Start)
			}
			continue
		}
		seen[uid] = hash
		if p, ok := existing[uid]; ok {
			if p.hash != hash {
				if _, err := tx.Exec(`UPDATE events SET end_time=?,kind=?,subject=?,subgroup=?,teacher=?,room=?,raw=?,
					hash=?,sequence=sequence+1,last_seen=? WHERE id=?`,
					l.End, l.Kind, l.Subject, l.Subgroup, l.Teacher, l.Room, l.Raw, hash, now, p.id); err != nil {
					return 0, 0, 0, err
				}
				updated++
			} else if _, err := tx.Exec(`UPDATE events SET last_seen=? WHERE id=?`, now, p.id); err != nil {
				return 0, 0, 0, err
			}
			continue
		}
		if _, err := tx.Exec(`INSERT INTO events
			(uid,date,start_time,end_time,kind,subject,subgroup,teacher,room,raw,hash,sequence,first_seen,last_seen,is_active,removed_at,faculty,group_id)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,0,?,?,1,NULL,?,?)
			ON CONFLICT(uid) DO UPDATE SET
			  end_time=excluded.end_time, kind=excluded.kind, subject=excluded.subject,
			  subgroup=excluded.subgroup, teacher=excluded.teacher, room=excluded.room, raw=excluded.raw,
			  hash=excluded.hash, sequence=events.sequence+1, last_seen=excluded.last_seen,
			  is_active=1, removed_at=NULL`,
			uid, l.Date, l.Start, l.End, l.Kind, l.Subject, l.Subgroup, l.Teacher, l.Room, l.Raw,
			hash, now, now, faculty, group); err != nil {
			return 0, 0, 0, err
		}
		added++
	}
	for uid, p := range existing {
		if _, present := seen[uid]; !present {
			if _, err := tx.Exec(`UPDATE events SET is_active=0, removed_at=? WHERE id=?`, now, p.id); err != nil {
				return 0, 0, 0, err
			}
			removed++
		}
	}
	// покрытие недели фиксируем в той же транзакции: инкрементальный проход
	// пропускает только недели, реально сохранённые в БД
	if _, err := tx.Exec(`INSERT INTO mirror_weeks(faculty,group_id,week_start,fetched_at,lessons)
		VALUES(?,?,?,?,?)
		ON CONFLICT(faculty,group_id,week_start) DO UPDATE SET fetched_at=excluded.fetched_at, lessons=excluded.lessons`,
		faculty, group, from, now, len(seen)); err != nil {
		return 0, 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, 0, err
	}
	return added, updated, removed, nil
}

// ─────────── покрытие зеркала ───────────

// HasCoverage не маскирует ошибки SQLite под пустое расписание.
func (s *Store) HasCoverage(faculty, group string) (bool, error) {
	var found bool
	err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM mirror_weeks WHERE faculty=? AND group_id=?)", faculty, group).Scan(&found)
	return found, err
}

// CoveredWeeks — недели группы, уже сохранённые в БД (включая пустые).
func (s *Store) CoveredWeeks(faculty, group string) map[string]bool {
	out := map[string]bool{}
	rows, err := s.db.Query(`SELECT week_start FROM mirror_weeks WHERE faculty=? AND group_id=?`, faculty, group)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var w string
		if rows.Scan(&w) == nil {
			out[w] = true
		}
	}
	return out
}

// CoverageSummary — всего покрытых недель и самая свежая из них.
func (s *Store) CoverageSummary() (int, string) {
	var total int
	var newest string
	s.db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(week_start),'') FROM mirror_weeks`).Scan(&total, &newest)
	return total, newest
}

const cols = `id,uid,faculty,group_id,date,start_time,end_time,kind,subject,subgroup,teacher,room,raw,
              sequence,first_seen,last_seen,COALESCE(removed_at,''),is_active`

func scanEvent(sc interface{ Scan(...any) error }) (model.Event, error) {
	var e model.Event
	var act int
	err := sc.Scan(&e.ID, &e.UID, &e.Faculty, &e.Group, &e.Date, &e.Start, &e.End, &e.Kind, &e.Subject, &e.Subgroup,
		&e.Teacher, &e.Room, &e.Raw, &e.Sequence, &e.FirstSeen, &e.LastSeen, &e.RemovedAt, &act)
	e.Active = act == 1
	return e, err
}

// объединение одинаковых пар разных групп: ключ — всё, кроме факультета/группы.
const (
	mergedGroup  = `GROUP BY date, start_time, end_time, kind, subject, subgroup, teacher, room, is_active`
	mergedSelect = `MIN(id) AS id, '' AS uid, date, start_time, end_time, kind, subject, subgroup, teacher, room,
		MIN(raw) AS raw, MAX(sequence) AS sequence, MIN(first_seen) AS first_seen, MAX(last_seen) AS last_seen,
		MAX(COALESCE(removed_at,'')) AS removed_at, is_active,
		GROUP_CONCAT(DISTINCT faculty || '|' || group_id) AS grps`
	mergedCols = `id,uid,date,start_time,end_time,kind,subject,subgroup,teacher,room,raw,sequence,first_seen,last_seen,removed_at,is_active,grps`
)

func scanMergedEvent(sc interface{ Scan(...any) error }) (model.Event, error) {
	var e model.Event
	var act int
	var grps string
	err := sc.Scan(&e.ID, &e.UID, &e.Date, &e.Start, &e.End, &e.Kind, &e.Subject, &e.Subgroup,
		&e.Teacher, &e.Room, &e.Raw, &e.Sequence, &e.FirstSeen, &e.LastSeen, &e.RemovedAt, &act, &grps)
	e.Active = act == 1
	if err != nil {
		return e, err
	}
	for _, fg := range strings.Split(grps, ",") {
		if fg == "" {
			continue
		}
		var g model.EventGroup
		if p := strings.SplitN(fg, "|", 2); len(p) == 2 {
			g.Faculty, g.Group = p[0], p[1]
		} else {
			g.Group = p[0]
		}
		e.Groups = append(e.Groups, g)
	}
	// одиночная группа — обычные поля, Groups только для реально объединённых пар
	if len(e.Groups) == 1 {
		e.Faculty, e.Group = e.Groups[0].Faculty, e.Groups[0].Group
		e.Groups = nil
	}
	return e, nil
}

type Filter struct {
	From, To, Q, Kind string
	Faculty, Group    string
	IncludeRemoved    bool
	Limit, Offset     int
}

func (f Filter) where() (string, []any) {
	w := []string{"1=1"}
	a := []any{}
	if f.From != "" {
		w, a = append(w, "date>=?"), append(a, f.From)
	}
	if f.To != "" {
		w, a = append(w, "date<=?"), append(a, f.To)
	}
	if f.Kind != "" {
		w, a = append(w, "kind=?"), append(a, f.Kind)
	}
	if f.Faculty != "" {
		w, a = append(w, "faculty=?"), append(a, f.Faculty)
	}
	if f.Group != "" {
		w, a = append(w, "group_id=?"), append(a, f.Group)
	}
	if !f.IncludeRemoved {
		w = append(w, "is_active=1")
	}
	if f.Q != "" {
		w = append(w, "(subject LIKE ? OR teacher LIKE ? OR room LIKE ?)")
		q := "%" + f.Q + "%"
		a = append(a, q, q, q)
	}
	return strings.Join(w, " AND "), a
}

func (s *Store) Events(f Filter) ([]model.Event, int, error) {
	where, args := f.where()
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	if f.Group == "" {
		return s.eventsMerged(where, args, f.Limit, f.Offset)
	}
	var total int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM events WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := fmt.Sprintf("SELECT %s FROM events WHERE %s ORDER BY date DESC, start_time DESC, id LIMIT ? OFFSET ?", cols, where)
	rows, err := s.db.Query(q, append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []model.Event{}
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

// eventsMerged — обзор «все группы»: одинаковые пары разных групп схлопываются
// в одну со списком групп; total и пагинация считаются по объединённым парам.
func (s *Store) eventsMerged(where string, args []any, limit, offset int) ([]model.Event, int, error) {
	var total int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM (SELECT 1 FROM events WHERE "+where+" "+mergedGroup+")", args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := "SELECT " + mergedSelect + " FROM events WHERE " + where + " " + mergedGroup +
		" ORDER BY date DESC, start_time DESC, id LIMIT ? OFFSET ?"
	rows, err := s.db.Query(q, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []model.Event{}
	for rows.Next() {
		e, err := scanMergedEvent(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

func (s *Store) Active(from, to, faculty, group string) ([]model.Event, error) {
	rows, err := s.db.Query(fmt.Sprintf(
		`SELECT %s FROM events WHERE is_active=1 AND date>=? AND date<=? AND faculty=? AND group_id=?
		 ORDER BY date,start_time,id`, cols), from, to, faculty, group)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Event{}
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Stats: пустые faculty/group → глобальная статистика по всем группам.
func (s *Store) Stats(from, to, today, faculty, group string) (model.Stats, error) {
	var st model.Stats
	w := "1=1"
	f := []any{}
	if faculty != "" {
		w += " AND faculty=?"
		f = append(f, faculty)
	}
	if group != "" {
		w += " AND group_id=?"
		f = append(f, group)
	}
	q := fmt.Sprintf(`SELECT
	  (SELECT COUNT(*) FROM events WHERE %[1]s),
	  (SELECT COUNT(*) FROM events WHERE %[1]s AND is_active=1 AND date>=? AND date<=?),
	  (SELECT COUNT(*) FROM events WHERE %[1]s AND is_active=1 AND date=?),
	  (SELECT COUNT(*) FROM events WHERE %[1]s AND is_active=0),
	  COALESCE((SELECT MIN(date) FROM events WHERE %[1]s),''),
	  COALESCE((SELECT MAX(date) FROM events WHERE %[1]s),'')`, w)
	args := []any{}
	args = append(args, f...)
	args = append(args, f...)
	args = append(args, from, to)
	args = append(args, f...)
	args = append(args, today)
	args = append(args, f...)
	args = append(args, f...)
	args = append(args, f...)
	err := s.db.QueryRow(q, args...).Scan(&st.ArchiveTotal, &st.WindowActive,
		&st.TodayCount, &st.Removed, &st.FirstDate, &st.LastDate)
	if fi, e := os.Stat(s.path); e == nil {
		st.DBSizeBytes = fi.Size()
	}
	return st, err
}

// CalendarDay — агрегат дня для календарной сетки: счётчик + первые пары.
type CalendarDay struct {
	Date  string        `json:"date"`
	Total int           `json:"total"`
	Items []model.Event `json:"items"`
}

// Calendar возвращает по дням диапазона счётчик и sample первых пар
// (window function), чтобы сетка месяца не тянула весь архив.
func (s *Store) Calendar(f Filter, sample int) ([]CalendarDay, int, error) {
	where, args := f.where()
	if f.Group == "" {
		return s.calendarMerged(where, args, sample)
	}
	var total int
	days := map[string]*CalendarDay{}
	order := []string{}
	rows, err := s.db.Query("SELECT date, COUNT(*) FROM events WHERE "+where+" GROUP BY date ORDER BY date", args...)
	if err != nil {
		return nil, 0, err
	}
	for rows.Next() {
		var d CalendarDay
		if err := rows.Scan(&d.Date, &d.Total); err != nil {
			rows.Close()
			return nil, 0, err
		}
		total += d.Total
		days[d.Date] = &d
		order = append(order, d.Date)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if sample <= 0 {
		sample = 4
	}
	colsCal := strings.ReplaceAll(cols, "COALESCE(removed_at,'')", "COALESCE(removed_at,'') AS removed_at")
	q := fmt.Sprintf(`SELECT %s FROM (
		SELECT %s, ROW_NUMBER() OVER (PARTITION BY date ORDER BY start_time, id) AS rn
		FROM events WHERE %s) WHERE rn <= ? ORDER BY date, start_time, id`, cols, colsCal, where)
	rows, err = s.db.Query(q, append(args, sample)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, 0, err
		}
		if d, ok := days[e.Date]; ok {
			d.Items = append(d.Items, e)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	out := make([]CalendarDay, 0, len(order))
	for _, date := range order {
		out = append(out, *days[date])
	}
	return out, total, nil
}

// calendarMerged — сетка месяца в обзоре «все группы»: счётчик дня и sample
// считаются по объединённым парам, а не по строкам каждой группы.
func (s *Store) calendarMerged(where string, args []any, sample int) ([]CalendarDay, int, error) {
	if sample <= 0 {
		sample = 4
	}
	cte := "WITH m AS (SELECT " + mergedSelect + " FROM events WHERE " + where + " " + mergedGroup + ")"
	var total int

	days := map[string]*CalendarDay{}
	order := []string{}
	rows, err := s.db.Query(cte+" SELECT date, COUNT(*) FROM m GROUP BY date ORDER BY date", args...)
	if err != nil {
		return nil, 0, err
	}
	for rows.Next() {
		var d CalendarDay
		if err := rows.Scan(&d.Date, &d.Total); err != nil {
			rows.Close()
			return nil, 0, err
		}
		total += d.Total
		days[d.Date] = &d
		order = append(order, d.Date)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	q := cte + " SELECT " + mergedCols + " FROM (SELECT m.*, ROW_NUMBER() OVER (PARTITION BY date ORDER BY start_time, id) AS rn FROM m) WHERE rn <= ? ORDER BY date, start_time, id"
	rows, err = s.db.Query(q, append(args, sample)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		e, err := scanMergedEvent(rows)
		if err != nil {
			return nil, 0, err
		}
		if d, ok := days[e.Date]; ok {
			d.Items = append(d.Items, e)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	out := make([]CalendarDay, 0, len(order))
	for _, date := range order {
		out = append(out, *days[date])
	}
	return out, total, nil
}

// GroupLabels — человеческие номера групп: кэш каталога + подписки.
func (s *Store) GroupLabels() map[string]string {
	out := map[string]string{}
	rows, err := s.db.Query(`SELECT key, value FROM kv WHERE key LIKE 'catalog:%' AND key != 'catalog:faculties'`)
	if err == nil {
		for rows.Next() {
			var key, raw string
			if rows.Scan(&key, &raw) != nil {
				continue
			}
			faculty := strings.TrimPrefix(key, "catalog:")
			var c struct {
				Groups []struct {
					Value int    `json:"value"`
					Label string `json:"label"`
				} `json:"groups"`
			}
			if json.Unmarshal([]byte(raw), &c) != nil {
				continue
			}
			for _, g := range c.Groups {
				out[faculty+"|"+strconv.Itoa(g.Value)] = g.Label
			}
		}
		rows.Close()
	}
	rows, err = s.db.Query(`SELECT faculty, group_id, label FROM subscriptions WHERE label != ''`)
	if err == nil {
		for rows.Next() {
			var f, g, l string
			if rows.Scan(&f, &g, &l) == nil {
				out[f+"|"+g] = l
			}
		}
		rows.Close()
	}
	return out
}

func (s *Store) Prune(days int) (int64, error) {
	if days <= 0 {
		return 0, nil
	}
	cut := time.Now().AddDate(0, 0, -days).Format(model.DateFormat)
	r, err := s.db.Exec(`DELETE FROM events WHERE date < ?`, cut)
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// ─────────── runs ───────────

// Вызывается сервером при запуске, но не параллельной CLI-командой.
func (s *Store) InterruptRuns(now string) error {
	_, err := s.db.Exec("UPDATE runs SET status='failed',finished_at=?,message='Прервано перезапуском сервера' WHERE status='running'", now)
	return err
}

func (s *Store) AddRun(r model.Run) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO runs(faculty,group_id,started_at,status,trigger) VALUES(?,?,?,?,?)`,
		r.Faculty, r.Group, r.StartedAt, r.Status, r.Trigger)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) FinishRun(r model.Run) error {
	_, err := s.db.Exec(`UPDATE runs SET finished_at=?,status=?,message=?,weeks_ok=?,weeks_failed=?,
		added=?,updated=?,removed=? WHERE id=?`,
		r.FinishedAt, r.Status, r.Message, r.WeeksOK, r.WeeksFailed, r.Added, r.Updated, r.Removed, r.ID)
	s.db.Exec(`DELETE FROM runs WHERE id NOT IN (SELECT id FROM runs ORDER BY id DESC LIMIT 300)`)
	return err
}

func (s *Store) Runs(limit int) ([]model.Run, error) {
	if limit <= 0 || limit > 300 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT id,faculty,group_id,started_at,COALESCE(finished_at,''),status,trigger,message,
		weeks_ok,weeks_failed,added,updated,removed FROM runs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Run{}
	for rows.Next() {
		var r model.Run
		if err := rows.Scan(&r.ID, &r.Faculty, &r.Group, &r.StartedAt, &r.FinishedAt, &r.Status, &r.Trigger, &r.Message,
			&r.WeeksOK, &r.WeeksFailed, &r.Added, &r.Updated, &r.Removed); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) LastSuccess() string {
	var t string
	s.db.QueryRow(`SELECT COALESCE(finished_at,'') FROM runs WHERE status='success'
		ORDER BY id DESC LIMIT 1`).Scan(&t)
	return t
}
