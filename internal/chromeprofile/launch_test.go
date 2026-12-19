package chromeprofile

import "testing"

func testStore() *Store {
	s := &Store{}
	s.Learn("notamsign", Profile{Dir: "Profile 1", Label: "Arbeit"})
	s.Mappings[0].URL = "https://notamsign.com"
	s.Learn("Meoluna", Profile{Dir: "Profile 2", Label: "Privat"})
	return s
}

func TestParseRequest(t *testing.T) {
	cases := []struct {
		in       string
		project  string
		hint     string
		explicit bool
		ok       bool
	}{
		{"Öffne notamsign im Arbeitsprofil", "notamsign", "Arbeits", true, true},
		{"öffne notamsign im Profil Arbeit.", "notamsign", "Arbeit", true, true},
		{"Öffne das Backend von Meoluna", "Meoluna", "", true, true},
		{"öffne Meoluna-Backend", "Meoluna", "", true, true},
		{"Öffne notamsign in Chrome", "notamsign", "", false, true},
		{"Öffne das Terminal", "", "", false, false},
		{"Wie spät ist es?", "", "", false, false},
	}
	for _, c := range cases {
		req, ok := ParseRequest(c.in)
		if ok != c.ok || req.Project != c.project || req.ProfileHint != c.hint || req.Explicit != c.explicit {
			t.Errorf("%q: got %+v ok=%v, want project=%q hint=%q explicit=%v ok=%v",
				c.in, req, ok, c.project, c.hint, c.explicit, c.ok)
		}
	}
}

func TestPlanExactLaunchesWithProfileDir(t *testing.T) {
	s := testStore()
	req, _ := ParseRequest("Öffne notamsign im Arbeitsprofil")
	a := s.Plan(req)
	if !a.Launch || len(a.Args) != 2 || a.Args[0] != "--profile-directory=Profile 1" || a.Args[1] != "https://notamsign.com" {
		t.Fatalf("Exact muss mit Profil-Verzeichnis + URL starten: %+v", a)
	}
}

func TestPlanUnknownAsksNeverLaunches(t *testing.T) {
	s := testStore()
	req, _ := ParseRequest("Öffne das Backend von Rückenwind")
	a := s.Plan(req)
	if a.Launch || a.Question == "" {
		t.Fatalf("Unbekannt muss Rückfrage sein, kein Launch: %+v", a)
	}
}

func TestPlanHintLearns(t *testing.T) {
	s := testStore()
	req, _ := ParseRequest("Öffne Rückenwind im Arbeitsprofil")
	a := s.Plan(req)
	if !a.Launch || a.Args[0] != "--profile-directory=Profile 1" {
		t.Fatalf("genanntes bekanntes Profil muss lernen + starten: %+v", a)
	}
	if s.Resolve("Rückenwind").Resolution != Exact {
		t.Fatal("Zuordnung muss gelernt sein (C-02: nur einmal fragen)")
	}
}

func TestPlanUnknownHintAsks(t *testing.T) {
	s := testStore()
	req, _ := ParseRequest("Öffne Rückenwind im Vereinsprofil")
	a := s.Plan(req)
	if a.Launch || a.Question == "" {
		t.Fatalf("unbekanntes Profil darf nie geraten werden: %+v", a)
	}
}

func TestPlanCandidateAsks(t *testing.T) {
	s := testStore()
	// Teilwort „nota“ ist nur Kandidat, nie stille Auswahl.
	a := s.Plan(Request{Project: "nota", Explicit: true})
	if a.Launch || a.Question == "" {
		t.Fatalf("Kandidat muss Rückfrage sein: %+v", a)
	}
}
