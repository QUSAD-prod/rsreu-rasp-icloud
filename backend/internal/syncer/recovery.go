package syncer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/local/rsreu-schedule/internal/model"
)

type mirrorTarget struct {
	Faculty string   `json:"faculty"`
	Group   string   `json:"group"`
	Label   string   `json:"label"`
	Weeks   []string `json:"weeks,omitempty"`
}

// В очереди только неуспешные группы. Если не удалось получить каталог,
// перезапрашиваем исходный набор факультетов: списка групп ещё нет.
type mirrorRetry struct {
	At        string         `json:"at"`
	Attempt   int            `json:"attempt"`
	Faculties []string       `json:"faculties"`
	Targets   []mirrorTarget `json:"targets,omitempty"`
	Mode      string         `json:"mode"`
	From      string         `json:"from,omitempty"`
	To        string         `json:"to,omitempty"`
}

func retryDelay(attempt int) time.Duration {
	delays := [...]time.Duration{5 * time.Minute, 15 * time.Minute, time.Hour, 3 * time.Hour}
	return delays[min(max(0, attempt-1), len(delays)-1)]
}

func (s *Service) saveRetry(plan *mirrorRetry) {
	s.mu.Lock()
	s.retry = plan
	s.mu.Unlock()
	b, err := json.Marshal(plan)
	if err == nil {
		err = s.st.KVSet("mirror:retry", string(b))
	}
	if err != nil {
		log.Printf("зеркало: не записан план восстановления: %v", err)
	}
}

func (s *Service) loadRecovery() {
	if raw, ok := s.st.KVGet("mirror:retry"); ok {
		var plan *mirrorRetry
		if json.Unmarshal([]byte(raw), &plan) == nil && plan != nil && plan.At != "" {
			s.retry = plan
		}
	}
	ms, _ := s.MirrorState()
	if s.retry != nil || ms.Running || ms.Interrupted || ms.GroupsFailed > 0 || ms.WeeksFailed > 0 || ms.FacultiesFailed > 0 {
		s.state.SourceState = "partial"
	} else if s.state.LastSuccess != "" {
		s.state.SourceState = "ok"
	}
	if ms.FeedsFailed > 0 {
		s.feedFailure("Не все календари были записаны перед перезапуском")
	}
}

func (s *Service) resumeInterrupted() {
	ms, _ := s.MirrorState()
	if ms.Running {
		ms.Running = false
		ms.Interrupted = true
		ms.Message = "Проход прерван перезапуском"
		ms.FinishedAt = time.Now().In(s.env.Loc).Format(time.RFC3339)
		s.saveMirror(ms)
	}
	if ms.Interrupted && s.retry == nil {
		s.saveRetry(&mirrorRetry{At: time.Now().In(s.env.Loc).Format(time.RFC3339), Attempt: 1, Mode: ms.Mode, From: ms.From, To: ms.To})
	}
}

// Не запускаем фоновую работу после Stop и не закрываем SQLite под работающими задачами.
func (s *Service) launch(fn func()) bool {
	s.jobsMu.Lock()
	defer s.jobsMu.Unlock()
	if s.ctx.Err() != nil {
		return false
	}
	s.jobs.Add(1)
	go func() { defer s.jobs.Done(); fn() }()
	return true
}

func (s *Service) feedFailure(message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.FeedError = message
	if s.state.FeedRetryAt == "" {
		s.feedAttempts++
		s.state.FeedRetryAt = time.Now().In(s.env.Loc).Add(retryDelay(s.feedAttempts)).Format(time.RFC3339)
	}
}

func due(stamp string, now time.Time) bool {
	at, err := time.Parse(time.RFC3339, stamp)
	return err == nil && !now.Before(at)
}

// Проверка раз в минуту; повтор зеркала и локальная сборка ICS независимы.
// Запросы к вузу не выполняем, если администратор отключил зеркало.
func (s *Service) recoverDue(now time.Time) {
	if s.ctx.Err() != nil {
		return
	}
	if s.st.Settings().MirrorEnabled && s.mirrorRunning.CompareAndSwap(false, true) {
		s.mu.RLock()
		plan := s.retry
		s.mu.RUnlock()
		if plan != nil && due(plan.At, now) {
			s.mirrorPass("retry", plan.Faculties, MirrorOpts{Mode: plan.Mode, From: plan.From, To: plan.To, retry: plan})
		} else {
			s.mirrorRunning.Store(false)
		}
	}
	if !s.running.CompareAndSwap(false, true) {
		return
	}
	s.mu.Lock()
	retry := due(s.state.FeedRetryAt, now)
	if retry {
		s.state.FeedRetryAt = ""
	}
	s.mu.Unlock()
	if retry {
		s.run("retry")
	} else {
		s.running.Store(false)
	}
}

func (s *Service) startup() {
	if s.ctx.Err() != nil {
		return
	}
	s.mu.RLock()
	plan := s.retry
	s.mu.RUnlock()
	if s.st.Settings().MirrorEnabled {
		if plan != nil && due(plan.At, time.Now()) {
			s.recoverDue(time.Now())
			return
		}
		now := time.Now().In(s.env.Loc)
		if full, _ := s.mirrorMode(now); plan == nil && (full || missedNightly(now, s.st.Settings().MirrorStart, s.State().LastSuccess)) {
			s.MirrorPass("startup", nil, MirrorOpts{})
			return
		}
	}
	s.Run("startup")
}

func wait(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

var errNoCoverage = errors.New("для группы ещё не получено расписание")

func (s *Service) publish(cfg model.Settings, sub model.Subscription) error {
	if err := s.rebuildICS(cfg, sub); err != nil {
		return err
	}
	if err := s.st.TouchSubscription(sub.ID, time.Now().In(s.env.Loc).Format(time.RFC3339)); err != nil {
		return fmt.Errorf("не удалось обновить отметку подписки: %w", err)
	}
	return nil
}

// Наличие занятий в будущем не доказывает, что прошлой ночью сервер был включён.
// Догон нужен, только если пропущен последний слот в часовом поясе расписания.
func missedNightly(now time.Time, start, lastSuccess string) bool {
	clock, err := time.Parse("15:04", start)
	if err != nil {
		return false
	}
	scheduled := time.Date(now.Year(), now.Month(), now.Day(), clock.Hour(), clock.Minute(), 0, 0, now.Location())
	if scheduled.After(now) {
		scheduled = scheduled.AddDate(0, 0, -1)
	}
	last, err := time.Parse(time.RFC3339, lastSuccess)
	return err != nil || last.Before(scheduled)
}
