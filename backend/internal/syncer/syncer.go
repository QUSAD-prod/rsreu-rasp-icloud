package syncer

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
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
	FeedRetryAt   string   `json:"feed_retry_at,omitempty"`
	FeedError     string   `json:"feed_error,omitempty"`
	MirrorRetryAt string   `json:"mirror_retry_at,omitempty"`
	Running       bool     `json:"running"`
	SourceState   string   `json:"source_state"` // ok | down | unknown
	LastCheck     string   `json:"last_check"`
	LastSuccess   string   `json:"last_success"`
	Message       string   `json:"message"`
	NextRuns      []string `json:"next_runs"`
	ICSEvents     int      `json:"ics_events"`
	ICSUpdated    string   `json:"ics_updated"`
	Groups        int      `json:"groups"`
}

type Service struct {
	ctx           context.Context
	cancel        context.CancelFunc
	jobsMu        sync.Mutex
	jobs          sync.WaitGroup
	retry         *mirrorRetry
	feedAttempts  int
	pendingGroups map[int64]bool
	env           config.Env
	st            *store.Store
	cat           *catalog.Cache
	cr            *cron.Cron

	running       atomic.Bool
	mirrorRunning atomic.Bool
	mu            sync.RWMutex
	state         State
	feeds         map[string]int // ключ: faculty|group

	gmu     sync.Mutex
	groupMu map[string]*sync.Mutex

	pauseMu    sync.Mutex
	pauseUntil time.Time

	pruneID  cron.EntryID
	mirrorID cron.EntryID
}

func feedKey(faculty, group string) string { return faculty + "|" + group }

func New(env config.Env, st *store.Store, cat *catalog.Cache) *Service {
	s := &Service{
		env: env, st: st, cat: cat,
		cr:      cron.New(cron.WithLocation(env.Loc)),
		feeds:   map[string]int{},
		groupMu: map[string]*sync.Mutex{},
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.pendingGroups = make(map[int64]bool)
	s.state.SourceState = "unknown"
	if raw, ok := st.KVGet("mirror:last_ok"); ok {
		if _, err := time.Parse(time.RFC3339, raw); err == nil {
			s.state.LastSuccess = raw
		}
	}
	s.loadRecovery()
	if subs, err := st.Subscriptions(); err == nil {
		s.state.Groups = len(subs)
		for _, sub := range subs {
			s.loadFeed(sub.Faculty, sub.Group)
			if pending, _ := st.KVGet(registrationKey(sub.ID)); pending == "1" {
				s.feedFailure("Нужно завершить загрузку группы " + sub.Label)
			}
		}
	}
	return s
}

func (s *Service) FeedPath(faculty, group string) string {
	return filepath.Join(s.env.DataDir, "feeds", faculty+"-"+group+".ics")
}

func (s *Service) loadFeed(faculty, group string) {
	path := s.FeedPath(faculty, group)
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.feeds[feedKey(faculty, group)] = strings.Count(string(b), "\r\nBEGIN:VEVENT\r\n")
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
	s.resumeInterrupted()
	if err := s.st.InterruptRuns(time.Now().In(s.env.Loc).Format(time.RFC3339)); err != nil {
		log.Printf("журнал: %v", err)
	}
	if err := s.Reschedule(); err != nil {
		log.Printf("планировщик: %v", err)
	}
	if s.env.RunOnStart {
		s.launch(func() {
			if wait(s.ctx, 20*time.Second) == nil {
				s.startup()
			}
		})
	}
}

func (s *Service) Stop() {
	s.jobsMu.Lock()
	s.cancel()
	s.jobsMu.Unlock()
	s.mu.Lock()
	stopped := s.cr.Stop()
	s.mu.Unlock()
	<-stopped.Done()
	s.jobs.Wait()
}

func (s *Service) State() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := s.state
	st.Running = s.running.Load()
	st.NextRuns = nil
	if s.retry != nil && s.st.Settings().MirrorEnabled {
		st.MirrorRetryAt = s.retry.At
	}
	for _, e := range s.cr.Entries() {
		if e.ID != s.mirrorID {
			continue
		}
		st.NextRuns = append(st.NextRuns, e.Next.In(s.env.Loc).Format(time.RFC3339))
	}
	return st
}

func (s *Service) Reschedule() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.st.Settings()
	// пересоздаём кроновый планировщик целиком
	s.cr.Stop()
	s.cr = cron.New(cron.WithLocation(s.env.Loc))
	if _, err := s.cr.AddFunc("@every 1m", func() { s.launch(func() { s.recoverDue(time.Now()) }) }); err != nil {
		return err
	}
	s.pruneID, _ = s.cr.AddFunc("0 4 * * *", func() {
		if n, err := s.st.Prune(s.st.Settings().ArchiveRetentionDays); err == nil && n > 0 {
			log.Printf("архив: удалено %d старых записей", n)
		} else if err != nil {
			log.Printf("архив: ошибка очистки: %v", err)
		}
	})
	if cfg.MirrorEnabled {
		if _, err := time.Parse("15:04", cfg.MirrorStart); err != nil {
			return fmt.Errorf("некорректное время зеркала: %w", err)
		}
		p := strings.Split(cfg.MirrorStart, ":")
		h, _ := strconv.Atoi(p[0])
		m, _ := strconv.Atoi(p[1])
		s.mirrorID, _ = s.cr.AddFunc(fmt.Sprintf("%d %d * * *", m, h), func() { s.launch(func() { s.MirrorPass("cron", nil, MirrorOpts{}) }) })
	}
	s.cr.Start()
	log.Printf("планировщик: зеркало=%v в %s, чистка архива в 04:00",
		cfg.MirrorEnabled, cfg.MirrorStart)
	return nil
}

