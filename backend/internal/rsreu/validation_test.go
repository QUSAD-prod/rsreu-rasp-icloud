package rsreu

import (
	"errors"
	"testing"
	"time"
)

func TestWeekSelectionAndMalformedTables(t *testing.T) {
	page := `<select name="date"><option value="2026-09-28"></option><option selected value="2026-10-05"></option><option value="2026-10-05"></option></select>`
	weeks, selected := WeekSelection(page)
	if len(weeks) != 2 || selected != "2026-10-05" {
		t.Fatalf("%v %q", weeks, selected)
	}
	monday := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
	broken := []string{
		page,
		"<table><tr><th>Время</th><th>5 октября</th></tr><tr><td>12:00–13:20</td><td>АВС</td></tr></table>",
		"<table><tr><th>Время</th><th>Пн</th></tr><tr><td>12:00–13:20</td><td>АВС</td>",
		"<table><tr><th>Время</th><th>Пн</th></tr><tr><td>12:00–10:20</td><td>АВС</td></tr></table>",
		"<table><tr><th>Время</th><th>Пн</th><th>Вт</th></tr><tr><td>12:00–13:20</td><td>АВС</td></tr></table>",
	}
	for _, html := range broken {
		if _, err := ParseWeek(html, monday, time.UTC); !errors.Is(err, ErrUnavailable) {
			t.Errorf("повреждённая таблица принята: %s (%v)", html, err)
		}
	}
}
