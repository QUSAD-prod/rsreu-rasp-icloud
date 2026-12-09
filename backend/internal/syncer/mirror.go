package syncer

import (
	"context"
	"encoding/json"
	"errors"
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
	Running      bool   `json:"running"`
	Interrupted  bool   `json:"interrupted,omitempty"`
	Trigger      string `json:"trigger"`
	Mode         string `json:"mode,omitempty"` // full | incremental | current | range
	From         string `json:"from,omitempty"`
	To           string `json:"to,omitempty"`
	Workers      int    `json:"workers,omitempty"`
	StartedAt    string `json:"started_at"`
	FinishedAt   string `json:"finished_at,omitempty"`
	GroupsTotal  int    `json:"groups_total"`
	GroupsDone   int    `json:"groups_done"`
	GroupsFailed int    `json:"groups_failed"`
	WeeksOK      int    `json:"weeks_ok"`
	WeeksFailed  int    `json:"weeks_failed"`
	Added        int    `json:"added"`
	Updated      int    `json:"updated"`
	Removed      int    `json:"removed"`
	Current      string `json:"current,omitempty"`
	ETASec       int    `json:"eta_sec,omitempty"`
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
		s.st.KVSet("mirror:state", string(b))
	}
}

// MirrorOpts — режим ручного прохода. Пустой Mode → авто: full/incremental
// по покрытию БД. full — все недели заново; current — только текущая и
// будущие; range — недели, пересекающие период From..To.
type MirrorOpts struct {
	Mode string
	From string
	To   string
}

func (s *Service) TriggerMirror(opts MirrorOpts) error {
	if s.mirrorRunning.Load() {
		return ErrBusy
	}
	go s.MirrorPass("manual", nil, opts)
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
	defer func() {
		st.Running = false
		st.Current = ""
		st.ETASec = 0
		st.FinishedAt = time.Now().In(s.env.Loc).Format(time.RFC3339)
		s.saveMirror(st)
		_, hist := s.MirrorState()
		hist = append([]MirrorState{st}, hist...)
		if len(hist) > 14 {
			hist = hist[:14]
		}
		if b, err := json.Marshal(hist); err == nil {
			s.st.KVSet("mirror:history", string(b))
		}
		ok := st.GroupsTotal > 0 && st.GroupsDone == st.GroupsTotal && st.GroupsFailed == 0
		if ok {
			s.st.KVSet("mirror:last_ok", st.FinishedAt)
		}
		s.mu.Lock()
		if ok {
			s.state.SourceState = "ok"
			s.state.LastSuccess = st.FinishedAt
		} else {
			s.state.SourceState = "down"
		}
		s.mu.Unlock()
		log.Printf("зеркало[%s]: групп %d/%d (сбоев %d), недель %d (сбоев %d), +%d ~%d −%d",
			trigger, st.GroupsDone, st.GroupsTotal, st.GroupsFailed, st.WeeksOK, st.WeeksFailed,
			st.Added, st.Updated, st.Removed)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Hour)
	defer cancel()

	if faculties == nil {
		ids, err := fetchRetry(ctx, s, func() ([]string, error) { return s.cat.RefreshAll(ctx) })
		if err != nil {
			log.Printf("зеркало: каталог недоступен: %v", err)
			return
		}
		faculties = ids
	}
	type grp struct{ faculty, id, label string }
	groups := []grp{}
	for _, f := range faculties {
		c, _, err := s.cat.Get(ctx, f)
		if err != nil {
			log.Printf("зеркало: факультет %s: %v", f, err)
			continue
		}
		for _, g := range c.Groups {
			groups = append(groups, grp{f, strconv.Itoa(g.Value), g.Label})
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

	jobs := make(chan grp)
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
				current[w] = g.label + " (id: " + g.id + ")"
				setCurrent()
				s.saveMirror(st)
				mu.Unlock()

				a, u, d, wok, wfail, ok := s.mirrorGroup(ctx, client, g.faculty, g.id, delay, scope)

				mu.Lock()
				delete(current, w)
				if ok {
					st.GroupsDone++
				} else {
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
	if subs, err := s.st.Subscriptions(); err == nil {
		for _, sub := range subs {
			if err := s.rebuildICS(cfg, sub); err != nil {
				log.Printf("зеркало: ICS %s: %v", sub.Group, err)
			}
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
			time.Sleep(delay)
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
	weeks := rsreu.ParseWeeks(page)
	if len(weeks) == 0 {
		log.Printf("зеркало: группа %s: нет доступных дат", group)
		return 0, 0, 0, 0, 0, false
	}
	curMonday := rsreu.MondayOf(time.Now().In(s.env.Loc)).Format(model.DateFormat)
	var covered map[string]bool
	if scope.mode == "incremental" {
		covered = s.st.CoveredWeeks(faculty, group)
	}

	type result struct {
		wk  rsreu.Week
		err error
	}
	results := make([]result, 0, len(weeks))
	for _, w := range weeks {
		ws, err := time.ParseInLocation(model.DateFormat, w, s.env.Loc)
		if err != nil {
			continue
		}
		if !scope.want(w, curMonday, covered, s.env.Loc) {
			continue
		}
		if w == curMonday {
			// первая страница уже содержит текущую неделю — не ходим повторно
			wk, perr := rsreu.ParseWeek(page, ws, s.env.Loc)
			if errors.Is(perr, rsreu.ErrNoTable) {
				wk, perr = rsreu.Week{Start: ws, End: ws.AddDate(0, 0, 6)}, nil
			}
			results = append(results, result{wk, perr})
			continue
		}
		wk, ferr := fetchRetry(ctx, s, func() (rsreu.Week, error) {
			pace()
			return client.FetchWeek(ctx, faculty, group, ws, s.env.Loc)
		})
		results = append(results, result{wk, ferr})
	}

	for _, r := range results {
		if r.err != nil {
			weeksFailed++
			continue
		}
		weeksOK++
		a, u, d, err := s.st.ReplaceWeek(r.wk.Lessons, faculty, group,
			r.wk.Start.Format(model.DateFormat), r.wk.End.Format(model.DateFormat))
		if err != nil {
			log.Printf("зеркало: БД %s: %v", group, err)
			weeksOK--
			weeksFailed++
			continue
		}
		added += a
		updated += u
		removed += d
	}
	return added, updated, removed, weeksOK, weeksFailed, true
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