// RemoveFeed убирает фид удалённой подписки (события остаются в архиве).
func (s *Service) RemoveFeed(faculty, group string) {
	lock := s.groupLock("feed:"+faculty, group)
	lock.Lock()
	defer lock.Unlock()
	s.mu.Lock()
	delete(s.feeds, feedKey(faculty, group))
	s.mu.Unlock()
	if err := os.Remove(s.FeedPath(faculty, group)); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("ICS %s: %v", group, err)
	}
}

// Run — ручная и CLI-пересборка не обращаются к источнику.
// При старте/восстановлении также завершаем оборванные регистрации.
func (s *Service) Run(trigger string) {
	deadline := time.Now().Add(90 * time.Second)
	for !s.running.CompareAndSwap(false, true) {
		if time.Now().After(deadline) {
			log.Println("прогон уже идёт, пропускаю")
			return
		}
		if wait(s.ctx, 2*time.Second) != nil {
			return
		}
	}
	s.run(trigger)
}

func (s *Service) run(trigger string) {
	defer s.running.Store(false)

	cfg := s.st.Settings()
	subs, err := s.st.Subscriptions()
	if err != nil {
		log.Printf("подписки: %v", err)
		s.feedFailure("Не удалось прочитать подписки из базы")
		return
	}
	s.mu.Lock()
	s.state.Groups = len(subs)
	s.mu.Unlock()

	rebuilt, failed := 0, 0
	for _, sub := range subs {
		if s.ctx.Err() != nil {
			return
		}
		var err error
		if (trigger == "retry" || trigger == "startup") && cfg.MirrorEnabled && !s.mirrorRunning.Load() {
			pending, _ := s.st.KVGet(registrationKey(sub.ID))
			if pending == "1" || sub.LastSyncAt == "" {
				err = s.initializeGroup(sub)
			} else {
				err = s.publish(cfg, sub)
			}
		} else {
			err = s.publish(cfg, sub)
		}
		if err != nil {
			log.Printf("ICS %s: %v", sub.Group, err)
			failed++
			continue
		}
		rebuilt++
	}

	s.mu.RLock()
	totalEvents := 0
	for _, count := range s.feeds {
		totalEvents += count
	}
	s.mu.RUnlock()

	now := time.Now().In(s.env.Loc).Format(time.RFC3339)
	msg := fmt.Sprintf("фиды пересобраны из БД: %d групп (сбоев %d), событий: %d",
		rebuilt, failed, totalEvents)
	s.mu.Lock()
	s.state.LastCheck = now
	s.state.ICSEvents = totalEvents
	if rebuilt > 0 {
		s.state.ICSUpdated = now
	}
	if failed == 0 {
		s.state.FeedError = ""
		s.state.FeedRetryAt = ""
		s.feedAttempts = 0
	}
	s.state.Message = msg
	s.mu.Unlock()

	run := model.Run{StartedAt: now, Status: "running", Trigger: trigger}
	if id, err := s.st.AddRun(run); err == nil {
		run.ID = id
	} else {
		log.Printf("запись журнала: %v", err)
	}
	run.Status = "success"
	if failed > 0 {
		run.Status = "partial"
		if rebuilt == 0 {
			run.Status = "failed"
		}
		s.feedFailure(fmt.Sprintf("Не обновлено календарей: %d из %d", failed, len(subs)))
	}
	run.Message = msg
	run.FinishedAt = now
	if err := s.st.FinishRun(run); err != nil {
		log.Printf("завершение записи журнала: %v", err)
	}
	log.Printf("прогон[%s]: %s", trigger, msg)
}

// TriggerGroup — новая подписка. Группа уже покрыта БД → фид сразу
// пересобирается из неё; иначе одиночный проход группы по источнику.
// Параллельное открытие одной ссылки и автоматический догон не запускают
// два запроса одного семестра. Флаг в KV переживает остановку посреди группы.
func (s *Service) TriggerGroup(sub model.Subscription) {
	s.launch(func() {
		if err := s.initializeGroup(sub); err != nil && !errors.Is(err, ErrBusy) {
			log.Printf("догон группы %s: %v", sub.Group, err)
			s.feedFailure("Не завершено обновление группы " + sub.Label)
		}
	})
}

func registrationKey(id int64) string { return "register:pending:" + strconv.FormatInt(id, 10) }

