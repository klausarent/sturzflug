package chromeprofile

import "testing"

// Property (N-01/N-02): Resolve darf Exact nur bei exakter
// Übereinstimmung mit Projekt/Alias liefern — Teilworte und
// fremde Namen sind höchstens Kandidaten, nie eine stille Auswahl.
func FuzzResolveExactOnlyOnExactMatch(f *testing.F) {
	f.Add("notamsign")
	f.Add("nota")
	f.Add("notamsign backend")
	f.Add("")
	f.Add("meoluna")
	f.Fuzz(func(t *testing.T, spoken string) {
		s := &Store{}
		s.Learn("notamsign", Profile{Dir: "Profile 1", Label: "Arbeit"}, "nota-backend")
		s.Learn("Meoluna", Profile{Dir: "Profile 2", Label: "Privat"})
		res := s.Resolve(spoken)
		if res.Resolution == Exact {
			q := fold(spoken)
			ok := fold(res.Mapping.Project) == q
			for _, a := range res.Mapping.Aliases {
				if fold(a) == q {
					ok = true
				}
			}
			if !ok {
				t.Fatalf("Exact ohne exakte Übereinstimmung: %q -> %s", spoken, res.Mapping.Project)
			}
		}
		// Plan ohne Exact und ohne Hint darf nie starten.
		if res.Resolution != Exact {
			if a := s.Plan(Request{Project: spoken, Explicit: true}); a.Launch {
				t.Fatalf("Plan startet ohne Exact: %q", spoken)
			}
		}
	})
}
