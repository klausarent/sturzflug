// Package chromeprofile verwaltet die Zuordnung Projekt → Chrome-Profil
// (Testkatalog C-01, C-02, C-09, N-01).
//
// Klaus arbeitet mit 8 Chrome-Profilen, je Projekt ein anderes. Das
// falsche Profil bedeutet falsche Anmeldung — deshalb gilt:
//   - Aufgelöst wird nur aus gespeicherten Zuordnungen, nie geraten.
//   - Unbekanntes Projekt → einmal Rückfrage, Antwort wird gelernt
//     (Learn) und nie wieder gefragt.
//   - Mehrdeutige Treffer → Kandidaten zur Rückfrage, keine Auswahl
//     per Wahrscheinlichkeit.
//   - Konflikt-Erkennung: Ist ein anderes Profil aktiv als das
//     zugeordnete, meldet das Paket den Konflikt, bevor irgendetwas
//     im falschen Profil eingegeben wird (N-01).
//
// Persistenz als JSON-Datei neben der Config (atomar, 0600), gleiches
// Muster wie das Gesprächsgedächtnis. Reine Logik + Datei-IO.
package chromeprofile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Profile ist ein Chrome-Profil: Verzeichnisname im Chrome-User-Data-
// Ordner („Default“, „Profile 1“, …) plus Anzeige-Name.
type Profile struct {
	Dir   string `json:"dir"`
	Label string `json:"label"`
}

// Mapping ordnet ein Projekt (plus gesprochene Aliasse) einem Profil zu.
type Mapping struct {
	Project string   `json:"project"`
	Aliases []string `json:"aliases,omitempty"`
	Profile Profile  `json:"profile"`
	URL     string   `json:"url,omitempty"` // optionale Zielseite (Backend), sonst nur Profil öffnen
}

// Store ist die gelernte Zuordnungsliste.
type Store struct {
	mu       sync.Mutex
	path     string
	Mappings []Mapping `json:"mappings"`
}

// Load liest die Zuordnungen von path. Fehlende Datei = leerer Store.
func Load(path string) (*Store, error) {
	s := &Store{path: path}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, s); err != nil {
		return nil, fmt.Errorf("chromeprofile: %s nicht lesbar: %w", path, err)
	}
	s.path = path
	return s, nil
}

// Save schreibt den Store atomar (Temp-Datei + Rename, 0600).
func (s *Store) Save() error {
	if s.path == "" {
		return fmt.Errorf("chromeprofile: kein Pfad gesetzt")
	}
	s.mu.Lock()
	snapshot := &Store{path: s.path, Mappings: append([]Mapping(nil), s.Mappings...)}
	s.mu.Unlock()
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	tmp, err := os.CreateTemp(dir, ".chrome-profiles-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, s.path)
}

func fold(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// Resolution ist das Ergebnis einer Projekt-Auflösung.
type Resolution int

const (
	// Exact: genau eine gespeicherte Zuordnung trifft exakt.
	Exact Resolution = iota
	// Candidates: keine exakte, aber mögliche Zuordnungen — Rückfrage.
	Candidates
	// Unknown: gar keine Zuordnung — Rückfrage, Antwort lernen.
	Unknown
)

// Result trägt die Auflösung plus ggf. Kandidaten für die Rückfrage.
type Result struct {
	Resolution Resolution
	Mapping    *Mapping  // nur bei Exact gesetzt
	Candidates []Mapping // nur bei Candidates gesetzt
}

// Resolve löst einen gesprochenen Projektnamen auf. Exakt heißt:
// Projektname oder Alias stimmt (gefaltet) überein. Teilwort-Treffer
// sind nur Kandidaten, nie eine stille Auswahl.
func (s *Store) Resolve(spoken string) Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resolveLocked(spoken)
}

func (s *Store) resolveLocked(spoken string) Result {
	q := fold(spoken)
	if q == "" {
		return Result{Resolution: Unknown}
	}
	for i := range s.Mappings {
		m := &s.Mappings[i]
		if fold(m.Project) == q {
			return Result{Resolution: Exact, Mapping: m}
		}
		for _, a := range m.Aliases {
			if fold(a) == q {
				return Result{Resolution: Exact, Mapping: m}
			}
		}
	}
	var cand []Mapping
	for _, m := range s.Mappings {
		if strings.Contains(fold(m.Project), q) || strings.Contains(q, fold(m.Project)) {
			cand = append(cand, m)
			continue
		}
		for _, a := range m.Aliases {
			if strings.Contains(fold(a), q) || strings.Contains(q, fold(a)) {
				cand = append(cand, m)
				break
			}
		}
	}
	if len(cand) > 0 {
		return Result{Resolution: Candidates, Candidates: cand}
	}
	return Result{Resolution: Unknown}
}

// Learn speichert die Zuordnung für ein Projekt (aus der einmaligen
// Rückfrage) und ersetzt eine vorhandene Zuordnung desselben Projekts.
func (s *Store) Learn(project string, profile Profile, aliases ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.learnLocked(project, profile, aliases...)
}

func (s *Store) learnLocked(project string, profile Profile, aliases ...string) {
	for i := range s.Mappings {
		if fold(s.Mappings[i].Project) == fold(project) {
			s.Mappings[i].Profile = profile
			if len(aliases) > 0 {
				s.Mappings[i].Aliases = aliases
			}
			return
		}
	}
	s.Mappings = append(s.Mappings, Mapping{Project: project, Aliases: aliases, Profile: profile})
}

// Conflict prüft, ob das aktuell aktive Profil (Verzeichnisname) vom
// zugeordneten abweicht (N-01). nil = kein Konflikt oder keine
// Zuordnung (dann entscheidet Resolve/Rückfrage, nicht der Konflikt).
func (s *Store) Conflict(spokenProject, activeProfileDir string) *Mapping {
	s.mu.Lock()
	defer s.mu.Unlock()
	res := s.resolveLocked(spokenProject)
	if res.Resolution != Exact {
		return nil
	}
	if fold(res.Mapping.Profile.Dir) == fold(activeProfileDir) {
		return nil
	}
	return res.Mapping
}

// Question formuliert die kurze Rückfrage für eine nicht-exakte
// Auflösung — mit Kandidaten, wenn es welche gibt (N-02-Muster:
// Titel/Kandidaten nennen statt raten).
func (r Result) Question(spoken string) string {
	switch r.Resolution {
	case Candidates:
		names := make([]string, len(r.Candidates))
		for i, c := range r.Candidates {
			names[i] = fmt.Sprintf("%s (%s)", c.Project, c.Profile.Label)
		}
		return fmt.Sprintf("Welches Profil meinst du für %s? Möglich: %s.", spoken, strings.Join(names, ", "))
	default:
		return fmt.Sprintf("In welchem Chrome-Profil läuft %s? Die Antwort merke ich mir.", spoken)
	}
}
