package chromeprofile

import (
	"regexp"
	"strings"
)

// Engine-Anbindung (Katalog C-01, C-02, N-01): Der Profilwechsel
// läuft nicht über UI-Klicks im Chrome-Menü, sondern über den
// offiziellen Startparameter --profile-directory. Das ist
// deterministisch, braucht keinen Desktop-Eingriff und kann nie im
// falschen Profil landen, solange die Zuordnung exakt aufgelöst ist.
// Alles andere (Kandidaten, unbekannt) endet in einer Rückfrage —
// die Engine führt dann nichts aus.

// Request ist ein erkannter Profil-Öffnen-Auftrag.
type Request struct {
	Project     string // gesprochenes Projekt, z. B. "notamsign"
	ProfileHint string // gesprochenes Profil, z. B. "Arbeits" aus „im Arbeitsprofil“, sonst ""
	Explicit    bool   // Profil/Backend wurde ausdrücklich genannt (sonst nur bei Exact verbrauchen)
}

var (
	// „öffne notamsign im Arbeitsprofil“ / „öffne notamsign im Profil Arbeit“
	reOpenInProfile = regexp.MustCompile(`(?i)^(?:öffne|oeffne|starte|zeig(?:e)?(?:\s+mir)?)\s+(.+?)\s+im\s+(?:(\S+?)profil|profil\s+(\S+))\.?$`)
	// „öffne das Backend von Meoluna“ / „öffne Meoluna-Backend“
	reOpenBackend = regexp.MustCompile(`(?i)^(?:öffne|oeffne|starte|zeig(?:e)?(?:\s+mir)?)\s+(?:das\s+)?(?:backend\s+von\s+(.+?)|(.+?)[-\s]backend)\.?$`)
	// „öffne notamsign in Chrome“
	reOpenInChrome = regexp.MustCompile(`(?i)^(?:öffne|oeffne|starte|zeig(?:e)?(?:\s+mir)?)\s+(.+?)\s+in\s+chrome\.?$`)
)

// ParseRequest erkennt Profil-Aufträge in einer Äußerung. ok=false
// heißt: kein Profil-Auftrag, normaler Router ist zuständig.
func ParseRequest(utterance string) (Request, bool) {
	s := strings.TrimSpace(utterance)
	if m := reOpenInProfile.FindStringSubmatch(s); m != nil {
		hint := m[2]
		if hint == "" {
			hint = m[3]
		}
		return Request{Project: cleanProject(m[1]), ProfileHint: strings.Trim(strings.TrimSpace(hint), ".,!?"), Explicit: true}, true
	}
	if m := reOpenBackend.FindStringSubmatch(s); m != nil {
		proj := m[1]
		if proj == "" {
			proj = m[2]
		}
		return Request{Project: cleanProject(proj), Explicit: true}, true
	}
	if m := reOpenInChrome.FindStringSubmatch(s); m != nil {
		// Nicht-explizit: Die Engine verbraucht das nur, wenn das
		// Projekt exakt zugeordnet ist — sonst ist es ein normaler
		// Öffnen-Befehl für den Router/Planer.
		return Request{Project: cleanProject(m[1])}, true
	}
	return Request{}, false
}

func cleanProject(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "„“\"'.")
	for _, art := range []string{"das ", "die ", "den ", "dem "} {
		if strings.HasPrefix(fold(s), art) {
			s = strings.TrimSpace(s[len(art):])
			break
		}
	}
	return s
}

// Action ist die gegatete Entscheidung für einen Request.
type Action struct {
	Launch   bool     // true: Chrome mit Args starten darf die Engine
	Args     []string // Chrome-Argumente, z. B. [--profile-directory=Profile 1, https://…]
	Question string   // Rückfrage, wenn Launch=false
	Mapping  *Mapping // verwendete Zuordnung bei Launch
}

// Plan entscheidet über einen Request. Regeln:
//   - Exakte Zuordnung → Launch mit deren Profil (und URL, falls hinterlegt).
//   - Gesprochenes Profil passt zu genau einer Zuordnung des Projekts
//     als Kandidat → trotzdem Rückfrage? Nein: Der Hint ist Klaus'
//     ausdrückliche Angabe; passt er exakt auf ein Label, wird das
//     gelernt und gestartet (C-02: einmal fragen, dann gelernt —
//     hier hat er es gleich mitgesagt).
//   - Sonst Rückfrage, kein Launch. Niemals raten.
func (s *Store) Plan(req Request) Action {
	res := s.Resolve(req.Project)
	if res.Resolution == Exact {
		return launchAction(res.Mapping)
	}
	if req.ProfileHint != "" {
		if m := s.byProfileLabel(req.ProfileHint); m != nil {
			// Klaus hat das Profil genannt: Zuordnung lernen, dann starten.
			s.Learn(req.Project, m.Profile)
			learned := s.Resolve(req.Project)
			if learned.Resolution == Exact {
				return launchAction(learned.Mapping)
			}
		}
		return Action{Question: "Das Profil „" + req.ProfileHint + "“ kenne ich noch nicht. " + res.Question(req.Project)}
	}
	return Action{Question: res.Question(req.Project)}
}

func (s *Store) byProfileLabel(hint string) *Mapping {
	h := fold(hint)
	var found *Mapping
	for i := range s.Mappings {
		label := fold(s.Mappings[i].Profile.Label)
		// „Arbeitsprofil“ → Hint „Arbeits“, Label z. B. „Arbeit“:
		// exakter Label-Treffer oder Label ist Präfix des Hints.
		if label == h || (label != "" && strings.HasPrefix(h, label)) {
			if found != nil && fold(found.Profile.Dir) != fold(s.Mappings[i].Profile.Dir) {
				return nil // mehrdeutig: nicht raten
			}
			found = &s.Mappings[i]
		}
	}
	return found
}

func launchAction(m *Mapping) Action {
	args := []string{"--profile-directory=" + m.Profile.Dir}
	if strings.TrimSpace(m.URL) != "" {
		args = append(args, m.URL)
	}
	return Action{Launch: true, Args: args, Mapping: m}
}

// ChromeArgsFor ist die reine Argument-Bildung für Tests/Logs.
func ChromeArgsFor(p Profile, url string) []string {
	return launchAction(&Mapping{Profile: p, URL: url}).Args
}
