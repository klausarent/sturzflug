package dictation

// Erweiterungen aus dem Testkatalog: D-07 (Zahlen), D-09 (Ersetzen
// am Anfang), D-10 (Unterbrechung), K-12 (Zielwechsel mitten im
// Diktat). Alle bleiben reine Logik; Sync meldet der Engine, was
// im Feld zu ändern ist.

import (
	"regexp"
	"strconv"
	"strings"
)

// Retarget leitet ein laufendes Diktat auf ein anderes Ziel um
// (K-12: „das Diktat geht an Codex, nicht an Claude“). Der Text
// geht nicht verloren: Sync liefert danach den vollen Text für
// das neue Feld. ok=false, wenn kein Diktat läuft.
func (s *Session) Retarget(newTarget string) bool {
	if !s.active || strings.TrimSpace(newTarget) == "" {
		return false
	}
	s.target = newTarget
	s.emitted = 0
	s.resync = false
	return true
}

// Suspend pausiert das Diktat für eine echte Rückfrage (D-10:
// „Luno, wie spät ist es? … weiter im Text“). Während der Pause
// verbraucht die Sitzung keine Segmente; Resume setzt nahtlos fort.
func (s *Session) Suspend() { s.suspended = true }

// Resume beendet die Unterbrechung.
func (s *Session) Resume() { s.suspended = false }

// Suspended meldet die Unterbrechung.
func (s *Session) Suspended() bool { return s.suspended }

// ReplaceResult ist das Ergebnis einer Ersetzung (D-09).
type ReplaceResult struct {
	Done  bool
	Ask   string // bei Mehrdeutigkeit/Nichtgefunden
	Found int
}

// ReplaceOnce ersetzt genau ein Vorkommen von old durch new.
// Mehrere Fundstellen = Rückfrage statt mehrfach ersetzen,
// keine Fundstelle = ehrlich melden. Der Sync danach ersetzt
// den Feldinhalt vollständig (Änderung ist nicht am Ende).
func (s *Session) ReplaceOnce(old, newText string) ReplaceResult {
	if old == "" {
		return ReplaceResult{Ask: "Was genau soll ersetzt werden?"}
	}
	found := strings.Count(s.text, old)
	switch {
	case found == 0:
		return ReplaceResult{Found: 0, Ask: "„" + old + "“ steht nicht im Entwurf."}
	case found > 1:
		return ReplaceResult{Found: found,
			Ask: "„" + old + "“ kommt mehrfach vor — welche Stelle meinst du?"}
	}
	s.text = strings.Replace(s.text, old, newText, 1)
	s.resync = true
	return ReplaceResult{Done: true, Found: 1}
}

var numberWords = map[string]int{
	"null": 0, "eins": 1, "zwei": 2, "drei": 3, "vier": 4, "fünf": 5,
	"sechs": 6, "sieben": 7, "acht": 8, "neun": 9, "zehn": 10,
	"elf": 11, "zwölf": 12, "dreizehn": 13, "vierzehn": 14,
	"fünfzehn": 15, "sechzehn": 16, "siebzehn": 17, "achtzehn": 18,
	"neunzehn": 19, "zwanzig": 20, "dreißig": 30, "vierzig": 40,
	"fünfzig": 50, "sechzig": 60, "siebzig": 70, "achtzig": 80,
	"neunzig": 90, "hundert": 100, "tausend": 1000,
}

// numberUnits: nur vor diesen Einheiten wird ein Zahlwort zur
// Ziffer (D-07) — „zwei Tage“ ja, „zwei Herzen“ bleibt Text.
var numberUnits = map[string]bool{
	"euro": true, "cent": true, "tage": true, "tagen": true,
	"prozent": true, "uhr": true, "minuten": true, "stunden": true,
	"kilometer": true, "meter": true,
}

// FormatNumbersDE bringt Zahlen in deutsche Schreibweise (D-07):
// Zahlwörter vor Einheiten werden Ziffern, bereits deutsche
// Formate („2.500“, „2,5“) bleiben exakt stehen. Englische
// Dezimalpunkte („2.5 Euro“) werden zum Komma, wenn danach eine
// Einheit folgt — sonst ist der Punkt Satzzeichen und bleibt.
func FormatNumbersDE(text string) string {
	// Tokenweise mit Erhalt aller Leerzeichen/Zeilenumbrüche.
	reTok := regexp.MustCompile(`\S+`)
	locs := reTok.FindAllStringIndex(text, -1)
	if len(locs) < 2 {
		return text
	}
	var b strings.Builder
	last := 0
	for i, loc := range locs {
		tok := text[loc[0]:loc[1]]
		if i+1 < len(locs) {
			next := text[locs[i+1][0]:locs[i+1][1]]
			unit := strings.ToLower(strings.Trim(next, ",."))
			if numberUnits[unit] {
				word := strings.ToLower(strings.Trim(tok, ","))
				if v, ok := numberWords[word]; ok {
					tok = strconv.Itoa(v)
				} else if m := regexp.MustCompile(`^(\d+)\.(\d{1,2})$`).FindStringSubmatch(tok); m != nil {
					tok = m[1] + "," + m[2]
				}
			}
		}
		b.WriteString(text[last:loc[0]])
		b.WriteString(tok)
		last = loc[1]
	}
	b.WriteString(text[last:])
	return b.String()
}
