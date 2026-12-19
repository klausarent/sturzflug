// Package onboarding ist die Zustandsmaschine des Luno-
// Onboardings (Stufen 0–6, Konzept 2026-12-19) als reine Logik
// plus JSON-Store. Entscheidungen von Klaus sind eingebaut:
//   - Stufe 2 (Enrollment) ist optional und überspringbar; das
//     Onboarding gilt auch ohne sie als abgeschlossen, das
//     Angebot wird später wiederholt (ShouldOfferEnrollment).
//   - Stufe 4 (Übungen) ist nicht überspringbar (Stopp-Nachweis).
//   - Jede Stufe endet mit Systemprüfung, nicht mit Weiter-Klick:
//     Complete verlangt einen bestandenen Check-Nachweis.
//   - Abbruch speichert keine halben Stufen; Neustart setzt an
//     der ersten offenen Stufe fort.
package onboarding

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Stage ist eine Onboarding-Stufe 0–6.
type Stage int

const (
	StageHardware   Stage = 0
	StageInstall    Stage = 1
	StageEnroll     Stage = 2 // optional
	StageUnderstand Stage = 3
	StageExercises  Stage = 4 // nicht überspringbar
	StageLimits     Stage = 5
	StageFinish     Stage = 6
)

// StageNames für Anzeige „Stufe X von 6“.
var StageNames = map[Stage]string{
	StageHardware:   "Hardware- und Rechte-Check",
	StageInstall:    "Installation und Modellwahl",
	StageEnroll:     "Stimm-Enrollment (optional)",
	StageUnderstand: "Bedienung verstehen",
	StageExercises:  "Geführte Übungen",
	StageLimits:     "Grenzen und Memory",
	StageFinish:     "Abschluss und Wiederaufnahme",
}

// Status einer Stufe.
type Status string

const (
	Open    Status = "offen"
	Passed  Status = "bestanden"
	Skipped Status = "uebersprungen"
)

// State ist der persistierte Onboarding-Stand.
type State struct {
	Stages          map[Stage]Status `json:"stages"`
	Sessions        int              `json:"sessions"` // abgeschlossene Sitzungen
	Enrolled        bool             `json:"enrolled"` // Sprecherfilter aktiv
	LastOfferAt     time.Time        `json:"last_offer_at,omitempty"`
	OfferDeclines   int              `json:"offer_declines"`
	ScopeChosen     string           `json:"scope_chosen,omitempty"` // privat/arbeit
	ExercisesPassed map[int]bool     `json:"exercises_passed,omitempty"`
	UpdatedAt       time.Time        `json:"updated_at"`
}

// NewState: alles offen.
func NewState() *State {
	s := &State{Stages: map[Stage]Status{}, ExercisesPassed: map[int]bool{}}
	for st := StageHardware; st <= StageFinish; st++ {
		s.Stages[st] = Open
	}
	return s
}

// Complete markiert eine Stufe bestanden. evidence ist der
// System-Check-Nachweis (z. B. „doctor: Mikro ok, UIA ok“);
// ohne Nachweis kein Bestehen.
func (s *State) Complete(stage Stage, evidence string, now time.Time) error {
	if evidence == "" {
		return fmt.Errorf("onboarding: Stufe %d ohne Prüf-Nachweis nicht bestanden", stage)
	}
	if stage == StageExercises && !s.AllExercisesPassed() {
		return fmt.Errorf("onboarding: Übungen 1–11 müssen alle bestanden sein")
	}
	s.Stages[stage] = Passed
	if stage == StageEnroll {
		s.Enrolled = true
	}
	s.UpdatedAt = now
	return nil
}

// Skip überspringt eine Stufe. Stufe 4 geht nicht; Stufe 2 geht
// immer (Enrollment optional). Andere Stufen bleiben als
// übersprungen geführt und werden wieder angeboten.
func (s *State) Skip(stage Stage, now time.Time) error {
	if stage == StageExercises {
		return fmt.Errorf("onboarding: Stufe 4 (Übungen) ist nicht überspringbar — Stopp-Nachweis nötig")
	}
	s.Stages[stage] = Skipped
	s.UpdatedAt = now
	return nil
}

