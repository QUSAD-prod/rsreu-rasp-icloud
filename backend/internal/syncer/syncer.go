package syncer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/local/rsreu-schedule/internal/catalog"
	"github.com/local/rsreu-schedule/internal/config"
	"github.com/local/rsreu-schedule/internal/ical"
	"github.com/local/rsreu-schedule/internal/model"
	"github.com/local/rsreu-schedule/internal/rsreu"
	"github.com/local/rsreu-schedule/internal/store"
)

type State struct {
	Running     bool     `json:"running"`
	SourceState string   `json:"source_state"` // ok | down | unknown
	LastCheck   string   `json:"last_check"`
	LastSuccess string   `json:"last_success"`
	Message     string   `json:"message"`
	NextRuns    []string `json:"next_runs"`
	ICSEvents   int      `json:"ics_events"`
	ICSUpdated  string   `json:"ics_updated"`
	Groups      int      `json:"groups"`
}

type feedInfo struct {
	path    string
	etag    string
	events  int
	updated string
}

type Service struct {
	env config.Env
	st  *store.Store
	cat *catalog.Cache
	cr  *cron.Cron

	running       atomic.Bool
	mirrorRunning atomic.Bool
	mu            sync.RWMutex
	state         State
	feeds         map[string]*feedInfo // ключ: faculty|group

	gmu     sync.Mutex
	groupMu map[string]*sync.Mutex

	pauseMu    sync.Mutex
	pauseUntil time.Time

	pruneID  cron.EntryID
	backupID cron.EntryID
	mirrorID cron.EntryID
}

func feedKey(faculty, group string) string { return faculty + "|" + group }

func New(env config.Env, st *store.Store, cat *catalog.Cache) *Service {
	s := &Service{
		env: env, st: st, cat: cat,
		cr:      cron.New(cron.WithLocation(env.Loc)),
		feeds:   map[string]*feedInfo{},
		groupMu: map[string]*sync.Mutex{},
	}
	s.state.SourceState = "unknown"
	s.state.LastSuccess = st.LastSuccess()
	if raw, ok := st.KVGet("mirror:last_ok"); ok {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			if cur, err2 := time.Parse(time.RFC3339, s.state.LastSuccess); err2 != nil || t.After(cur) {
				s.state.LastSuccess = raw
			}
		}
	}
	if ms, _ := s.MirrorState(); ms.Running {
		ms.Running = false
		ms.Interrupted = true
		s.saveMirror(ms)
	}
	if subs, err := st.Subscriptions(); err == nil {
		s.state.Groups = len(subs)
		for _, sub := range subs {
			s.loadFeed(sub.Faculty, sub.Group)
		}
	}
	return s
}

func (s *Service) feedPath(faculty, group string) string {
	return filepath.Join(s.env.DataDir, "feeds", faculty+"-"+group+".ics")
}

func (s *Service) loadFeed(faculty, group string) {
	path := s.feedPath(faculty, group)
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	fi := &feedInfo{path: path, etag: etag(b), events: strings.Count(string(b), "BEGIN:VEVENT")}
	if st, err := os.Stat(path); err == nil {
		fi.updated = st.ModTime().In(s.env.Loc).Format(time.RFC3339)
	}
	s.mu.Lock()
	s.feeds[feedKey(faculty, group)] = fi
	s.mu.Unlock()
}

func (s *Service) groupLock(faculty, group string) *sync.Mutex {
	key := feedKey(faculty, group)
	s.gmu.Lock()
	defer s.gmu.Unlock()
	if m, ok := s.groupMu[key]; ok {
		return m
	}
	m := &sync.Mutex{}
	s.groupMu[key] = m
	return m
}

func (s *Service) Start() {
	if err := s.Reschedule(); err != nil {
		log.Printf("планировщик: %v", err)
	}
	if s.env.RunOnStart {
		go func() {
			time.Sleep(20 * time.Second)
			// бэкап пуст/отстал → сходу полный проход; свежий → только пересборка фидов
			if full, _ := s.mirrorMode(time.Now().In(s.env.Loc)); full {
				s.MirrorPass("startup", nil)
			} else {
				s.Run("startup")
			}
		}()
	}
}

func (s *Service) Stop() { s.cr.Stop() }

func (s *Service) State() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := s.state
	st.Running = s.running.Load()
	st.NextRuns = nil
	for _, e := range s.cr.Entries() {
		if e.ID == s.pruneID || e.ID == s.backupID {
			continue
		}
		st.NextRuns = append(st.NextRuns, e.Next.In(s.env.Loc).Format(time.RFC3339))
	}
	return st
}

