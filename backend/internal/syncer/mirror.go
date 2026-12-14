package syncer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/local/rsreu-schedule/internal/model"
	"github.com/local/rsreu-schedule/internal/rsreu"
)

// MirrorState — прогресс прохода зеркала (все факультеты/группы).
// Хранится в kv, в runs не пишется: иначе ночной проход съел бы весь лог.
type MirrorState struct {
	FacultiesFailed int    `json:"faculties_failed"`
	FeedsFailed     int    `json:"feeds_failed"`
	Message         string `json:"message,omitempty"`
	Running         bool   `json:"running"`
	Interrupted     bool   `json:"interrupted,omitempty"`
	Trigger         string `json:"trigger"`
	Mode            string `json:"mode,omitempty"` // full | incremental | current | range
	From            string `json:"from,omitempty"`
	To              string `json:"to,omitempty"`
	Workers         int    `json:"workers,omitempty"`
	StartedAt       string `json:"started_at"`
	FinishedAt      string `json:"finished_at,omitempty"`
	GroupsTotal     int    `json:"groups_total"`
	GroupsDone      int    `json:"groups_done"`
	GroupsFailed    int    `json:"groups_failed"`
	WeeksOK         int    `json:"weeks_ok"`
	WeeksFailed     int    `json:"weeks_failed"`
	Added           int    `json:"added"`
	Updated         int    `json:"updated"`
	Removed         int    `json:"removed"`
	Current         string `json:"current,omitempty"`
	ETASec          int    `json:"eta_sec,omitempty"`
}

func (s *Service) MirrorState() (MirrorState, []MirrorState) {
	var st MirrorState
	if raw, ok := s.st.KVGet("mirror:state"); ok {
		json.Unmarshal([]byte(raw), &st)
	}
	var hist []MirrorState
	if raw, ok := s.st.KVGet("mirror:history"); ok {
		json.Unmarshal([]byte(raw), &hist)
	}
	return st, hist
}

func (s *Service) saveMirror(st MirrorState) {
	if b, err := json.Marshal(st); err == nil {
		if err := s.st.KVSet("mirror:state", string(b)); err != nil {
			log.Printf("зеркало: статус: %v", err)
		}
	}
}

// MirrorOpts — режим ручного прохода. Пустой Mode → авто: full/incremental
// по покрытию БД. full — все недели заново; current — только текущая и
// будущие; range — недели, пересекающие период From..To.
type MirrorOpts struct {
	retry *mirrorRetry
	Mode  string
	From  string
	To    string
}

func (s *Service) TriggerMirror(opts MirrorOpts) error {
	if !s.mirrorRunning.CompareAndSwap(false, true) {
		return ErrBusy
	}
	if !s.launch(func() { s.mirrorPass("manual", nil, opts) }) {
		s.mirrorRunning.Store(false)
		return ErrBusy
	}
	return nil
}

// mirrorMode решает, нужен ли полный проход. БД пуста или отстала (нет даже
// текущей недели, а недавнего успешного прохода не было) → full. Иначе
// incremental: текущая+будущие недели и непокрытые прошлые (догоняем пробелы).
func (s *Service) mirrorMode(now time.Time) (bool, string) {
	total, newest := s.st.CoverageSummary()
	if total == 0 {
		return true, "БД пуста"
	}
	curMonday := rsreu.MondayOf(now).Format(model.DateFormat)
	if newest >= curMonday {
		return false, "БД свежая"
	}
	// текущей недели нет: либо источник её не предлагает (каникулы), либо
	// БД отстала. Недавний успешный проход → доверяем БД.
	if raw, ok := s.st.KVGet("mirror:last_ok"); ok {
		if t, err := time.Parse(time.RFC3339, raw); err == nil && now.Sub(t) <= 36*time.Hour {
			return false, "источник не предлагает текущую неделю"
		}
	}
	return true, "БД отстала"
}

// mirrorScope — какие недели группы переспрашиваем в этом проходе.
type mirrorScope struct {
	only     []string
	failed   *[]string
	mode     string // full | incremental | current | range
	from, to string
}

func (sc mirrorScope) want(w, curMonday string, covered map[string]bool, loc *time.Location) bool {
	switch sc.mode {
	case "full":
		return true
	case "current":
		return w >= curMonday
	case "range":
		ws, err := time.ParseInLocation(model.DateFormat, w, loc)
		if err != nil {
			return false
		}
		return w <= sc.to && ws.AddDate(0, 0, 6).Format(model.DateFormat) >= sc.from
	default: // incremental: текущая+будущие всегда, прошлые — только пробелы
		return w >= curMonday || !covered[w]
	}
}

