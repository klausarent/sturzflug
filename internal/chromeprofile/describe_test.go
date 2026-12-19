package chromeprofile

import (
	"strings"
	"testing"
)

func TestDescribeActiveAndSwitch(t *testing.T) {
	s := &Store{}
	s.Learn("notamsign", Profile{Dir: "Profile 1", Label: "Arbeit"})
	s.Learn("privat", Profile{Dir: "Default", Label: "Privat"})
	got := s.DescribeActive("Profile 1")
	if !strings.Contains(got, "Arbeit") || !strings.Contains(got, "notamsign") {
		t.Fatalf("C-09 Auskunft, got %q", got)
	}
	if got := s.DescribeActive("Profile 7"); !strings.Contains(got, "keine Projekt-Zuordnung") {
		t.Fatalf("C-09 unbekannt ehrlich, got %q", got)
	}
	p := s.SwitchPlan("privat", "https://example.invalid/seite")
	if !p.Launch || p.ProfileDir != "Default" || p.URL == "" {
		t.Fatalf("C-13 Wechsel mit gleicher Seite, got %+v", p)
	}
	if p := s.SwitchPlan("unbekannt", "https://x.de"); p.Launch || p.Ask == "" {
		t.Fatalf("C-13 unbekannt = Rückfrage, got %+v", p)
	}
}