// NextOpen ist die erste offene Stufe (Wiederaufnahme).
func (s *State) NextOpen() (Stage, bool) {
	for st := StageHardware; st <= StageFinish; st++ {
		if s.Stages[st] == Open {
			return st, true
		}
	}
	return 0, false
}

// Progress liefert „Stufe X von 6“ plus Zähler.
func (s *State) Progress() (passed, skipped, open int) {
	for _, st := range s.Stages {
		switch st {
		case Passed:
			passed++
		case Skipped:
			skipped++
		default:
			open++
		}
	}
	return
}

// Finished: alle Stufen bestanden oder bewusst übersprungen,
// Stufe 4 bestanden, Scope gewählt. Fehlendes Enrollment
// blockiert nicht.
func (s *State) Finished() bool {
	if s.Stages[StageExercises] != Passed {
		return false
	}
	if s.ScopeChosen == "" {
		return false
	}
	_, hasOpen := s.NextOpen()
	return !hasOpen
}

// PassExercise vermerkt eine bestandene Übung 1–11.
func (s *State) PassExercise(n int) {
	if s.ExercisesPassed == nil {
		s.ExercisesPassed = map[int]bool{}
	}
	if n >= 1 && n <= 11 {
		s.ExercisesPassed[n] = true
	}
}

// AllExercisesPassed: Übungen 1–11 alle bestanden.
func (s *State) AllExercisesPassed() bool {
	for n := 1; n <= 11; n++ {
		if !s.ExercisesPassed[n] {
			return false
		}
	}
	return true
}

// ShouldOfferEnrollment entscheidet das wiederholte Enrollment-
// Angebot: nicht bei jedem Start, erst nach einigen Sitzungen,
// mit wachsendem Abstand nach Ablehnung, nie während Pause/
// Meeting/laufender Aufgabe, nie wenn schon enrolled.
func ShouldOfferEnrollment(s *State, now time.Time, busy bool) bool {
	if s.Enrolled || busy {
		return false
	}
	if s.Sessions < 3 {
		return false // erst nach den ersten Sitzungen
	}
	if s.LastOfferAt.IsZero() {
		return true
	}
	// Cooldown wächst mit jeder Ablehnung: 3, 7, 14, 30 Tage.
	cooldowns := []time.Duration{3, 7, 14, 30}
	idx := s.OfferDeclines - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cooldowns) {
		idx = len(cooldowns) - 1
	}
	return now.Sub(s.LastOfferAt) >= cooldowns[idx]*24*time.Hour
}

// RecordOffer vermerkt Angebot und ggf. Ablehnung.
func (s *State) RecordOffer(now time.Time, declined bool) {
	s.LastOfferAt = now
	if declined {
		s.OfferDeclines++
	}
}

// Store persistiert den Stand atomar (0600) neben der Config.
type Store struct {
	path  string
	State *State
}

// LoadStore liest den Stand; fehlende Datei = frischer Stand.
// Korrupte Datei = Fehler statt stillem Zurücksetzen.
func LoadStore(path string) (*Store, error) {
	st := &Store{path: path, State: NewState()}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, st.State); err != nil {
		return nil, fmt.Errorf("onboarding: %s nicht lesbar: %w", path, err)
	}
	if st.State.Stages == nil {
		st.State.Stages = NewState().Stages
	}
	return st, nil
}

// Save schreibt atomar.
func (st *Store) Save() error {
	if st.path == "" {
		return fmt.Errorf("onboarding: kein Pfad gesetzt")
	}
	data, err := json.MarshalIndent(st.State, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(st.path), ".onboarding-*.tmp")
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
	return os.Rename(tmpName, st.path)
}