func (s *Service) initializeGroup(sub model.Subscription) error {
	s.mu.Lock()
	if s.pendingGroups[sub.ID] {
		s.mu.Unlock()
		return ErrBusy
	}
	s.pendingGroups[sub.ID] = true
	s.mu.Unlock()
	defer func() {
		subs, err := s.st.Subscriptions()
		s.mu.Lock()
		delete(s.pendingGroups, sub.ID)
		if err == nil {
			s.state.Groups = len(subs)
		}
		s.mu.Unlock()
	}()
	cfg := s.st.Settings()
	covered, err := s.st.HasCoverage(sub.Faculty, sub.Group)
	if err != nil {
		return err
	}
	key := registrationKey(sub.ID)
	pending, _ := s.st.KVGet(key)
	if covered && pending != "1" {
		return s.publish(cfg, sub)
	}
	if err := s.st.KVSet(key, "1"); err != nil {
		return err
	}
	now := time.Now().In(s.env.Loc)
	run := model.Run{Faculty: sub.Faculty, Group: sub.Group,
		StartedAt: now.Format(time.RFC3339), Status: "running", Trigger: "register"}
	if id, err := s.st.AddRun(run); err == nil {
		run.ID = id
	} else {
		log.Printf("запись журнала: %v", err)
	}

	ctx, cancel := context.WithTimeout(s.ctx, 30*time.Minute)
	defer cancel()
	client := rsreu.New(s.env.SourceURL, s.env.UserAgent,
		time.Duration(cfg.RequestTimeoutSec)*time.Second, 0)
	delay := time.Duration(cfg.MirrorDelayMS) * time.Millisecond
	a, u, d, wok, wfail, ok := s.mirrorGroup(ctx, client, sub.Faculty, sub.Group, delay, mirrorScope{mode: "full"})
	run.Added, run.Updated, run.Removed = a, u, d
	run.WeeksOK, run.WeeksFailed = wok, wfail
	switch {
	case ok && wfail == 0 && wok > 0:
		run.Status = "success"
		run.Message = fmt.Sprintf("недель: %d, +%d ~%d −%d", wok, a, u, d)
	case wok > 0:
		run.Status = "partial"
		run.Message = fmt.Sprintf("недель: %d (сбоев %d), +%d ~%d −%d", wok, wfail, a, u, d)
	default:
		run.Status = "failed"
		run.Message = "группа не получена из источника"
	}
	if wok > 0 {
		if err := s.publish(cfg, sub); err != nil {
			log.Printf("догон группы %s: ICS: %v", sub.Group, err)
			run.Status = "failed"
			run.Message += "; календарь не записан"
		}
	}
	if ok && wfail == 0 && wok > 0 {
		if err := s.st.KVSet(key, ""); err != nil {
			run.Status = "partial"
			run.Message += "; не удалось сохранить отметку загрузки"
		}
	}
	run.FinishedAt = time.Now().In(s.env.Loc).Format(time.RFC3339)
	if err := s.st.FinishRun(run); err != nil {
		log.Printf("журнал регистрации: %v", err)
	}
	log.Printf("догон группы %s: %s", sub.Group, run.Status)
	if run.Status != "success" {
		return errors.New(run.Message)
	}
	return nil
}

func (s *Service) rebuildICS(cfg model.Settings, sub model.Subscription) error {
	lock := s.groupLock("feed:"+sub.Faculty, sub.Group)
	lock.Lock()
	defer lock.Unlock()

	now := time.Now().In(s.env.Loc)
	from := now.AddDate(0, 0, -cfg.WindowBack).Format(model.DateFormat)
	to := now.AddDate(0, 0, cfg.WindowForward).Format(model.DateFormat)

	covered, err := s.st.HasCoverage(sub.Faculty, sub.Group)
	if err != nil {
		return err
	}
	if !covered {
		return errNoCoverage
	}
	rows, err := s.st.Active(from, to, sub.Faculty, sub.Group)
	if err != nil {
		return err
	}
	events := make([]ical.Event, 0, len(rows)+1)
	for _, r := range rows {
		start, err1 := time.ParseInLocation("2006-01-02 15:04", r.Date+" "+r.Start, s.env.Loc)
		end, err2 := time.ParseInLocation("2006-01-02 15:04", r.Date+" "+r.End, s.env.Loc)
		if err1 != nil || err2 != nil || !end.After(start) {
			return fmt.Errorf("некорректное время занятия %s %s", r.Date, r.Start)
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
	if label == "" && s.cat != nil {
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
	path := s.FeedPath(sub.Faculty, sub.Group)
	if previous, err := os.ReadFile(path); err == nil && sameFeed(previous, data) {
		s.mu.Lock()
		s.feeds[feedKey(sub.Faculty, sub.Group)] = len(events)
		s.mu.Unlock()
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".feed-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(data)
	if writeErr == nil {
		writeErr = tmp.Sync()
	}
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	s.mu.Lock()
	s.feeds[feedKey(sub.Faculty, sub.Group)] = len(events)
	s.mu.Unlock()
	return nil
}

var ErrBusy = errors.New("прогон уже выполняется")

func (s *Service) Trigger() error {
	if !s.running.CompareAndSwap(false, true) {
		return ErrBusy
	}
	if !s.launch(func() { s.run("manual") }) {
		s.running.Store(false)
		return ErrBusy
	}
	return nil
}
