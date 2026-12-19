package intention

import (
	"strings"
	"testing"
	"time"
)

func TestRoutineProposedOnlyAfterThreeDays(t *testing.T) {
	l := NewPatternLog()
	day := time.Date(2026, 12, 17, 8, 0, 0, 0, time.Local)
	l.Observe("morgens Search Console prüfen", day)
	l.Observe("morgens Search Console prüfen", day.AddDate(0, 0, 1))
	if l.Proposal("morgens Search Console prüfen") != "" {
		t.Fatal("I-05: vor dem 3. Tag kein Vorschlag")
	}
	l.Observe("morgens Search Console prüfen", day.AddDate(0, 0, 2))
	if l.Proposal("morgens Search Console prüfen") == "" {
		t.Fatal("I-05: ab 3 Tagen Vorschlag als Frage")
	}
	if _, ok := l.RoutineFor("morgens Search Console prüfen"); ok {
		t.Fatal("ohne Ja keine Routine")
	}
	l.Decline("morgens Search Console prüfen")
	if l.Proposal("morgens Search Console prüfen") != "" {
		t.Fatal("Ablehnung wird respektiert")
	}
}

func TestRoutineRunExternalStepsConfirm(t *testing.T) {
	r := Routine{Name: "Morgen-Check", Steps: []RoutineStep{
		{Name: "GSC öffnen"}, {Name: "Bericht senden", External: true}}}
	p := r.PlanRun()
	if !p.NeedsConfirm || len(p.ConfirmEach) != 1 {
		t.Fatalf("I-06: Außenwirkung einzeln bestätigen, got %+v", p)
	}
}

func TestReplaceAndPause(t *testing.T) {
	s := &Store{}
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.Local)
	s.Add("Rechnung schicken", "", now)
	s.Replace("Rechnung schicken", "Angebot schicken", "", now)
	open := s.Open()
	if len(open) != 1 || open[0].Task != "Angebot schicken" {
		t.Fatalf("I-08: nur neue Aufgabe aktiv, got %+v", open)
	}
	s.SetPaused("Angebot schicken", true)
	if !strings.Contains(s.Summary(now), "pausiert") {
		t.Fatalf("I-07: pausiert sichtbar, got %q", s.Summary(now))
	}
}

func TestCleanTaskUmlaut(t *testing.T) {
	a := Assess("Ich muss noch änderungen am Server prüfen.")
	if a.Kind != Task || !strings.HasPrefix(a.Task, "Änderungen") {
		t.Fatalf("Umlaut am Aufgabenanfang nicht zerschneiden, got %+v", a)
	}
}
