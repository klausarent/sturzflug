package chromeprofile

import (
	"path/filepath"
	"testing"
)

func seedStore(t *testing.T) *Store {
	t.Helper()
	s, err := Load(filepath.Join(t.TempDir(), "profiles.json"))
	if err != nil {
		t.Fatal(err)
	}
	s.Learn("notamsign", Profile{Dir: "Profile 1", Label: "Arbeit"}, "netco dashboard")
	s.Learn("Meoluna", Profile{Dir: "Profile 2", Label: "Projekte"})
	s.Learn("Landorya", Profile{Dir: "Profile 3", Label: "Privat"})
	s.Learn("Rückenwind", Profile{Dir: "Profile 1", Label: "Arbeit"}, "rueckenwind")
	return s
}

// C-01: Gespeichertes Projekt wird exakt aufgelöst.
func TestResolveExact(t *testing.T) {
	s := seedStore(t)
	r := s.Resolve("notamsign")
	if r.Resolution != Exact || r.Mapping.Profile.Dir != "Profile 1" {
		t.Fatalf("Resolve = %+v", r)
	}
	// Alias zählt auch als exakt.
	if r := s.Resolve("NetCo Dashboard"); r.Resolution != Exact {
		t.Fatalf("Alias: %+v", r)
	}
	// Groß-/Kleinschreibung egal.
	if r := s.Resolve("MEOLUNA"); r.Resolution != Exact {
		t.Fatalf("Case: %+v", r)
	}
}

// C-02: Unbekanntes Projekt wird nicht geraten.
func TestResolveUnknownNoGuess(t *testing.T) {
	s := seedStore(t)
	r := s.Resolve("EISENLAST")
	if r.Resolution != Unknown || r.Mapping != nil {
		t.Fatalf("Resolve = %+v, want unknown ohne Auswahl", r)
	}
	if q := r.Question("EISENLAST"); q == "" {
		t.Fatal("Rückfrage fehlt")
	}
}

// N-04-Muster: Teilwort-Treffer sind Kandidaten, keine Auswahl.
func TestResolvePartialIsCandidates(t *testing.T) {
	s := seedStore(t)
	r := s.Resolve("wind")
	if r.Resolution != Candidates || len(r.Candidates) != 1 {
		t.Fatalf("Resolve = %+v, want 1 Kandidat (Rückenwind)", r)
	}
	q := r.Question("wind")
	if q == "" {
		t.Fatal("Rückfrage mit Kandidaten fehlt")
	}
}

// C-02: Nach der Antwort ist die Zuordnung gelernt und persistent.
func TestLearnAndPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.json")
	s, _ := Load(path)
	s.Learn("EISENLAST", Profile{Dir: "Profile 4", Label: "Shops"})
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if r := s2.Resolve("eisenlast"); r.Resolution != Exact || r.Mapping.Profile.Dir != "Profile 4" {
		t.Fatalf("nach Reload: %+v", r)
	}
}

// Learn ersetzt eine bestehende Zuordnung statt zu duplizieren.
func TestLearnReplaces(t *testing.T) {
	s := seedStore(t)
	s.Learn("Meoluna", Profile{Dir: "Profile 5", Label: "Neu"})
	if len(s.Mappings) != 4 {
		t.Fatalf("Mappings = %d, want 4", len(s.Mappings))
	}
	if r := s.Resolve("Meoluna"); r.Mapping.Profile.Dir != "Profile 5" {
		t.Fatalf("Resolve = %+v", r)
	}
}

// N-01: Falsches aktives Profil wird als Konflikt gemeldet.
func TestConflict(t *testing.T) {
	s := seedStore(t)
	if c := s.Conflict("notamsign", "Profile 3"); c == nil {
		t.Fatal("Konflikt nicht erkannt (aktiv Privat, zugeordnet Arbeit)")
	}
	if c := s.Conflict("notamsign", "Profile 1"); c != nil {
		t.Fatal("falscher Konflikt bei richtigem Profil")
	}
	if c := s.Conflict("Unbekannt", "Profile 1"); c != nil {
		t.Fatal("ohne Zuordnung kein Konflikt, sondern Rückfrage-Pfad")
	}
}
