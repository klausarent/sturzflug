// Package loopguard hält die Observe-Act-Verify-Schleife ehrlich:
// Ein Modell darf „fertig" nicht allein entscheiden, und dieselbe
// Aktion auf demselben Bildschirm darf sich nicht endlos wiederholen.
//
// Das Paket ist reine Logik ohne GUI-Abhängigkeit und damit auf jeder
// Plattform testbar. Die Engine füttert es mit Fingerprints des
// Bildschirmzustands (z. B. Hash des UIA-Kontexts) und Signaturen
// der ausgeführten Pläne.
package loopguard

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// Verdict ist die Entscheidung des Guards nach einem Schleifendurchlauf.
type Verdict int

const (
	// Continue: weiter beobachten und planen.
	Continue Verdict = iota
	// Stuck: Bildschirm und Plan wiederholen sich, ohne dass sich etwas ändert.
	Stuck
	// Oscillation: Zustand pendelt A-B-A-B.
	Oscillation
	// BudgetExhausted: Maximale Durchläufe erreicht.
	BudgetExhausted
)

func (v Verdict) String() string {
	switch v {
	case Continue:
		return "continue"
	case Stuck:
		return "stuck_screen"
	case Oscillation:
		return "oscillation"
	case BudgetExhausted:
		return "budget_exhausted"
	default:
		return fmt.Sprintf("verdict(%d)", int(v))
	}
}

// Fingerprint bildet einen stabilen Hash über einen Bildschirmzustand.
// Whitespace wird normalisiert, damit reine Formatierungsunterschiede
// nicht als Zustandsänderung zählen.
func Fingerprint(state string) string {
	norm := strings.Join(strings.Fields(state), " ")
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:8])
}

// Tracker verfolgt Zustände und Pläne über die Durchläufe einer Aufgabe.
type Tracker struct {
	MaxPasses int // <=0 bedeutet DefaultMaxPasses

	passes     int
	states     []string // Fingerprint vor jedem Durchlauf
	planSigs   []string // Signatur des Plans je Durchlauf
	unchanged  int      // aufeinanderfolgende Durchläufe ohne Zustandsänderung trotz Aktion
	emptyPlans int      // leere Pläne nach bereits ausgeführten Aktionen
}

// DefaultMaxPasses begrenzt eine Aufgabe auf eine endliche Zahl von
// Observe-Act-Durchläufen. Sechs reichen für App-Wechsel plus mehrere
// Klick-Ketten, ohne dass ein vergessenes Ziel Tokens frisst.
const DefaultMaxPasses = 6

// MaxUnchanged ist die Zahl aufeinanderfolgender Durchläufe mit identischem
// Bildschirm trotz ausgeführter Aktion, ab der die Schleife als festgefahren gilt.
const MaxUnchanged = 2

func (t *Tracker) maxPasses() int {
	if t.MaxPasses <= 0 {
		return DefaultMaxPasses
	}
	return t.MaxPasses
}

// Passes liefert die Zahl bisheriger Durchläufe.
func (t *Tracker) Passes() int { return t.passes }

// BeginPass registriert den Bildschirmzustand vor einem Durchlauf.
// Rückgabe ist das Budget-Urteil: BudgetExhausted, wenn kein weiterer
// Durchlauf erlaubt ist.
func (t *Tracker) BeginPass(stateFingerprint string) Verdict {
	if t.passes >= t.maxPasses() {
		return BudgetExhausted
	}
	t.passes++
	t.states = append(t.states, stateFingerprint)
	return Continue
}

// RecordPlan registriert die Signatur des Plans dieses Durchlaufs und
// prüft auf Wiederholung: Derselbe Plan auf demselben Bildschirm wie im
// vorherigen Durchlauf ist Stuck, ein A-B-A-B-Pendel ist Oscillation.
func (t *Tracker) RecordPlan(planSignature string) Verdict {
	t.planSigs = append(t.planSigs, planSignature)
	n := len(t.planSigs)
	if n >= 2 && planSignature != "" &&
		t.planSigs[n-1] == t.planSigs[n-2] &&
		len(t.states) >= 2 && t.states[len(t.states)-1] == t.states[len(t.states)-2] {
		return Stuck
	}
	if n >= 4 {
		a, b, c, d := t.planSigs[n-4], t.planSigs[n-3], t.planSigs[n-2], t.planSigs[n-1]
		if a == c && b == d && a != b {
			return Oscillation
		}
	}
	return Continue
}

// RecordOutcome meldet, ob sich der Bildschirm nach den Aktionen des
// Durchlaufs verändert hat. Bleibt er trotz Aktion gleich, zählt das
// gegen das Stuck-Budget.
func (t *Tracker) RecordOutcome(stateChanged bool) Verdict {
	if stateChanged {
		t.unchanged = 0
		return Continue
	}
	t.unchanged++
	if t.unchanged >= MaxUnchanged {
		return Stuck
	}
	return Continue
}

// EmptyPlanAfterAction entscheidet, was ein leerer Plan bedeutet, nachdem
// bereits Aktionen ausgeführt wurden: Das Modell darf die Aufgabe nicht
// stillschweigend für erledigt erklären. Der erste leere Plan führt zu
// einer ausdrücklichen Zielprüfung (Continue), erst der zweite wird als
// begründetes Ende akzeptiert (done=true).
func (t *Tracker) EmptyPlanAfterAction() (retry bool) {
	t.emptyPlans++
	return t.emptyPlans < 2
}
