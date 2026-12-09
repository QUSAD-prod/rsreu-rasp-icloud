package rsreu

import (
	"os"
	"testing"
	"time"
)

func TestParseWeekFixture(t *testing.T) {
	b, err := os.ReadFile("testdata/week-2026-12-07.html")
	if err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation("Europe/Moscow")
	ws := time.Date(2026, 12, 7, 0, 0, 0, 0, loc)
	w, err := ParseWeek(string(b), ws, loc)
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Lessons) < 20 {
		t.Fatalf("пар всего %d, ожидалось >= 20", len(w.Lessons))
	}
	found := false
	for _, l := range w.Lessons {
		if l.Date == "2026-12-12" && l.Kind == "Лаб" && l.Subgroup == "1" &&
			l.Subject == "Архитектуры вычислительных систем" && l.Room == "ауд. 155" {
			found = true
		}
		if l.Subject == "" || l.Start == "" || l.End == "" {
			t.Fatalf("пустые поля: %+v", l)
		}
	}
	if !found {
		t.Fatal("не найдена лаба 12.12 п.г.1 ауд.155")
	}
}

func TestMondayOf(t *testing.T) {
	loc := time.UTC
	for _, d := range []int{7, 8, 9, 10, 11, 12, 13} {
		m := MondayOf(time.Date(2026, 12, d, 15, 0, 0, 0, loc))
		if m.Day() != 7 || m.Weekday() != time.Monday {
			t.Fatalf("MondayOf(%d) = %v", d, m)
		}
	}
}
