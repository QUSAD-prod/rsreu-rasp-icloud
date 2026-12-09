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
		go func() { time.Sleep(20 * time.Second); s.Run("startup") }()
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
		if e.ID == s.pruneID || e.ID == s.backupID || e.ID == s.mirrorID {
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

	if cfg.Enabled {
		for _, spec := range specs(cfg) {
			if _, err := s.cr.AddFunc(spec, func() { s.Run("cron") }); err != nil {
				s.cr.Start()
				return err
			}
		}
	}
	s.cr.Start()
	log.Printf("планировщик: режим=%s проверок/день=%d (%s)",
		cfg.ScheduleMode, len(specs(cfg)), strings.Join(specs(cfg), ", "))
	return nil
}

func specs(cfg model.Settings) []string {
	if cfg.ScheduleMode == "times" {
		out := make([]string, 0, len(cfg.Times))
		for _, t := range cfg.Times {
			p := strings.Split(t, ":")
			h, _ := strconv.Atoi(p[0])
			m, _ := strconv.Atoi(p[1])
			out = append(out, fmt.Sprintf("%d %d * * *", m, h))
		}
		return out
	}
	// per_day: N равномерных проверок от StartTime
	p := strings.Split(cfg.StartTime, ":")
	h, _ := strconv.Atoi(p[0])
	m, _ := strconv.Atoi(p[1])
	startMin := h*60 + m
	step := 1440 / cfg.ChecksPerDay
	seen := map[string]bool{}
	out := []string{}
	for i := 0; i < cfg.ChecksPerDay; i++ {
		t := (startMin + i*step) % 1440
		spec := fmt.Sprintf("%d %d * * *", t%60, t/60)
		if !seen[spec] {
			seen[spec] = true
			out = append(out, spec)
		}
	}
	return out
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

// Run — полный прогон по всем подпискам. Single-flight; зеркало держит гейт
// только на время одной группы, поэтому ждём освобождения до 90 секунд.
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

	if len(subs) == 0 {
		log.Println("нет подписок — синхронизировать нечего")
		return
	}

	client := rsreu.New(s.env.SourceURL, s.env.UserAgent,
		time.Duration(cfg.RequestTimeoutSec)*time.Second, cfg.Retries)

	okGroups, downGroups, totalEvents := 0, 0, 0
	for i, sub := range subs {
		if i > 0 {
			time.Sleep(time.Duration(cfg.WeekDelayMS) * time.Millisecond)
		}
		down := s.runGroup(client, cfg, sub, trigger)
		if down {
			downGroups++
		} else {
			okGroups++
		}
	}

	s.mu.RLock()
	for _, fi := range s.feeds {
		totalEvents += fi.events
	}
	s.mu.RUnlock()

	now := time.Now().In(s.env.Loc).Format(time.RFC3339)
	s.mu.Lock()
	s.state.LastCheck = now
	if downGroups > 0 {
		s.state.SourceState = "down"
	} else {
		s.state.SourceState = "ok"
		s.state.LastSuccess = now
	}
	s.state.ICSEvents = totalEvents
	s.state.ICSUpdated = now
	s.state.Message = fmt.Sprintf("групп: %d (ok %d, сбоев %d), событий в фидах: %d",
		len(subs), okGroups, downGroups, totalEvents)
	s.mu.Unlock()
	log.Printf("прогон[%s]: %s", trigger, s.state.Message)
}