func (s *Service) Reschedule() error {
	cfg := s.st.Settings()
	// пересоздаём кроновый планировщик целиком
	s.cr.Stop()
	s.cr = cron.New(cron.WithLocation(s.env.Loc))
	s.pruneID, _ = s.cr.AddFunc("0 4 * * *", func() {
		if n, err := s.st.Prune(s.st.Settings().ArchiveRetentionDays); err == nil && n > 0 {
			log.Printf("архив: удалено %d старых записей", n)
		}
	})
	s.backupID, _ = s.cr.AddFunc("30 3 * * *", s.backup)
	if cfg.MirrorEnabled {
		p := strings.Split(cfg.MirrorStart, ":")
		h, _ := strconv.Atoi(p[0])
		m, _ := strconv.Atoi(p[1])
		s.mirrorID, _ = s.cr.AddFunc(fmt.Sprintf("%d %d * * *", m, h), func() { go s.MirrorPass("cron", nil) })
	}
	s.cr.Start()
	log.Printf("планировщик: зеркало=%v в %s, бэкап в 03:30, чистка архива в 04:00",
		cfg.MirrorEnabled, cfg.MirrorStart)
	return nil
}

// ICSFor возвращает путь и ETag фида конкретной группы.
func (s *Service) ICSFor(faculty, group string) (string, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if fi, ok := s.feeds[feedKey(faculty, group)]; ok {
		return fi.path, fi.etag
	}
	return s.feedPath(faculty, group), ""
}

// RemoveFeed убирает фид удалённой подписки (события остаются в архиве).
func (s *Service) RemoveFeed(faculty, group string) {
	s.mu.Lock()
	fi := s.feeds[feedKey(faculty, group)]
	delete(s.feeds, feedKey(faculty, group))
	s.mu.Unlock()
	if fi != nil {
		os.Remove(fi.path)
	}
}

// Run — пересборка календарей всех подписок из общего бэкапа, без запросов
// к источнику. Источник ходит только зеркало (ночью/вручную/при регистрации).
func (s *Service) Run(trigger string) {
	deadline := time.Now().Add(90 * time.Second)
	for !s.running.CompareAndSwap(false, true) {
		if time.Now().After(deadline) {
			log.Println("прогон уже идёт, пропускаю")
			return
		}
		time.Sleep(2 * time.Second)
	}
	defer s.running.Store(false)

	cfg := s.st.Settings()
	subs, err := s.st.Subscriptions()
	if err != nil {
		log.Printf("подписки: %v", err)
		return
	}
	s.mu.Lock()
	s.state.Groups = len(subs)
	s.mu.Unlock()

	rebuilt, failed := 0, 0
	for _, sub := range subs {
		if err := s.rebuildICS(cfg, sub); err != nil {
			log.Printf("ICS %s: %v", sub.Group, err)
			failed++
			continue
		}
		rebuilt++
		s.st.TouchSubscription(sub.ID, time.Now().In(s.env.Loc).Format(time.RFC3339))
	}

	s.mu.RLock()
	totalEvents := 0
	for _, fi := range s.feeds {
		totalEvents += fi.events
	}
	s.mu.RUnlock()

	now := time.Now().In(s.env.Loc).Format(time.RFC3339)
	msg := fmt.Sprintf("фиды пересобраны из бэкапа: %d групп (сбоев %d), событий: %d",
		rebuilt, failed, totalEvents)
	s.mu.Lock()
	s.state.LastCheck = now
	s.state.ICSEvents = totalEvents
	s.state.ICSUpdated = now
	s.state.Message = msg
	s.mu.Unlock()

	run := model.Run{StartedAt: now, Status: "running", Trigger: trigger}
	run.ID, _ = s.st.AddRun(run)
	run.Status = "success"
	if failed > 0 {
		run.Status = "partial"
	}
	run.Message = msg
	run.FinishedAt = now
	_ = s.st.FinishRun(run)
	log.Printf("прогон[%s]: %s", trigger, msg)
}

// TriggerGroup — новая подписка. Группа уже покрыта бэкапом → фид сразу
// пересобирается из него; иначе одиночный проход группы по источнику.
func (s *Service) TriggerGroup(sub model.Subscription) {
	go func() {
		cfg := s.st.Settings()
		defer func() {
			s.mu.Lock()
			s.state.Groups++
			s.mu.Unlock()
		}()

		if len(s.st.CoveredWeeks(sub.Faculty, sub.Group)) > 0 {
			if err := s.rebuildICS(cfg, sub); err != nil {
				log.Printf("догон группы %s: ICS: %v", sub.Group, err)
				return
			}
			s.st.TouchSubscription(sub.ID, time.Now().In(s.env.Loc).Format(time.RFC3339))
			log.Printf("догон группы %s: фид пересобран из бэкапа", sub.Group)
			return
		}

		now := time.Now().In(s.env.Loc)
		run := model.Run{Faculty: sub.Faculty, Group: sub.Group,
			StartedAt: now.Format(time.RFC3339), Status: "running", Trigger: "register"}
		run.ID, _ = s.st.AddRun(run)

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		client := rsreu.New(s.env.SourceURL, s.env.UserAgent,
			time.Duration(cfg.RequestTimeoutSec)*time.Second, 0)
		delay := time.Duration(cfg.MirrorDelayMS) * time.Millisecond
		a, u, d, wok, wfail, ok := s.mirrorGroup(ctx, client, sub.Faculty, sub.Group, delay, true)
		run.Added, run.Updated, run.Removed = a, u, d
		run.WeeksOK, run.WeeksFailed = wok, wfail
		switch {
		case ok && wfail == 0:
			run.Status = "success"
			run.Message = fmt.Sprintf("недель: %d, +%d ~%d −%d", wok, a, u, d)
		case wok > 0:
			run.Status = "partial"
			run.Message = fmt.Sprintf("недель: %d (сбоев %d), +%d ~%d −%d", wok, wfail, a, u, d)
		default:
			run.Status = "failed"
			run.Message = "группа не получена из источника"
		}
		if err := s.rebuildICS(cfg, sub); err != nil {
			log.Printf("догон группы %s: ICS: %v", sub.Group, err)
		}
		run.FinishedAt = time.Now().In(s.env.Loc).Format(time.RFC3339)
		_ = s.st.FinishRun(run)
		if ok {
			s.st.TouchSubscription(sub.ID, run.FinishedAt)
		}
		log.Printf("догон группы %s: %s", sub.Group, run.Status)
	}()
}

