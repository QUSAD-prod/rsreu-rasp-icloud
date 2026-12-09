package model

import (
	"crypto/sha1"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

const DateFormat = "2006-01-02"

type Settings struct {
	Faculty      string `json:"faculty"`
	Group        string `json:"group"`
	CalendarName string `json:"calendar_name"`
	Enabled      bool   `json:"enabled"`

	// times  = точные времена ("06:00","18:00")
	// per_day = N равномерных проверок в день, старт с StartTime
	ScheduleMode string   `json:"schedule_mode"`
	Times        []string `json:"times"`
	ChecksPerDay int      `json:"checks_per_day"`
	StartTime    string   `json:"start_time"`

	WindowBack    int `json:"window_back"`
	WindowForward int `json:"window_forward"`

	// keep_last | partial | warn
	FailurePolicy string `json:"failure_policy"`

	RequestTimeoutSec    int `json:"request_timeout_sec"`
	Retries              int `json:"retries"`
	WeekDelayMS          int `json:"week_delay_ms"`
	AlarmMinutes         int `json:"alarm_minutes"`
	ArchiveRetentionDays int `json:"archive_retention_days"`
	BackupKeep           int `json:"backup_keep"`

	FeedToken string `json:"feed_token"`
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
		Faculty: "4", Group: "882",
		CalendarName: "Расписание РГРТУ",
		Enabled:      true,
		ScheduleMode: "times",
		Times:        []string{"06:00"},
		ChecksPerDay: 1, StartTime: "06:00",
		WindowBack: 30, WindowForward: 30,
		FailurePolicy:        "keep_last",
		RequestTimeoutSec:    25,
		Retries:              3,
		WeekDelayMS:          900,
		AlarmMinutes:         0,
		ArchiveRetentionDays: 0,
		BackupKeep:           7,
	}
}

var hhmm = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

func (s *Settings) Normalize() error {
	s.Faculty = strings.TrimSpace(s.Faculty)
	s.Group = strings.TrimSpace(s.Group)
	if s.Faculty == "" || s.Group == "" {
		return fmt.Errorf("факультет и группа обязательны")
	}
	if strings.TrimSpace(s.CalendarName) == "" {
		s.CalendarName = "Расписание РГРТУ " + s.Group
	}
	if s.ScheduleMode != "times" && s.ScheduleMode != "per_day" {
		return fmt.Errorf("schedule_mode: times | per_day")
	}
	if s.ScheduleMode == "times" {
		clean := make([]string, 0, len(s.Times))
		seen := map[string]bool{}
		for _, t := range s.Times {
			t = strings.TrimSpace(t)
			if !hhmm.MatchString(t) {
				return fmt.Errorf("время %q должно быть HH:MM", t)
			}
			if !seen[t] {
				seen[t] = true
				clean = append(clean, t)
			}
		}
		if len(clean) == 0 {
			return fmt.Errorf("укажите хотя бы одно время проверки")
		}
		sort.Strings(clean)
		s.Times = clean
	} else {
		if s.ChecksPerDay < 1 || s.ChecksPerDay > 24 {
			return fmt.Errorf("checks_per_day: 1..24")
		}
		if !hhmm.MatchString(s.StartTime) {
			return fmt.Errorf("start_time должен быть HH:MM")
		}
	}
	switch s.FailurePolicy {
	case "keep_last", "partial", "warn":
	default:
		return fmt.Errorf("failure_policy: keep_last | partial | warn")
	}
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
	s.WeekDelayMS = clamp(s.WeekDelayMS, 0, 10000, 900)
	s.AlarmMinutes = clamp(s.AlarmMinutes, 0, 240, 0)
	s.BackupKeep = clamp(s.BackupKeep, 1, 90, 7)
	if s.ArchiveRetentionDays < 0 {
		s.ArchiveRetentionDays = 0
	}
	s.FeedToken = strings.TrimSpace(s.FeedToken)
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
}

type Run struct {
	ID          int64  `json:"id"`
	Faculty     string `json:"faculty"`
	Group       string `json:"group"`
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
