package clipshot

// K-09/K-10: Screenshot-Bereich und -Monitor als Plan. Ohne
// präzise Bereichssteuerung lieber Vollbild als falscher
// Ausschnitt; Monitorzählung aus Klaus' Sitzsicht.

import "strings"

// Region ist ein Bildschirmbereich in virtuellen Koordinaten.
type Region struct {
	Left, Top, Width, Height int
}

// MonitorRect ist ein Monitor für die Sitzsicht-Zählung.
type MonitorRect struct {
	Name string
	Region
}

// ShotPlan: Full=true heißt Vollbild-Fallback mit ehrlicher
// Begründung statt geratenem Ausschnitt.
type ShotPlan struct {
	Region Region
	Full   bool
	Note   string
	Target string
}

// PlanRegion löst grobe Ortsangaben („unten rechts“) auf ein
// Viertel des Fensters auf. Unklare Angabe = Vollbild + Notiz.
func PlanRegion(window Region, spoken string) ShotPlan {
	s := strings.ToLower(spoken)
	hw, hh := window.Width/2, window.Height/2
	switch {
	case strings.Contains(s, "unten rechts"):
		return ShotPlan{Region: Region{window.Left + hw, window.Top + hh, hw, hh}, Target: spoken}
	case strings.Contains(s, "unten links"):
		return ShotPlan{Region: Region{window.Left, window.Top + hh, hw, hh}, Target: spoken}
	case strings.Contains(s, "oben rechts"):
		return ShotPlan{Region: Region{window.Left + hw, window.Top, hw, hh}, Target: spoken}
	case strings.Contains(s, "oben links"):
		return ShotPlan{Region: Region{window.Left, window.Top, hw, hh}, Target: spoken}
	default:
		return ShotPlan{Region: window, Full: true, Target: spoken,
			Note: "Bereich nicht eindeutig — ich nehme das ganze Fenster statt eines falschen Ausschnitts."}
	}
}

// PlanMonitorShot wählt den Monitor aus Sitzsicht (links/Mitte/
// rechts, nach Left sortiert). Unbekannt = Rückfrage-Notiz, kein
// Screenshot vom falschen Bildschirm.
func PlanMonitorShot(monitors []MonitorRect, spoken string) ShotPlan {
	if len(monitors) == 0 {
		return ShotPlan{Full: true, Note: "Keine Monitore bekannt."}
	}
	sorted := append([]MonitorRect(nil), monitors...)
	for i := 1; i < len(sorted); i++ {
		for j := i; j > 0 && sorted[j].Left < sorted[j-1].Left; j-- {
			sorted[j], sorted[j-1] = sorted[j-1], sorted[j]
		}
	}
	s := strings.ToLower(spoken)
	var m MonitorRect
	switch {
	case strings.Contains(s, "links"), strings.Contains(s, "linken"):
		m = sorted[0]
	case strings.Contains(s, "rechts"), strings.Contains(s, "rechten"):
		m = sorted[len(sorted)-1]
	case strings.Contains(s, "mitte"), strings.Contains(s, "mittler"):
		m = sorted[len(sorted)/2]
	default:
		return ShotPlan{Full: true, Note: "Welcher Bildschirm — links, Mitte oder rechts?"}
	}
	return ShotPlan{Region: m.Region, Target: m.Name}
}
