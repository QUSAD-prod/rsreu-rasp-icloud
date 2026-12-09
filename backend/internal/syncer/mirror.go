package syncer

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strconv"
	"time"

	"github.com/local/rsreu-schedule/internal/model"
	"github.com/local/rsreu-schedule/internal/rsreu"
)

// MirrorState — прогресс полного прохода зеркала (все факультеты/группы/даты).
// Хранится в kv, в runs не пишется: иначе ночной проход съел бы весь лог.
type MirrorState struct {
	Running      bool   `json:"running"`
	Interrupted  bool   `json:"interrupted,omitempty"`
	Trigger      string `json:"trigger"`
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

func (s *Service) TriggerMirror() error {
	if s.mirrorRunning.Load() {
		return ErrBusy
	}
	go s.MirrorPass("manual", nil)
	return nil
}

// MirrorPass — полный проход зеркала. faculties=nil → все факультеты каталога.
// Вежливость: пауза MirrorDelayMS между запросами; на каждую группу захватываем
// общий гейт running, чтобы уступить дорогу синку подписок и регистрации.
func (s *Service) MirrorPass(trigger string, faculties []string) {
	if !s.mirrorRunning.CompareAndSwap(false, true) {
		log.Println("зеркало: проход уже идёт, пропускаю")
		return
	}
	defer s.mirrorRunning.Store(false)

	cfg := s.st.Settings()
	now := time.Now().In(s.env.Loc)
	st := MirrorState{Running: true, Trigger: trigger, StartedAt: now.Format(time.RFC3339)}
	s.saveMirror(st)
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
		log.Printf("зеркало[%s]: групп %d/%d (сбоев %d), недель %d (сбоев %d), +%d ~%d −%d",
			trigger, st.GroupsDone, st.GroupsTotal, st.GroupsFailed, st.WeeksOK, st.WeeksFailed,
			st.Added, st.Updated, st.Removed)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Hour)
	defer cancel()

	if faculties == nil {
		ids, err := s.cat.RefreshAll(ctx)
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

	client := rsreu.New(s.env.SourceURL, s.env.UserAgent, 15*time.Second, 1)
	delay := time.Duration(cfg.MirrorDelayMS) * time.Millisecond
	start := time.Now()

	for i, g := range groups {
		for !s.running.CompareAndSwap(false, true) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
		st.Current = g.label + " (id: " + g.id + ")"
		s.saveMirror(st)
		a, u, d, wok, wfail, ok := s.mirrorGroup(ctx, client, g.faculty, g.id, delay)
		s.running.Store(false)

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
		s.saveMirror(st)
		if i < len(groups)-1 {
			time.Sleep(delay)
		}
		if ctx.Err() != nil {
			return
		}
	}

	// фиды подписок пересобираем из обновлённого зеркала
	if subs, err := s.st.Subscriptions(); err == nil {
		for _, sub := range subs {
			if err := s.rebuildICS(cfg, sub, false); err != nil {
				log.Printf("зеркало: ICS %s: %v", sub.Group, err)
			}
		}
	}
}

// mirrorGroup: страница группы → обнаруженные недели → коммит каждой недели.
// Сбой страницы группы → группу не трогаем; сбой отдельной недели → остальные коммитим.
func (s *Service) mirrorGroup(ctx context.Context, client *rsreu.Client, faculty, group string, delay time.Duration) (added, updated, removed, weeksOK, weeksFailed int, ok bool) {
	m := s.groupLock(faculty, group)
	m.Lock()
	defer m.Unlock()

	page, err := client.FetchGroupPage(ctx, faculty, group)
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

	type result struct {
		wk  rsreu.Week
		err error
	}
	results := make([]result, 0, len(weeks))
	for i, w := range weeks {
		if i > 0 {
			time.Sleep(delay)
		}
		ws, err := time.ParseInLocation(model.DateFormat, w, s.env.Loc)
		if err != nil {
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
		wk, ferr := client.FetchWeek(ctx, faculty, group, ws, s.env.Loc)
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
