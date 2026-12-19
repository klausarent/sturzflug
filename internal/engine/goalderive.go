package engine

// Deterministische Zielprüfung für den Planer-Loop (Produktplan M2).
//
// Bisher entschied allein das Modell per Prompt-Hinweis, ob eine
// Aufgabe fertig ist („Ist das Ziel wirklich erreicht, antworte []“).
// Für Schritte, deren Endzustand maschinell prüfbar ist, leitet diese
// Datei aus den ausgeführten Schritten ein goalcheck-Ziel ab:
//   - open_app auf eine bekannte App → der Vordergrund-Prozess muss
//     zur App gehören (hart: ein nachweislich falscher Vordergrund
//     darf nie als „fertig“ durchgehen — der Denebola-Befund, bei dem
//     Erfolg behauptet wurde, bevor Notepad vorne war).
//   - type mit Text → der Text sollte exakt sichtbar sein (weich:
//     UIA liefert Feldwerte nicht zuverlässig als Elementnamen, ein
//     Nicht-Treffer blockiert deshalb nicht, er wird nur vermerkt).
//
// Alles andere bleibt wie bisher der Modell-Zielprüfung überlassen.

import (
	"strings"

	"github.com/klausarent/sturzflug/internal/goalcheck"
	"github.com/klausarent/sturzflug/internal/planner"
	"github.com/klausarent/sturzflug/internal/win32"
)

// derivedGoal ist ein aus den Schritten abgeleitetes Prüfziel.
// Hard=true: NotReached blockiert die Fertig-Akzeptanz.
type derivedGoal struct {
	goal goalcheck.Goal
	hard bool
}

// deriveGoal sucht rückwärts den letzten prüfbaren Schritt.
func deriveGoal(steps []planner.Step) (derivedGoal, bool) {
	for i := len(steps) - 1; i >= 0; i-- {
		st := steps[i]
		switch st.Op {
		case "open_app":
			procs := win32.AppProcesses(st.App)
			if len(procs) == 0 {
				continue // unbekannte App: nicht prüfbar
			}
			g := goalcheck.Goal{Desc: st.App + " geöffnet und im Vordergrund"}
			for _, p := range procs {
				g.Any = append(g.Any, goalcheck.Expect{Kind: goalcheck.AppForeground, Value: p})
			}
			return derivedGoal{goal: g, hard: true}, true
		case "type":
			text := strings.TrimSpace(st.Text)
			if text == "" {
				continue
			}
			return derivedGoal{goal: goalcheck.TypedText(text), hard: false}, true
		}
	}
	return derivedGoal{}, false
}

// goalView baut die goalcheck-Sicht aus dem Planer-Snapshot des
// aktuellen Durchlaufs (frisch nach der letzten Aktion aufgenommen).
func goalView(screen plannerScreenState) goalcheck.View {
	v := goalcheck.View{
		Process:     screen.procName,
		WindowTitle: screen.title,
		FocusedName: screen.focused,
		Truncated:   screen.truncated,
	}
	for _, el := range screen.idMap {
		v.Elements = append(v.Elements, goalcheck.Elem{
			Name:         el.Name,
			Role:         uiaTypeLabel(el.ControlType),
			AutomationID: el.AutomationID,
		})
	}
	return v
}
