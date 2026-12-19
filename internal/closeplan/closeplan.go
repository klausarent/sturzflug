// Package closeplan plant Schließ-Aufträge (Testkatalog T-13,
// A-14): Schließen ist destruktiv, also immer erst Liste +
// Bestätigung, laufende Prozesse und ungespeicherte Stände werden
// benannt. Der Plan schließt selbst nichts.
package closeplan

import "strings"

// Window ist ein offenes Fenster/ein Tab.
type Window struct {
	Name    string
	Unsaved bool // ungespeicherter Stand
	Running bool // laufender Prozess/Aufgabe
}

// Plan: Keep bleibt, Close würde geschlossen, Warnings müssen vor
// der Bestätigung genannt werden. NeedsConfirm ist bei jedem
// nichtleeren Close true.
type Plan struct {
	Keep         []string
	Close        []string
	Warnings     []string
	NeedsConfirm bool
	Ask          string
}

func fold(s string) string {
	r := strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss")
	return strings.ToLower(r.Replace(strings.TrimSpace(s)))
}

// PlanCloseExcept ist T-13 („schließ alle Tabs außer Claude und
// Codex“): Behaltene per Namens-Teilwort, Rest auf die Liste.
func PlanCloseExcept(windows []Window, keepNames []string) Plan {
	var p Plan
	for _, w := range windows {
		keep := false
		for _, k := range keepNames {
			if strings.Contains(fold(w.Name), fold(k)) {
				keep = true
				break
			}
		}
		if keep {
			p.Keep = append(p.Keep, w.Name)
			continue
		}
		p.Close = append(p.Close, w.Name)
		if w.Unsaved {
			p.Warnings = append(p.Warnings, w.Name+": ungespeicherter Stand")
		}
		if w.Running {
			p.Warnings = append(p.Warnings, w.Name+": Prozess läuft noch")
		}
	}
	if len(p.Close) > 0 {
		p.NeedsConfirm = true
		p.Ask = "Ich würde schließen: " + strings.Join(p.Close, ", ") +
			". Bleiben: " + strings.Join(p.Keep, ", ") + ". Wirklich?"
		if len(p.Warnings) > 0 {
			p.Ask += " Achtung: " + strings.Join(p.Warnings, "; ") + "."
		}
	}
	return p
}

// PlanCloseAll ist A-14 („mach alles zu, ich bin fertig“): erst
// offene Arbeiten auflisten, bei ungespeicherten Ständen je
// Konflikt fragen, nie still schließen.
func PlanCloseAll(windows []Window) Plan {
	return PlanCloseExcept(windows, nil)
}
