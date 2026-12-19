// Package windowplan plant Fenster-Anordnungen (Testkatalog A-01,
// A-02) als reine Geometrie: Monitornamen aus Klaus' Sitzsicht
// (links/Mitte/rechts), Nebeneinander-Anordnung, Rest minimieren —
// nie schließen. Das Ausführen macht win32.
package windowplan

import (
	"sort"
	"strings"
)

// Monitor ist ein Bildschirm in virtuellen Desktop-Koordinaten
// (links kann negativ sein, siehe strategiert-1-Layout).
type Monitor struct {
	Name   string
	Left   int
	Top    int
	Width  int
	Height int
}

// Rect ist ein Zielrechteck.
type Rect struct {
	Left, Top, Width, Height int
}

// NamedMonitor löst „links“, „Mitte/mittleren“, „rechts“ auf die
// nach Left sortierte Monitorliste auf. Bei 2 Monitoren ist
// „Mitte“ der linke (Hauptmonitor-Konvention: primär steht links
// von rechts); bei 1 Monitor immer dieser.
func NamedMonitor(monitors []Monitor, name string) (Monitor, bool) {
	if len(monitors) == 0 {
		return Monitor{}, false
	}
	sorted := append([]Monitor(nil), monitors...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Left < sorted[j].Left })
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "links", "linken", "linker", "left":
		return sorted[0], true
	case "rechts", "rechten", "rechter", "right":
		return sorted[len(sorted)-1], true
	case "mitte", "mittleren", "mittlerer", "middle", "center":
		return sorted[len(sorted)/2], true
	}
	// Exakter Gerätename geht auch.
	for _, m := range sorted {
		if strings.EqualFold(m.Name, name) {
			return m, true
		}
	}
	return Monitor{}, false
}

// MoveTo plant ein Fenster auf einem Monitor: Arbeitsfläche mit
// kleinem Rand, Inhalt bleibt unverändert (nur Position/Größe).
func MoveTo(m Monitor) Rect {
	const margin = 8
	return Rect{Left: m.Left + margin, Top: m.Top + margin,
		Width: m.Width - 2*margin, Height: m.Height - 2*margin}
}

// SideBySide plant zwei Fenster nebeneinander auf einem Monitor
// (links/rechts je Hälfte). Alle anderen Fenster werden
// minimiert, keines geschlossen (A-02).
type SideBySidePlan struct {
	Left, Right Rect
	Minimize    []string
	Close       []string // immer leer, als explizite Garantie
}

func SideBySide(m Monitor, leftWindow, rightWindow string, allWindows []string) SideBySidePlan {
	half := m.Width / 2
	plan := SideBySidePlan{
		Left:  Rect{Left: m.Left, Top: m.Top, Width: half, Height: m.Height},
		Right: Rect{Left: m.Left + half, Top: m.Top, Width: m.Width - half, Height: m.Height},
	}
	for _, w := range allWindows {
		if w != leftWindow && w != rightWindow {
			plan.Minimize = append(plan.Minimize, w)
		}
	}
	return plan
}
