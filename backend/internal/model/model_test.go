package model

import "testing"

func TestNormalizeDefaults(t *testing.T) {
	s := DefaultSettings()
	if err := s.Normalize(); err != nil {
		t.Fatal(err)
	}
	if s.BackupKeep != 3 || s.WindowBack != 30 || s.WindowForward != 30 {
		t.Fatalf("дефолты поехали: %+v", s)
	}
	if !s.MirrorEnabled || s.MirrorStart != "01:00" || s.MirrorDelayMS != 400 {
		t.Fatalf("mirror-дефолты поехали: %+v", s)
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
	if s.BackupKeep != 3 {
		t.Fatalf("backup_keep=0 должен стать 3, got %d", s.BackupKeep)
	}
	s.MirrorDelayMS = 0
	s.Normalize()
	if s.MirrorDelayMS != 400 {
		t.Fatalf("mirror_delay_ms=0 должен стать 400, got %d", s.MirrorDelayMS)
	}
}

func TestNormalizeRejects(t *testing.T) {
	for _, mut := range []func(*Settings){
		func(s *Settings) { s.MirrorStart = "25:00" },
	} {
		s := DefaultSettings()
		mut(&s)
		if err := s.Normalize(); err == nil {
			t.Fatalf("ожидалась ошибка для %+v", s)
		}
	}
}

func TestNormalizeMirrorWorkersClamp(t *testing.T) {
	s := DefaultSettings()
	s.MirrorWorkers = 0
	s.Normalize()
	if s.MirrorWorkers != 6 {
		t.Fatalf("mirror_workers=0 должен стать 6, got %d", s.MirrorWorkers)
	}
	s.MirrorWorkers = 2
	s.Normalize()
	if s.MirrorWorkers != 4 {
		t.Fatalf("mirror_workers=2 должен стать 4, got %d", s.MirrorWorkers)
	}
	s.MirrorWorkers = 64
	s.Normalize()
	if s.MirrorWorkers != 8 {
		t.Fatalf("mirror_workers=64 должен стать 8, got %d", s.MirrorWorkers)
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
