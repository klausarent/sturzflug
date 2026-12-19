package intention

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAssessCatalog(t *testing.T) {
	// I-01
	a := Assess("Ich muss noch die Rechnung an Herrn X schicken.")
	if a.Kind != Task || !strings.Contains(a.Task, "Rechnung") || a.Question == "" {
		t.Fatalf("I-01 falsch: %+v", a)
	}
	// I-02
	a = Assess("Das mit dem Server muss ich mir morgen ansehen.")
	if a.Kind != Task || a.When != "morgen" {
		t.Fatalf("I-02 falsch: %+v", a)
	}
	// I-03
	a = Assess("Vielleicht sollte ich das Design komplett neu machen")
	if a.Kind != Thought || a.Question != "" {
		t.Fatalf("I-03 falsch: %+v", a)
	}
	// I-04
	a = Assess("Der Kunde wartet schon seit gestern.")
	if a.Kind != Ambiguous || !strings.Contains(a.Question, "Kunde") {
		t.Fatalf("I-04 falsch: %+v", a)
	}
	// Imperativ gehört dem Router.
	if a = Assess("Öffne Chrome"); a.Kind != None {
		t.Fatalf("Imperativ muss None sein: %+v", a)
	}
	if a = Assess("Wie spät ist es?"); a.Kind != None {
		t.Fatalf("Frage muss None sein: %+v", a)
	}
}

func TestStoreAddOpenSummary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "intention.json")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 19, 3, 0, 0, 0, time.Local)
	if !s.Add("Rechnung schicken", "morgen", now) {
		t.Fatal("Add muss true sein")
	}
	if s.Add("Rechnung schicken", "morgen", now) {
		t.Fatal("Duplikat darf nicht doppelt angelegt werden")
	}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(s2.Open()) != 1 {
		t.Fatalf("offene Punkte falsch: %+v", s2.Open())
	}
	sum := s2.Summary(now)
	if !strings.Contains(sum, "Rechnung schicken") || !strings.Contains(sum, "morgen") || !strings.Contains(sum, "Stand") {
		t.Fatalf("Summary unvollständig: %s", sum)
	}
}