// runGroup синхронизирует одну группу; возвращает true, если источник недоступен.
func (s *Service) runGroup(client *rsreu.Client, cfg model.Settings, sub model.Subscription, trigger string) bool {
	m := s.groupLock(sub.Faculty, sub.Group)
	m.Lock()
	defer m.Unlock()

	now := time.Now().In(s.env.Loc)
	run := model.Run{Faculty: sub.Faculty, Group: sub.Group,
		StartedAt: now.Format(time.RFC3339), Status: "running", Trigger: trigger}
	run.ID, _ = s.st.AddRun(run)

	from := now.AddDate(0, 0, -cfg.WindowBack)
	to := now.AddDate(0, 0, cfg.WindowForward)
	weeks := []time.Time{}
	for w := rsreu.MondayOf(from); !w.After(to); w = w.AddDate(0, 0, 7) {
		weeks = append(weeks, w)
	}

	type result struct {
		wk  rsreu.Week
		err error
	}
	results := make([]result, 0, len(weeks))
	ctx, cancel := context.WithTimeout(context.Background(),
		time.Duration(len(weeks)*(cfg.RequestTimeoutSec*(cfg.Retries+1)+10))*time.Second)
	defer cancel()

	for i, w := range weeks {
		if i > 0 {
			time.Sleep(time.Duration(cfg.WeekDelayMS) * time.Millisecond)
		}
		wk, err := client.FetchWeek(ctx, sub.Faculty, sub.Group, w, s.env.Loc)
		results = append(results, result{wk, err})
		if err != nil {
			log.Printf("группа %s неделя %s: %v", sub.Group, w.Format(model.DateFormat), err)
		}
	}

	for _, r := range results {
		if r.err != nil {
			run.WeeksFailed++
			if run.Message == "" {
				run.Message = r.err.Error()
			}
		} else {
			run.WeeksOK++
		}
	}

	down := run.WeeksFailed > 0
	commit := true
	switch cfg.FailurePolicy {
	case "keep_last":
		commit = !down // НИЧЕГО не трогаем, если хоть одна неделя не получена
	case "partial", "warn":
		commit = run.WeeksOK > 0
	}

	dbErr := false
	if commit {
		for _, r := range results {
			if r.err != nil {
				continue
			}
			a, u, d, err := s.st.ReplaceWeek(r.wk.Lessons, sub.Faculty, sub.Group,
				r.wk.Start.Format(model.DateFormat), r.wk.End.Format(model.DateFormat))
			if err != nil {
				dbErr = true
				log.Printf("БД: %v", err)
				run.Message = strings.TrimSpace(run.Message + " | БД: " + err.Error())
				continue
			}
			run.Added += a
			run.Updated += u
			run.Removed += d
		}
	}

	rebuild := !down || cfg.FailurePolicy == "partial" || cfg.FailurePolicy == "warn"
	if rebuild {
		if err := s.rebuildICS(cfg, sub, down && cfg.FailurePolicy == "warn"); err != nil {
			log.Printf("ICS: %v", err)
			run.Message = strings.TrimSpace(run.Message + " | ICS: " + err.Error())
		}
	}

	switch {
	case run.WeeksFailed == 0 && !dbErr:
		run.Status = "success"
		run.Message = fmt.Sprintf("недель: %d, +%d ~%d −%d", run.WeeksOK, run.Added, run.Updated, run.Removed)
	case run.WeeksOK == 0:
		run.Status = "failed"
	default:
		run.Status = "partial"
		run.Message = strings.TrimSpace(fmt.Sprintf("недель: %d, +%d ~%d −%d", run.WeeksOK, run.Added, run.Updated, run.Removed) + " " + run.Message)
	}
	if down && cfg.FailurePolicy == "keep_last" {
		run.Message = "источник недоступен → календарь и архив не изменены (keep_last). " + run.Message
	}
	run.FinishedAt = time.Now().In(s.env.Loc).Format(time.RFC3339)
	_ = s.st.FinishRun(run)
	if !down {
		s.st.TouchSubscription(sub.ID, run.FinishedAt)
	}
	log.Printf("прогон[%s] группа %s %s: %s", trigger, sub.Group, run.Status, run.Message)
	return down
}

// TriggerGroup — догоняющий прогон новой подписки. Если общий прогон занят,
// ждёт освобождения (до 30 минут), чтобы паузы между запросами остались глобальными.
func (s *Service) TriggerGroup(sub model.Subscription) {
	go func() {
		deadline := time.Now().Add(30 * time.Minute)
		for !s.running.CompareAndSwap(false, true) {
			if time.Now().After(deadline) {
				log.Printf("догон группы %s: прогон занят слишком долго, пропускаю", sub.Group)
				return
			}
			time.Sleep(5 * time.Second)
		}
		defer s.running.Store(false)
		cfg := s.st.Settings()
		client := rsreu.New(s.env.SourceURL, s.env.UserAgent,
			time.Duration(cfg.RequestTimeoutSec)*time.Second, cfg.Retries)
		s.runGroup(client, cfg, sub, "register")
		s.mu.Lock()
		s.state.Groups++
		s.mu.Unlock()
	}()
}

func (s *Service) rebuildICS(cfg model.Settings, sub model.Subscription, withWarning bool) error {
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
	if withWarning {
		t := now.Truncate(time.Hour).Add(time.Hour)
		events = append(events, ical.Event{
			UID:   "rsreu-warning-" + sub.Group + "@rsreu-schedule",
			Start: t, End: t.Add(30 * time.Minute),
			Summary:     "⚠️ Расписание не обновлено: сайт РГРТУ недоступен",
			Description: "Показаны последние успешно загруженные пары. Последняя проверка: " + now.Format("02.01 15:04"),
			Sequence:    int(now.Unix() / 3600),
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