// MirrorPass — проход зеркала пулом воркеров (1–25). faculties=nil → все
// факультеты каталога. opts.Mode пуст → авто по покрытию БД.
// Пауза MirrorDelayMS между запросами каждого воркера; при сбое запроса все
// воркеры останавливаются на 5 секунд и запрос повторяется.
func (s *Service) MirrorPass(trigger string, faculties []string, opts MirrorOpts) {
	if !s.mirrorRunning.CompareAndSwap(false, true) {
		log.Println("зеркало: проход уже идёт, пропускаю")
		return
	}
	s.mirrorPass(trigger, faculties, opts)
}

func (s *Service) mirrorPass(trigger string, faculties []string, opts MirrorOpts) {
	defer s.mirrorRunning.Store(false)

	cfg := s.st.Settings()
	now := time.Now().In(s.env.Loc)
	scope := mirrorScope{mode: opts.Mode, from: opts.From, to: opts.To}
	reason := "ручной режим"
	if scope.mode == "" {
		full, r := s.mirrorMode(now)
		reason = r
		scope.mode = "incremental"
		if full {
			scope.mode = "full"
		}
	}
	workers := cfg.MirrorWorkers
	if workers < 1 {
		workers = 6
	}
	st := MirrorState{Running: true, Trigger: trigger, Mode: scope.mode,
		From: opts.From, To: opts.To, Workers: workers,
		StartedAt: now.Format(time.RFC3339)}
	s.saveMirror(st)
	log.Printf("зеркало[%s]: режим %s (%s), воркеров %d", trigger, scope.mode, reason, workers)
	var failed []mirrorTarget
	defer func() {
		st.Running = false
		st.Current = ""
		st.ETASec = 0
		st.FinishedAt = time.Now().In(s.env.Loc).Format(time.RFC3339)
		complete := st.GroupsTotal > 0 && st.GroupsDone == st.GroupsTotal && st.GroupsFailed == 0 && st.WeeksFailed == 0 && st.FacultiesFailed == 0
		if !complete {
			if s.ctx.Err() != nil {
				st.Interrupted = true
			}
			if st.Message == "" {
				st.Message = fmt.Sprintf("Сбои: факультетов %d, групп %d, недель %d", st.FacultiesFailed, st.GroupsFailed, st.WeeksFailed)
			}
			attempt := 1
			if opts.retry != nil {
				attempt += opts.retry.Attempt
			}
			targets := failed
			if st.FacultiesFailed > 0 || st.GroupsFailed+st.GroupsDone != st.GroupsTotal {
				// Неполный каталог/остановка: оставшиеся группы неизвестны.
				targets = nil
			}
			s.saveRetry(&mirrorRetry{At: time.Now().In(s.env.Loc).Add(retryDelay(attempt)).Format(time.RFC3339), Attempt: attempt, Targets: targets, Faculties: faculties, Mode: scope.mode, From: opts.From, To: opts.To})
		} else {
			// Ручное обновление дня/периода не отменяет отложенный ночной догон.
			if opts.retry != nil || scope.mode == "full" || scope.mode == "incremental" {
				s.saveRetry(nil)
			}
			if scope.mode != "range" && st.WeeksOK > 0 {
				if err := s.st.KVSet("mirror:last_ok", st.FinishedAt); err != nil {
					log.Printf("зеркало: отметка успеха: %v", err)
				}
			}
		}
		if st.FeedsFailed > 0 {
			s.feedFailure(fmt.Sprintf("Не удалось обновить календари: %d", st.FeedsFailed))
		}
		s.saveMirror(st)
		_, hist := s.MirrorState()
		hist = append([]MirrorState{st}, hist...)
		if len(hist) > 14 {
			hist = hist[:14]
		}
		if b, err := json.Marshal(hist); err == nil {
			if err := s.st.KVSet("mirror:history", string(b)); err != nil {
				log.Printf("зеркало: история: %v", err)
			}
		}
		s.mu.Lock()
		s.state.LastCheck = st.FinishedAt
		switch {
		case complete:
			s.state.SourceState = "ok"
			if scope.mode != "range" && st.WeeksOK > 0 {
				s.state.LastSuccess = st.FinishedAt
			}
		case st.WeeksOK > 0:
			s.state.SourceState = "partial"
		default:
			s.state.SourceState = "down"
		}
		s.mu.Unlock()
		log.Printf("зеркало[%s]: групп %d/%d (сбоев %d), недель %d (сбоев %d), +%d ~%d −%d; сбоев ICS: %d",
			trigger, st.GroupsDone, st.GroupsTotal, st.GroupsFailed, st.WeeksOK, st.WeeksFailed,
			st.Added, st.Updated, st.Removed, st.FeedsFailed)
	}()

	ctx, cancel := context.WithTimeout(s.ctx, 12*time.Hour)
	defer cancel()
	var groups []mirrorTarget
	if opts.retry != nil && len(opts.retry.Targets) > 0 {
		groups = opts.retry.Targets
	} else {
		ids := faculties
		if ids == nil {
			for _, f := range s.cat.Faculties() {
				ids = append(ids, strconv.Itoa(f.Value))
			}
		}
		seen := make(map[string]bool)
		for _, f := range ids {
			if ctx.Err() != nil {
				st.FacultiesFailed++
				break
			}
			var stale bool
			c, err := fetchRetry(ctx, s, func() (rsreu.CatalogCache, error) {
				cc, old, err := s.cat.Get(ctx, f)
				stale = old
				return cc, err
			})
			if err != nil || stale {
				st.FacultiesFailed++
				log.Printf("зеркало: факультет %s: устаревший каталог=%v, ошибка=%v", f, stale, err)
				if err != nil {
					continue
				}
			}
			for _, g := range c.Groups {
				id := strconv.Itoa(g.Value)
				key := feedKey(f, id)
				if !seen[key] {
					groups = append(groups, mirrorTarget{Faculty: f, Group: id, Label: g.Label})
					seen[key] = true
				}
			}
		}
	}
	st.GroupsTotal = len(groups)
	s.saveMirror(st)
	if len(groups) == 0 {
		return
	}

	client := rsreu.New(s.env.SourceURL, s.env.UserAgent,
		time.Duration(cfg.RequestTimeoutSec)*time.Second, 0)
	delay := time.Duration(cfg.MirrorDelayMS) * time.Millisecond
	start := time.Now()

	var mu sync.Mutex
	current := map[int]string{}
	setCurrent := func() { // под mu
		parts := make([]string, 0, len(current))
		for w := 0; w < workers; w++ {
			if c, ok := current[w]; ok {
				parts = append(parts, c)
			}
		}
		st.Current = strings.Join(parts, ", ")
	}

	jobs := make(chan mirrorTarget)
	go func() {
		defer close(jobs)
		for _, g := range groups {
			select {
			case jobs <- g:
			case <-ctx.Done():
				return
			}
		}
	}()

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for g := range jobs {
				if ctx.Err() != nil {
					return
				}
				mu.Lock()
				current[w] = g.Label + " (id: " + g.Group + ")"
				setCurrent()
				s.saveMirror(st)
				mu.Unlock()

				work := scope
				var failedWeeks []string
				work.only = g.Weeks
				work.failed = &failedWeeks
				a, u, d, wok, wfail, ok := s.mirrorGroup(ctx, client, g.Faculty, g.Group, delay, work)
				if len(failedWeeks) > 0 {
					g.Weeks = failedWeeks
				}

				mu.Lock()
				delete(current, w)
				if ok && wfail == 0 {
					st.GroupsDone++
				} else {
					failed = append(failed, g)
					st.GroupsFailed++
				}
				st.WeeksOK += wok
				st.WeeksFailed += wfail
				st.Added += a
				st.Updated += u
				st.Removed += d
				done := st.GroupsDone + st.GroupsFailed
				if done > 0 && done < len(groups) {
					st.ETASec = int(time.Since(start).Seconds() / float64(done) * float64(len(groups)-done))
				}
				setCurrent()
				s.saveMirror(st)
				mu.Unlock()
			}
		}(w)
	}
	wg.Wait()

	// фиды подписок пересобираем из обновлённой БД
	if ctx.Err() != nil {
		st.FeedsFailed++
		return
	}
	subs, err := s.st.Subscriptions()
	if err != nil {
		st.FeedsFailed++
		log.Printf("зеркало: подписки: %v", err)
		return
	}
	targets := make(map[string]bool, len(groups))
	for _, g := range groups {
		targets[feedKey(g.Faculty, g.Group)] = true
	}
	for _, g := range failed {
		targets[feedKey(g.Faculty, g.Group)] = false
	}
	for _, sub := range subs {
		success, requested := targets[feedKey(sub.Faculty, sub.Group)]
		if !requested {
			continue
		}
		if ctx.Err() != nil {
			st.FeedsFailed++
			return
		}
		var err error
		if success {
			err = s.publish(cfg, sub)
		} else {
			// Сохраняем изменения удачных недель, но не отмечаем всю группу обновлённой.
			err = s.rebuildICS(cfg, sub)
			if errors.Is(err, errNoCoverage) {
				continue
			}
		}
		if err != nil {
			st.FeedsFailed++
			log.Printf("зеркало: ICS %s: %v", sub.Group, err)
		}
	}
}

