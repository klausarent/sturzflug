package onboarding

import (
	"path/filepath"
	"testing"
	"time"
)

func TestStageRules(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.Local)
	s := NewState()
	if err := s.Skip(StageExercises, now); err == nil {
		t.Fatal("Stufe 4 darf nicht übersprungen werden")
	}
	if err := s.Skip(StageEnroll, now); err != nil {
		t.Fatalf("Enrollment optional überspringbar: %v", err)
	}
	if err := s.Complete(StageHardware, "", now); err == nil {
		t.Fatal("ohne Prüf-Nachweis kein Bestehen")
	}
	if err := s.Complete(StageHardware, "doctor ok", now); err != nil {
		t.Fatal(err)
	}
	if next, ok := s.NextOpen(); !ok || next != StageInstall {
		t.Fatalf("Wiederaufnahme an erster offener Stufe, got %v", next)
	}
}

func TestFinishedWithoutEnrollment(t *testing.T) {
	now := time.Now()
	s := NewState()
	for n := 1; n <= 11; n++ {
		s.PassExercise(n)
	}
	s.ScopeChosen = "private"
	_ = s.Skip(StageEnroll, now)
	for _, st := range []Stage{StageHardware, StageInstall, StageUnderstand, StageExercises, StageLimits, StageFinish} {
		if err := s.Complete(st, "check ok", now); err != nil {
			t.Fatalf("Stufe %d: %v", st, err)
		}
	}
	if !s.Finished() || s.Enrolled {
		t.Fatalf("abgeschlossen ohne Enrollment, got finished=%v enrolled=%v", s.Finished(), s.Enrolled)
	}
}

func TestOfferTiming(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.Local)
	s := NewState()
	s.Sessions = 2
	if ShouldOfferEnrollment(s, now, false) {
		t.Fatal("nicht in den ersten Sitzungen anbieten")
	}
	s.Sessions = 5
	if !ShouldOfferEnrollment(s, now, false) {
		t.Fatal("nach einigen Sitzungen anbieten")
	}
	if ShouldOfferEnrollment(s, now, true) {
		t.Fatal("nie während Pause/Meeting/Aufgabe")
	}
	s.RecordOffer(now, true)
	if ShouldOfferEnrollment(s, now.AddDate(0, 0, 1), false) {
		t.Fatal("Cooldown nach Ablehnung")
	}
	if !ShouldOfferEnrollment(s, now.AddDate(0, 0, 4), false) {
		t.Fatal("nach Cooldown wieder anbieten")
	}
	s.Enrolled = true
	if ShouldOfferEnrollment(s, now.AddDate(0, 0, 60), false) {
		t.Fatal("enrolled = kein Angebot mehr")
	}
}

func TestStoreRoundtrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "onboarding.json")
	st, err := LoadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	st.State.Sessions = 7
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	st2, err := LoadStore(path)
	if err != nil || st2.State.Sessions != 7 {
		t.Fatalf("Reload: %+v %v", st2, err)
	}
}
