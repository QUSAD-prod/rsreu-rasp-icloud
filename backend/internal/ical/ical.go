package ical

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

type Event struct {
	UID          string
	Start, End   time.Time
	Summary      string
	Description  string
	Location     string
	Sequence     int
	LastModified time.Time
	AlarmMinutes int
}

func esc(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, ";", `\;`)
	s = strings.ReplaceAll(s, ",", `\,`)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\n", `\n`)
	return s
}

// RFC5545: строки ≤ 75 октетов, перенос CRLF + пробел, безопасно по рунам
func fold(line string) string {
	if len(line) <= 75 {
		return line
	}
	var b strings.Builder
	limit, cur := 75, 0
	for _, r := range line {
		n := utf8.RuneLen(r)
		if cur+n > limit {
			b.WriteString("\r\n ")
			cur, limit = 1, 75
		}
		b.WriteRune(r)
		cur += n
	}
	return b.String()
}

const mskTZ = `BEGIN:VTIMEZONE
TZID:Europe/Moscow
X-LIC-LOCATION:Europe/Moscow
BEGIN:STANDARD
DTSTART:19700101T000000
TZOFFSETFROM:+0300
TZOFFSETTO:+0300
TZNAME:MSK
END:STANDARD
END:VTIMEZONE`

func Build(calName, tzName string, events []Event, refresh time.Duration, stamp time.Time) []byte {
	useTZ := tzName == "Europe/Moscow"
	dt := func(t time.Time) string {
		if useTZ {
			return "DTSTART;TZID=" + tzName + ":" + t.Format("20060102T150405")
		}
		return "DTSTART:" + t.UTC().Format("20060102T150405Z")
	}
	dtEnd := func(t time.Time) string {
		if useTZ {
			return "DTEND;TZID=" + tzName + ":" + t.Format("20060102T150405")
		}
		return "DTEND:" + t.UTC().Format("20060102T150405Z")
	}

	L := []string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"PRODID:-//rsreu-schedule//RU",
		"CALSCALE:GREGORIAN",
		"METHOD:PUBLISH",
		"X-WR-CALNAME:" + esc(calName),
		"NAME:" + esc(calName),
		"X-WR-TIMEZONE:" + tzName,
		fmt.Sprintf("REFRESH-INTERVAL;VALUE=DURATION:PT%dM", int(refresh.Minutes())),
		fmt.Sprintf("X-PUBLISHED-TTL:PT%dM", int(refresh.Minutes())),
	}
	if useTZ {
		L = append(L, strings.Split(mskTZ, "\n")...)
	}

	for _, e := range events {
		lm := e.LastModified
		if lm.IsZero() {
			lm = stamp
		}
		L = append(L,
			"BEGIN:VEVENT",
			"UID:"+e.UID,
			"DTSTAMP:"+lm.UTC().Format("20060102T150405Z"),
			fmt.Sprintf("SEQUENCE:%d", e.Sequence),
			dt(e.Start), dtEnd(e.End),
			"SUMMARY:"+esc(e.Summary),
			"DESCRIPTION:"+esc(e.Description),
			"LOCATION:"+esc(e.Location),
			"LAST-MODIFIED:"+lm.UTC().Format("20060102T150405Z"),
			"STATUS:CONFIRMED",
			"TRANSP:OPAQUE",
		)
		if e.AlarmMinutes > 0 {
			L = append(L,
				"BEGIN:VALARM", "ACTION:DISPLAY",
				"DESCRIPTION:"+esc(e.Summary),
				fmt.Sprintf("TRIGGER:-PT%dM", e.AlarmMinutes),
				"END:VALARM")
		}
		L = append(L, "END:VEVENT")
	}
	L = append(L, "END:VCALENDAR")

	out := make([]string, 0, len(L))
	for _, l := range L {
		out = append(out, fold(strings.TrimRight(l, "\r\n")))
	}
	return []byte(strings.Join(out, "\r\n") + "\r\n")
}