// mirrorGroup: страница группы → обнаруженные недели → коммит каждой недели.
// scope решает, какие недели переспрашивать.
// Сбой страницы группы → группу не трогаем; сбой отдельной недели → остальные коммитим.
func (s *Service) mirrorGroup(ctx context.Context, client *rsreu.Client, faculty, group string, delay time.Duration, scope mirrorScope) (added, updated, removed, weeksOK, weeksFailed int, ok bool) {
	m := s.groupLock(faculty, group)
	m.Lock()
	defer m.Unlock()

	first := true
	pace := func() {
		if !first {
			_ = wait(ctx, delay)
		}
		first = false
	}
	page, err := fetchRetry(ctx, s, func() (string, error) {
		pace()
		return client.FetchGroupPage(ctx, faculty, group)
	})
	if err != nil {
		log.Printf("зеркало: группа %s: %v", group, err)
		return 0, 0, 0, 0, 0, false
	}
	weeks, selected := rsreu.WeekSelection(page)
	if len(weeks) == 0 {
		log.Printf("зеркало: группа %s: нет доступных дат", group)
		return 0, 0, 0, 0, 0, false
	}
	curMonday := rsreu.MondayOf(time.Now().In(s.env.Loc)).Format(model.DateFormat)
	if selected == "" {
		selected = curMonday
	}
	var covered map[string]bool
	if scope.mode == "incremental" {
		covered = s.st.CoveredWeeks(faculty, group)
	}

	if len(scope.only) > 0 {
		// Граница воскресенья не должна превратить сбойную дату в "уже покрытую".
		weeks = scope.only
	}
	for _, w := range weeks {
		if len(scope.only) == 0 && !scope.want(w, curMonday, covered, s.env.Loc) {
			continue
		}
		ws, parseErr := time.ParseInLocation(model.DateFormat, w, s.env.Loc)
		if parseErr != nil {
			weeksFailed++
			continue
		}
		var wk rsreu.Week
		var err error
		if w == selected {
			wk, err = rsreu.ParseWeek(page, ws, s.env.Loc)
			if errors.Is(err, rsreu.ErrNoTable) {
				wk, err = rsreu.Week{Start: ws, End: ws.AddDate(0, 0, 6), MissingTable: true}, nil
			}
		} else {
			wk, err = fetchRetry(ctx, s, func() (rsreu.Week, error) {
				pace()
				return client.FetchWeek(ctx, faculty, group, ws, s.env.Loc)
			})
		}
		// Сохраняем каждую подтверждённую неделю сразу. Отмена запроса
		// не отбрасывает уже обработанную часть семестра.
		if err == nil {
			var a, u, d int
			a, u, d, err = s.st.ReplaceSourceWeek(wk.Lessons, faculty, group, w, wk.End.Format(model.DateFormat), wk.MissingTable)
			if err == nil {
				added += a
				updated += u
				removed += d
				weeksOK++
				continue
			}
		}
		if scope.failed != nil {
			*scope.failed = append(*scope.failed, w)
		}
		weeksFailed++
		log.Printf("зеркало: группа %s, неделя %s: %v", group, w, err)
	}
	return added, updated, removed, weeksOK, weeksFailed, weeksFailed == 0
}

