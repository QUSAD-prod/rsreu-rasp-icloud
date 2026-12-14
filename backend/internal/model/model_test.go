package model

import "testing"

func TestNormalizeDefaults(t *testing.T) {
	s := DefaultSettings()
	if err := s.Normalize(); err != nil {
		t.Fatal(err)
	}
	if s.WindowBack != 30 || s.WindowForward != 30 {
		t.Fatalf("дефолты поехали: %+v", s)
	}
	if !s.MirrorEnabled || s.MirrorStart != "01:00" || s.MirrorDelayMS != 400 {
		t.Fatalf("mirror-дефолты поехали: %+v", s)
	}
}

func TestNormalizeMirrorDelayDefault(t *testing.T) {
	s := DefaultSettings()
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
	s.MirrorWorkers = 1
	s.Normalize()
	if s.MirrorWorkers != 1 {
		t.Fatalf("mirror_workers=1 должен остаться 1, got %d", s.MirrorWorkers)
	}
	s.MirrorWorkers = 25
	s.Normalize()
	if s.MirrorWorkers != 25 {
		t.Fatalf("mirror_workers=25 должен остаться 25, got %d", s.MirrorWorkers)
	}
	s.MirrorWorkers = 64
	s.Normalize()
	if s.MirrorWorkers != 25 {
		t.Fatalf("mirror_workers=64 должен стать 25, got %d", s.MirrorWorkers)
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

func TestExplicitZeroRetriesAndHistory(t *testing.T) {
	s := DefaultSettings()
	s.Retries = 0
	s.WindowBack = 0
	if err := s.Normalize(); err != nil || s.Retries != 0 || s.WindowBack != 0 {
		t.Fatalf("ноль заменён настройками по умолчанию: %+v %v", s, err)
	}
}
