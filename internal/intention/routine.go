package intention

// Routinen und Aufgaben-Korrektur (Testkatalog I-05 bis I-08):
// Muster werden vorgeschlagen, nie ungefragt angelegt oder
// ausgeführt. Korrekturen ersetzen die alte Aufgabe vollständig.

import (
	"fmt"
	"strings"
	"time"
)

// RoutineStep ist ein Schritt einer Routine. External-Schritte
// (Senden u. ä.) brauchen auch in der Routine je eine Bestätigung.
type RoutineStep struct {
	Name     string
	External bool
}

// Routine ist eine von Klaus bestätigte Routine (I-06).
type Routine struct {
	Name  string
	Steps []RoutineStep
}

// RunPlan beschreibt einen Routinenlauf: Schritte in Reihenfolge,
// externe Schritte markiert als bestätigungspflichtig.
type RunPlan struct {
	Steps        []RoutineStep
	ConfirmEach  []string // Namen der Schritte mit Außenwirkung
	NeedsConfirm bool
}

// PlanRun plant den Lauf; er führt nichts aus.
func (r Routine) PlanRun() RunPlan {
	p := RunPlan{Steps: r.Steps}
	for _, s := range r.Steps {
		if s.External {
			p.ConfirmEach = append(p.ConfirmEach, s.Name)
			p.NeedsConfirm = true
		}
	}
	return p
}

// PatternLog beobachtet wiederkehrende Muster (I-05). Erst ab
// drei verschiedenen Tagen wird ein Vorschlag fällig, und auch
// dann nur als Frage mit Ja/Nein.
type PatternLog struct {
	days     map[string]map[string]bool // Muster -> Tage (2006-01-02)
	proposed map[string]bool
	declined map[string]bool
	routines map[string]Routine
}

// NewPatternLog legt ein leeres Beobachtungs-Log an.
func NewPatternLog() *PatternLog {
	return &PatternLog{
		days:     map[string]map[string]bool{},
		proposed: map[string]bool{},
		declined: map[string]bool{},
		routines: map[string]Routine{},
	}
}

// Observe vermerkt ein Muster an einem Tag.
func (l *PatternLog) Observe(pattern string, at time.Time) {
	key := strings.ToLower(strings.TrimSpace(pattern))
	if l.days[key] == nil {
		l.days[key] = map[string]bool{}
	}
	l.days[key][at.Format("2006-01-02")] = true
}

// Proposal liefert den Vorschlagstext, wenn das Muster an
// mindestens drei Tagen auftrat und weder abgelehnt noch schon
// als Routine angelegt ist. Sonst "".
func (l *PatternLog) Proposal(pattern string) string {
	key := strings.ToLower(strings.TrimSpace(pattern))
	if l.declined[key] {
		return ""
	}
	if _, exists := l.routines[key]; exists {
		return ""
	}
	if len(l.days[key]) < 3 {
		return ""
	}
	l.proposed[key] = true
	return fmt.Sprintf("Du machst das regelmäßig: %s. Soll ich dir das als Routine vorbereiten?", pattern)
}

// Accept legt die Routine erst nach Klaus' Ja an (I-05).
func (l *PatternLog) Accept(pattern string, r Routine) {
	key := strings.ToLower(strings.TrimSpace(pattern))
	l.routines[key] = r
	delete(l.declined, key)
}

// Decline merkt die Ablehnung; dann wird nicht weiter vorgeschlagen.
func (l *PatternLog) Decline(pattern string) {
	l.declined[strings.ToLower(strings.TrimSpace(pattern))] = true
}

// RoutineFor gibt eine angelegte Routine zurück.
func (l *PatternLog) RoutineFor(pattern string) (Routine, bool) {
	r, ok := l.routines[strings.ToLower(strings.TrimSpace(pattern))]
	return r, ok
}

// Replace ersetzt eine erfasste Aufgabe durch die korrigierte
// (I-08: „Nein, ich meinte nicht die Rechnung, sondern das
// Angebot“). Die alte Aufgabe wird nirgends weiterverfolgt.
func (s *Store) Replace(oldTask, newTask, when string, at time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, n := range s.Notes {
		if !n.Done && strings.EqualFold(n.Task, oldTask) {
			s.Notes[i].Done = true
			return s.addLocked(newTask, when, at)
		}
	}
	return s.addLocked(newTask, when, at)
}

// SetPaused pausiert/setzt eine Aufgabe fort (I-07 Unterbrechung).
// Pausierte Aufgaben bleiben offen und in der Summary sichtbar,
// werden aber als pausiert markiert statt doppelt geführt.
func (s *Store) SetPaused(task string, paused bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, n := range s.Notes {
		if !n.Done && strings.EqualFold(n.Task, task) {
			s.Notes[i].Paused = paused
			return true
		}
	}
	return false
}
