package model

import "testing"

func TestNormalizeDefaults(t *testing.T) {
	s := DefaultSettings()
	if err := s.Normalize(); err != nil {
		t.Fatal(err)
	}
	if s.BackupKeep != 7 || s.WindowBack != 30 || s.WindowForward != 30 {
		t.Fatalf("дефолты поехали: %+v", s)
	}
}

func TestNormalizeBackupKeepClamp(t *testing.T) {
	s := DefaultSettings()
	s.BackupKeep = 1000
	s.Normalize()
	if s.BackupKeep != 90 {
		t.Fatalf("backup_keep=%d, want 90", s.BackupKeep)
	}
	s.BackupKeep = 0
	s.Normalize()
	if s.BackupKeep != 7 {
		t.Fatalf("backup_keep=0 должен стать 7, got %d", s.BackupKeep)
	}
}

func TestNormalizeRejects(t *testing.T) {
	for _, mut := range []func(*Settings){
		func(s *Settings) { s.Group = "" },
		func(s *Settings) { s.ScheduleMode = "hourly" },
		func(s *Settings) { s.Times = []string{"25:00"} },
		func(s *Settings) { s.Times = nil },
		func(s *Settings) { s.FailurePolicy = "yolo" },
		func(s *Settings) { s.ScheduleMode = "per_day"; s.ChecksPerDay = 25 },
	} {
		s := DefaultSettings()
		mut(&s)
		if err := s.Normalize(); err == nil {
			t.Fatalf("ожидалась ошибка для %+v", s)
		}
	}
}

func TestUIDStableAndGroupScoped(t *testing.T) {
	l := Lesson{Date: "2026-12-07", Start: "08:10", Slot: 0}
	a := l.UID("4", "882")
	if a != l.UID("4", "882") {
		t.Fatal("UID нестабилен")
	}
	if a == l.UID("4", "883") {
		t.Fatal("UID разных групп совпал")
	}
}