func (s *Service) rebuildICS(cfg model.Settings, sub model.Subscription) error {
	now := time.Now().In(s.env.Loc)
	from := now.AddDate(0, 0, -cfg.WindowBack).Format(model.DateFormat)
	to := now.AddDate(0, 0, cfg.WindowForward).Format(model.DateFormat)

	rows, err := s.st.Active(from, to, sub.Faculty, sub.Group)
	if err != nil {
		return err
	}
	events := make([]ical.Event, 0, len(rows)+1)
	for _, r := range rows {
		start, err1 := time.ParseInLocation("2006-01-02 15:04", r.Date+" "+r.Start, s.env.Loc)
		end, err2 := time.ParseInLocation("2006-01-02 15:04", r.Date+" "+r.End, s.env.Loc)
		if err1 != nil || err2 != nil {
			continue
		}
		summary := r.Subject
		if r.Kind != "" {
			summary = r.Kind + ": " + summary
		}
		if r.Subgroup != "" {
			summary += fmt.Sprintf(" (п.г. %s)", r.Subgroup)
		}
		desc := []string{}
		if r.Teacher != "" {
			desc = append(desc, "Преподаватель: "+r.Teacher)
		}
		if r.Room != "" {
			desc = append(desc, "Место: "+r.Room)
		}
		desc = append(desc, fmt.Sprintf("Источник: %s?faculty=%s&group=%s&date=%s",
			s.env.SourceURL, sub.Faculty, sub.Group, r.Date))
		lm, _ := time.Parse(time.RFC3339, r.LastSeen)
		events = append(events, ical.Event{
			UID: r.UID, Start: start, End: end,
			Summary: summary, Description: strings.Join(desc, "\n"),
			Location: r.Room, Sequence: r.Sequence, LastModified: lm,
			AlarmMinutes: cfg.AlarmMinutes,
		})
	}
	// имя календаря — номер группы, на которую оформлена подписка
	label := sub.Label
	if label == "" {
		label = s.cat.Label(sub.Faculty, sub.Group)
		if label != "" {
			s.st.SetSubscriptionLabel(sub.ID, label)
		}
	}
	calName := "Расписание группы " + sub.Group
	if label != "" {
		calName = "Расписание " + label
	}
	data := ical.Build(calName, s.env.TZName, events, time.Hour, now)
	path := s.feedPath(sub.Faculty, sub.Group)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil { // атомарно
		return err
	}
	s.mu.Lock()
	s.feeds[feedKey(sub.Faculty, sub.Group)] = &feedInfo{
		path: path, etag: etag(data), events: len(events), updated: now.Format(time.RFC3339),
	}
	s.mu.Unlock()
	return nil
}

// backup — ежедневный VACUUM INTO + ротация последних BackupKeep файлов.
func (s *Service) backup() {
	dir := filepath.Join(s.env.DataDir, "backups")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("бэкап: %v", err)
		return
	}
	dst := filepath.Join(dir, "schedule-"+time.Now().In(s.env.Loc).Format("20060102-150405")+".db")
	if err := s.st.Backup(dst); err != nil {
		log.Printf("бэкап: %v", err)
		return
	}
	keep := s.st.Settings().BackupKeep
	files, _ := filepath.Glob(filepath.Join(dir, "schedule-*.db"))
	sort.Strings(files) // имена с таймстампом сортируются хронологически
	for i := 0; i < len(files)-keep; i++ {
		os.Remove(files[i])
	}
	log.Printf("бэкап: %s (хранится %d)", filepath.Base(dst), keep)
}

func etag(b []byte) string {
	h := sha256.Sum256(b)
	return `"` + hex.EncodeToString(h[:8]) + `"`
}

var ErrBusy = errors.New("прогон уже выполняется")

func (s *Service) Trigger() error {
	if s.running.Load() {
		return ErrBusy
	}
	go s.Run("manual")
	return nil
}
