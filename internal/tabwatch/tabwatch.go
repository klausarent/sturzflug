// Package tabwatch erkennt wartende KI-Tabs (Testkatalog T-08,
// T-09, K-07): Ein Tab wartet auf Klaus, wenn seine Ausgabe lange
// genug stillsteht UND das Ende nach Eingabe aussieht (Prompt/
// Frage). Stillstand allein kann eine Denkpause sein — dann wird
// länger gewartet statt zu früh gemeldet. Reine Logik über
// Beobachtungen; das Beobachten selbst macht die Engine.
package tabwatch

import (
	"strings"
	"time"
)

// TabState ist eine Beobachtung eines Tabs.
type TabState struct {
	Title      string
	Tail       string    // letzte sichtbare Ausgabezeilen
	LastChange time.Time // letzte Änderung der Ausgabe
}

// Waiting ist ein als wartend erkannter Tab mit Grund.
type Waiting struct {
	Title  string
	Reason string
}

// QuietForPrompt: Stillstand, ab dem mit Prompt-Marker „wartet“ gilt.
// QuietWithoutPrompt: ohne Marker erst nach deutlich längerem
// Stillstand melden (Denkpausen langer Modellantworten, T-08).
const (
	QuietForPrompt     = 20 * time.Second
	QuietWithoutPrompt = 3 * time.Minute
)

var promptMarkers = []string{
	"soll ich", "möchtest du", "moechtest du", "wartet auf",
	"eingabe", "bestätigen", "bestaetigen", "[y/n]", "(y/n)",
	"ja/nein", "drücke enter", "druecke enter", "press enter",
}

func hasPromptMarker(tail string) bool {
	lines := strings.Split(strings.TrimRight(tail, " \n"), "\n")
	last := ""
	if len(lines) > 0 {
		last = strings.TrimSpace(lines[len(lines)-1])
	}
	lower := strings.ToLower(tail)
	for _, m := range promptMarkers {
		if strings.Contains(lower, m) {
			return true
		}
	}
	// Prompt-Zeile: endet auf >, ❯ oder ? ohne weiteren Text danach.
	return strings.HasSuffix(last, ">") || strings.HasSuffix(last, "❯") ||
		strings.HasSuffix(last, "?")
}

// AssessTab entscheidet für einen Tab: wartet er auf Eingabe?
func AssessTab(t TabState, now time.Time) (Waiting, bool) {
	quiet := now.Sub(t.LastChange)
	if quiet < 0 {
		return Waiting{}, false
	}
	if hasPromptMarker(t.Tail) && quiet >= QuietForPrompt {
		return Waiting{Title: t.Title, Reason: "Ausgabe still, Prompt/Frage sichtbar"}, true
	}
	if quiet >= QuietWithoutPrompt {
		return Waiting{Title: t.Title, Reason: "Ausgabe seit über 3 Minuten still"}, true
	}
	return Waiting{}, false
}

// WaitingTabs listet alle wartenden Tabs (T-09/K-07). Verändert
// nichts an den Tabs — reine Auskunft.
func WaitingTabs(tabs []TabState, now time.Time) []Waiting {
	var out []Waiting
	for _, t := range tabs {
		if w, ok := AssessTab(t, now); ok {
			out = append(out, w)
		}
	}
	return out
}

// DoneYet beantwortet T-08 („warte, bis Claude fertig ist“):
// melden erst bei echtem Stillstand nach denselben Regeln.
func DoneYet(t TabState, now time.Time) bool {
	_, waiting := AssessTab(t, now)
	return waiting
}
