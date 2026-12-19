// Package filefind sucht Dateien für Sprachaufträge (Testkatalog
// A-06, N-04): Treffer nach Name und Datum, bei mehreren Treffern
// Rückfrage statt Raten. Reine Logik über eine Dateiliste; das
// Durchsuchen der Platte macht der Aufrufer.
package filefind

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// File ist ein Dateikandidat.
type File struct {
	Path    string
	Name    string
	ModTime time.Time
}

// Result: Open != nil heißt eindeutig öffnen. Sonst Ask mit
// Kandidaten (neueste zuerst).
type Result struct {
	Open       *File
	Ask        string
	Candidates []File
}

func fold(s string) string {
	r := strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss")
	return strings.ToLower(r.Replace(s))
}

// DayWindow liefert [von, bis) für „heute“/„gestern“ relativ zu now.
func DayWindow(day string, now time.Time) (from, to time.Time, ok bool) {
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	switch fold(strings.TrimSpace(day)) {
	case "heute":
		return today, today.AddDate(0, 0, 1), true
	case "gestern":
		return today.AddDate(0, 0, -1), today, true
	case "":
		return time.Time{}, time.Time{}, false
	}
	return time.Time{}, time.Time{}, false
}

// Find sucht namePart im Dateinamen (gefaltet), optional nur im
// Tagesfenster. Genau ein Treffer: öffnen. Mehrere: Rückfrage
// mit Liste. Keiner: ehrlich melden, nichts Ähnliches öffnen.
func Find(files []File, namePart, day string, now time.Time) Result {
	q := fold(strings.TrimSpace(namePart))
	from, to, hasDay := DayWindow(day, now)
	var hits []File
	for _, f := range files {
		if q != "" && !strings.Contains(fold(f.Name), q) {
			continue
		}
		if hasDay && (f.ModTime.Before(from) || !f.ModTime.Before(to)) {
			continue
		}
		hits = append(hits, f)
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].ModTime.After(hits[j].ModTime) })
	switch {
	case len(hits) == 1:
		return Result{Open: &hits[0], Candidates: hits}
	case len(hits) > 1:
		var parts []string
		for i, h := range hits {
			if i >= 5 {
				parts = append(parts, fmt.Sprintf("… und %d weitere", len(hits)-5))
				break
			}
			parts = append(parts, fmt.Sprintf("%d: %s (%s)", i+1, h.Name,
				h.ModTime.Format("02.01. 15:04")))
		}
		return Result{Ask: "Mehrere Dateien passen. Welche meinst du? " +
			strings.Join(parts, " oder ") + "?", Candidates: hits}
	default:
		return Result{Ask: fmt.Sprintf("Keine Datei mit %q gefunden.", namePart)}
	}
}