// ─────────── общий гейт ошибок ───────────

// pauseAll останавливает все воркеры на d (не сокращает уже идущую паузу).
func (s *Service) pauseAll(d time.Duration) {
	s.pauseMu.Lock()
	if t := time.Now().Add(d); t.After(s.pauseUntil) {
		s.pauseUntil = t
	}
	s.pauseMu.Unlock()
}

func (s *Service) waitGate(ctx context.Context) error {
	for {
		s.pauseMu.Lock()
		d := time.Until(s.pauseUntil)
		s.pauseMu.Unlock()
		if d <= 0 {
			return ctx.Err()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
		}
	}
}

// fetchRetry — запрос с повтором после общей 5-секундной паузы всех воркеров.
// HTTP 4xx (кроме 429) не повторяем: бессмысленно.
func fetchRetry[T any](ctx context.Context, s *Service, fn func() (T, error)) (T, error) {
	var zero T
	attempts := s.st.Settings().Retries + 1
	for i := 0; ; i++ {
		if err := s.waitGate(ctx); err != nil {
			return zero, err
		}
		v, err := fn()
		if err == nil {
			return v, nil
		}
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		if errors.Is(err, rsreu.ErrClientError) || i >= attempts-1 {
			return zero, err
		}
		log.Printf("зеркало: сбой запроса (%v) — пауза 5 с, повтор %d/%d", err, i+2, attempts)
		s.pauseAll(5 * time.Second)
	}
}
