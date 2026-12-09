package model

import (
	"crypto/sha1"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

const DateFormat = "2006-01-02"

type Settings struct {
	WindowBack    int `json:"window_back"`
	WindowForward int `json:"window_forward"`

	RequestTimeoutSec    int `json:"request_timeout_sec"`
	Retries              int `json:"retries"`
	AlarmMinutes         int `json:"alarm_minutes"`
	ArchiveRetentionDays int `json:"archive_retention_days"`
	BackupKeep           int `json:"backup_keep"`

	// зеркало источника: все факультеты/группы, nightly; подписки обновляются из него
	MirrorEnabled bool   `json:"mirror_enabled"`
	MirrorStart   string `json:"mirror_start"`
	MirrorDelayMS int    `json:"mirror_delay_ms"`
	MirrorWorkers int    `json:"mirror_workers"`
}

type Subscription struct {
	ID         int64  `json:"id"`
	Faculty    string `json:"faculty"`
	Group      string `json:"group"`
	Label      string `json:"label"`
	Token      string `json:"token"`
	CreatedAt  string `json:"created_at"`
	LastSyncAt string `json:"last_sync_at"`
}

func DefaultSettings() Settings {
	return Settings{
		WindowBack: 30, WindowForward: 30,
		RequestTimeoutSec:    25,
		Retries:              3,
		AlarmMinutes:         0,
		ArchiveRetentionDays: 0,
		BackupKeep:           3,
		MirrorEnabled:        true,
		MirrorStart:          "01:00",
		MirrorDelayMS:        400,
		MirrorWorkers:        6,
	}
}

var hhmm = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

func (s *Settings) Normalize() error {
	clamp := func(v, lo, hi, def int) int {
		if v == 0 {
			return def
		}
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}
	s.WindowBack = clamp(s.WindowBack, 0, 365, 30)
	s.WindowForward = clamp(s.WindowForward, 1, 365, 30)
	s.RequestTimeoutSec = clamp(s.RequestTimeoutSec, 5, 120, 25)
	s.Retries = clamp(s.Retries, 0, 6, 3)
	s.AlarmMinutes = clamp(s.AlarmMinutes, 0, 240, 0)
	s.BackupKeep = clamp(s.BackupKeep, 1, 90, 3)
	if s.ArchiveRetentionDays < 0 {
		s.ArchiveRetentionDays = 0
	}
	if !hhmm.MatchString(s.MirrorStart) {
		return fmt.Errorf("mirror_start должен быть HH:MM")
	}
	s.MirrorDelayMS = clamp(s.MirrorDelayMS, 100, 10000, 400)
	s.MirrorWorkers = clamp(s.MirrorWorkers, 4, 8, 6)
	return nil
}

type Lesson struct {
	Date     string `json:"date"`
	Start    string `json:"start"`
	End      string `json:"end"`
	Kind     string `json:"kind"`
	Subject  string `json:"subject"`
	Subgroup string `json:"subgroup"`
	Teacher  string `json:"teacher"`
	Room     string `json:"room"`
	Raw      string `json:"raw"`
	Slot     int    `json:"slot"`
}

// UID стабилен для «слота» (дата+время+индекс подгруппы), поэтому Apple
// обновляет событие, а не создаёт новое.
func (l Lesson) UID(faculty, group string) string {
	h := sha1.Sum([]byte(fmt.Sprintf("%s|%s|%s|%s|%d", faculty, group, l.Date, l.Start, l.Slot)))
	return fmt.Sprintf("rsreu-%s-%s-%s-%d-%s@rsreu-schedule",
		group, l.Date, strings.ReplaceAll(l.Start, ":", ""), l.Slot, hex.EncodeToString(h[:4]))
}

func (l Lesson) Hash() string {
	h := sha1.Sum([]byte(strings.Join([]string{l.End, l.Kind, l.Subject, l.Subgroup, l.Teacher, l.Room}, "\x1f")))
	return hex.EncodeToString(h[:8])
}

type Event struct {
	ID        int64  `json:"id"`
	UID       string `json:"uid"`
	Faculty   string `json:"faculty"`
	Group     string `json:"group"`
	Label     string `json:"label,omitempty"`
	Date      string `json:"date"`
	Start     string `json:"start"`
	End       string `json:"end"`
	Kind      string `json:"kind"`
	Subject   string `json:"subject"`
	Subgroup  string `json:"subgroup"`
	Teacher   string `json:"teacher"`
	Room      string `json:"room"`
	Raw       string `json:"raw"`
	Sequence  int    `json:"sequence"`
	FirstSeen string `json:"first_seen"`
	LastSeen  string `json:"last_seen"`
	RemovedAt string `json:"removed_at,omitempty"`
	Active    bool   `json:"active"`

	// Groups — объединённая пара: одинаковые дата/время/предмет/препод/аудитория
	// у нескольких групп. Заполнено только в обзоре «все группы»; одиночные
	// события используют Faculty/Group/Label выше.
	Groups []EventGroup `json:"groups,omitempty"`
}

type EventGroup struct {
	Faculty string `json:"faculty"`
	Group   string `json:"group"`
	Label   string `json:"label,omitempty"`
}

type Run struct {
	ID          int64  `json:"id"`
	Faculty     string `json:"faculty"`
	Group       string `json:"group"`
	Label       string `json:"label,omitempty"`
	StartedAt   string `json:"started_at"`
	FinishedAt  string `json:"finished_at,omitempty"`
	Status      string `json:"status"`
	Trigger     string `json:"trigger"`
	Message     string `json:"message"`
	WeeksOK     int    `json:"weeks_ok"`
	WeeksFailed int    `json:"weeks_failed"`
	Added       int    `json:"added"`
	Updated     int    `json:"updated"`
	Removed     int    `json:"removed"`
}

type Stats struct {
	ArchiveTotal int    `json:"archive_total"`
	WindowActive int    `json:"window_active"`
	TodayCount   int    `json:"today_count"`
	Removed      int    `json:"removed"`
	DBSizeBytes  int64  `json:"db_size_bytes"`
	FirstDate    string `json:"first_date"`
	LastDate     string `json:"last_date"`
}

func TokenEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
