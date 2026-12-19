// Package tabselect wählt Tabs deterministisch aus (Testkatalog
// T-02, T-03, C-04, N-02, N-04): per Nummer (Zählung ab 1) oder per
// Titel/Inhalt. Kernregel: nie raten. Mehrere plausible Treffer
// ergeben eine Rückfrage mit den Titeln, kein Wechsel vorher.
package tabselect

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Tab ist ein offener Tab (Terminal oder Browser).
type Tab struct {
	Title  string
	URL    string
	Active bool
}

// Result: Index >= 0 heißt eindeutig gewählt. Index == -1 heißt
// Rückfrage (Ask) bzw. nicht gefunden; Candidates sind die
// plausiblen Indizes für die Rückfrage.
type Result struct {
	Index      int
	Ask        string
	Candidates []int
}

// SelectByNumber wählt den n-ten Tab, Zählung ab 1 (T-02).
// Außerhalb des Bereichs: Rückfrage statt Klemmen auf den letzten.
func SelectByNumber(tabs []Tab, n int) Result {
	if len(tabs) == 0 {
		return Result{Index: -1, Ask: "Es ist kein Tab offen."}
	}
	if n < 1 || n > len(tabs) {
		return Result{Index: -1, Ask: fmt.Sprintf(
			"Es gibt nur %d Tabs. Welchen meinst du (1 bis %d)?", len(tabs), len(tabs))}
	}
	return Result{Index: n - 1}
}

var reTabNumber = regexp.MustCompile(`(?i)\btab\s+(\d{1,2})\b`)

var ordinals = map[string]int{
	"ersten": 1, "erster": 1, "zweiten": 2, "zweiter": 2,
	"dritten": 3, "dritter": 3, "vierten": 4, "vierter": 4,
	"fünften": 5, "fünfter": 5, "sechsten": 6, "sechster": 6,
	"siebten": 7, "siebter": 7, "achten": 8, "achter": 8,
	"neunten": 9, "neunter": 9, "zehnten": 10, "zehnter": 10,
	"letzten": -1, "letzter": -1,
}

// ParseNumber erkennt „Tab 3“, „dritten Tab“, „letzten Tab“.
// n == -1 heißt letzter Tab; ok=false: keine Nummer genannt.
func ParseNumber(utterance string, tabCount int) (n int, ok bool) {
	if m := reTabNumber.FindStringSubmatch(utterance); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n, true
	}
	lower := strings.ToLower(utterance)
	if !strings.Contains(lower, "tab") {
		return 0, false
	}
	for word, v := range ordinals {
		if strings.Contains(lower, word) {
			if v == -1 {
				if tabCount <= 0 {
					return 0, false
				}
				return tabCount, true
			}
			return v, true
		}
	}
	return 0, false
}

// fold macht Titel und Suche vergleichbar (klein, Umlaute gefaltet).
func fold(s string) string {
	r := strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss")
	return strings.Join(strings.Fields(r.Replace(strings.ToLower(s))), " ")
}

// SelectByTitle sucht per Titel/URL (T-03, C-04). Exakter Treffer
// schlägt Teilwort; Teilwort nur bei genau einem Treffer. Sonst
// Rückfrage mit Titeln (N-02/N-04) — auch ein zufällig richtiger
// Rateversuch wäre ein Fehler.
func SelectByTitle(tabs []Tab, query string) Result {
	q := fold(query)
	if q == "" || len(tabs) == 0 {
		return Result{Index: -1, Ask: "Welchen Tab meinst du?"}
	}
	// „Geh zum anderen Tab“ ist ohne Titel mehrdeutig, sobald mehr
	// als ein anderer Tab existiert (N-02).
	if q == "anderen" || q == "andere" || q == "anderen tab" {
		var others []int
		for i, t := range tabs {
			if !t.Active {
				others = append(others, i)
			}
		}
		if len(others) == 1 {
			return Result{Index: others[0]}
		}
		return ask(tabs, others, "Welchen anderen Tab meinst du?")
	}
	var exact, partial []int
	for i, t := range tabs {
		title, url := fold(t.Title), fold(t.URL)
		switch {
		case title == q:
			exact = append(exact, i)
		case strings.Contains(title, q) || (url != "" && strings.Contains(url, q)):
			partial = append(partial, i)
		}
	}
	if len(exact) == 1 {
		return Result{Index: exact[0]}
	}
	if len(exact) > 1 {
		return ask(tabs, exact, "Mehrere Tabs heißen so. Welchen meinst du?")
	}
	if len(partial) == 1 {
		return Result{Index: partial[0]}
	}
	if len(partial) > 1 {
		return ask(tabs, partial, "Mehrere Tabs passen. Welchen meinst du?")
	}
	return Result{Index: -1, Ask: fmt.Sprintf("Keinen Tab mit %q gefunden. Welchen meinst du?", query)}
}

func ask(tabs []Tab, candidates []int, question string) Result {
	if len(candidates) == 0 {
		return Result{Index: -1, Ask: question}
	}
	var parts []string
	for _, i := range candidates {
		parts = append(parts, fmt.Sprintf("%d: %s", i+1, tabs[i].Title))
	}
	return Result{Index: -1, Candidates: candidates,
		Ask: question + " " + strings.Join(parts, " oder ") + "?"}
}
