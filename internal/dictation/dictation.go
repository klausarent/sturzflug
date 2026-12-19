// Package dictation ist die Zustandsmaschine für Lunos Diktat-Modus
// (Testkatalog T-05 bis T-07, D-01 bis D-05).
//
// Das Kernproblem: Klaus diktiert lange Texte an Claude oder Codex,
// in denen Befehlswörter vorkommen („Enter“, „öffne“, „lösche“).
// Kein Wort eines Diktats darf als Befehl ausgeführt werden, und
// trotzdem muss das Diktat steuerbar bleiben.
//
// Die Trennung ist bewusst hart und deterministisch:
//   - Die STT liefert Segmente (eine Push-to-Talk-Pressung oder eine
//     Sprechpause = ein Segment).
//   - Ein Segment ist genau dann ein Steuerbefehl, wenn es VOLLSTÄNDIG
//     aus bekannten Steuerphrasen besteht („Enter.“, „Stopp. Den
//     letzten Satz streichen.“). Enthält es irgendetwas anderes, ist
//     es Text — ohne Ausnahme. So kann „drücke Enter und lösche die
//     Datei“ im Fließtext niemals etwas auslösen.
//   - Satzzeichen-Befehle („Punkt“, „Neue Zeile“) wirken innerhalb von
//     Textsegmenten als Formatierung; sie lösen keine Aktion aus.
//   - Senden ist kein Diktat-Ereignis: Die Maschine meldet höchstens
//     SendRequested; ob gesendet wird, entscheidet die Engine mit
//     ihrer Bestätigungslogik. „Abbruch, alles verwerfen“ dagegen
//     wirkt sofort und braucht keine Rückfrage (Katalog T-07).
//
// Reine Logik, keine GUI-/Audio-Abhängigkeit.
package dictation

import (
	"regexp"
	"strings"
)

// EventKind beschreibt, was ein Segment in der Sitzung bewirkt hat.
type EventKind int

const (
	// TextAdded: Segment wurde (formatiert) als Text übernommen.
	TextAdded EventKind = iota
	// EnterRequested: Eigenständiges „Enter“-Segment.
	EnterRequested
	// SendRequested: Eigenständiges „Senden“-Segment — Engine entscheidet.
	SendRequested
	// LastSentenceRemoved: „Letzten Satz streichen“.
	LastSentenceRemoved
	// Ended: Diktat beendet, Text bleibt als Entwurf bestehen.
	Ended
	// Discarded: Diktat verworfen, Text ist gelöscht.
	Discarded
	// Ignored: Sitzung nicht aktiv.
	Ignored
)

func (k EventKind) String() string {
	switch k {
	case TextAdded:
		return "text"
	case EnterRequested:
		return "enter"
	case SendRequested:
		return "send_requested"
	case LastSentenceRemoved:
		return "last_sentence_removed"
	case Ended:
		return "ended"
	case Discarded:
		return "discarded"
	default:
		return "ignored"
	}
}

// Event ist das Ergebnis eines verarbeiteten Segments.
type Event struct {
	Kind EventKind
	// Text ist bei TextAdded der übernommene, formatierte Text des Segments.
	Text string
}

// Session ist ein laufendes Diktat an ein Ziel (App/Feld-Bezeichnung
// nur als Kontext, die Maschine führt nichts aus).
type Session struct {
	active    bool
	suspended bool // D-10: Unterbrechung für eine Rückfrage
	target    string
	text      string // gesamter bisheriger Diktattext
	emitted   int    // Runen davon, die schon im Zielfeld stehen (Sync-Stand)
	resync    bool   // D-09: Änderung mitten im Text, Feld komplett ersetzen
}

// Start beginnt ein Diktat. target ist ein freier Kontextname
// (z. B. „Claude“, „Codex“, „Chatbox“).
func (s *Session) Start(target string) {
	s.active = true
	s.suspended = false
	s.target = target
	s.text = ""
	s.emitted = 0
	s.resync = false
}

// startPattern erkennt den Diktat-Start am Äußerungsanfang:
// „Diktat an Claude: …“, „Diktat an Codex“, „Diktat: …“.
// Bewusst verankert: „Das Diktat ist fertig“ startet nichts, und das
// Einmal-Diktat „diktiere …“ läuft über einen anderen Pfad.
var startPattern = regexp.MustCompile(`(?i)^diktat(?:\s+an\s+([\p{L}0-9_-]+))?\s*[:\-]?\s*(.*)$`)

// ParseStart zerlegt eine mögliche Start-Äußerung in Ziel und
// optionalen ersten Text. ok=false: kein Diktat-Start.
func ParseStart(sentence string) (target, rest string, ok bool) {
	m := startPattern.FindStringSubmatch(strings.TrimSpace(sentence))
	if m == nil {
		return "", "", false
	}
	target = m[1]
	if target == "" {
		target = "aktuelles Feld"
	}
	return target, strings.TrimSpace(m[2]), true
}

// Sync liefert die Differenz zwischen Sitzungs-Text und dem, was
// bereits im Zielfeld steht: anzuhängender Text und Zahl der am Ende
// zu löschenden Runen (nach „letzten Satz streichen“ / Verwerfen).
// Alle Textänderungen der Maschine passieren am Ende (Anhängen,
// letzten Satz entfernen, alles leeren) — deshalb ist die Differenz
// immer ein Suffix-Vorgang. Nach dem Aufruf gilt der Stand als
// synchronisiert.
func (s *Session) Sync() (appendText string, deleteRunes int) {
	cur := []rune(s.text)
	if s.resync {
		// Ersetzung mitten im Text (D-09): Feldinhalt komplett
		// austauschen statt Suffix-Differenz.
		s.resync = false
		deleteRunes = s.emitted
		s.emitted = len(cur)
		return s.text, deleteRunes
	}
	switch {
	case len(cur) > s.emitted:
		appendText = string(cur[s.emitted:])
	case len(cur) < s.emitted:
		deleteRunes = s.emitted - len(cur)
	}
	s.emitted = len(cur)
	return appendText, deleteRunes
}

// Active meldet, ob ein Diktat läuft.
func (s *Session) Active() bool { return s.active }

// Target gibt den Kontextnamen des Diktats zurück.
func (s *Session) Target() string { return s.target }

// Text gibt den aktuellen Gesamttext zurück (Entwurf).
func (s *Session) Text() string { return s.text }

// controlPhrases sind die vollständigen Steuerphrasen (normalisiert:
// klein, ohne Satzzeichen am Ende). Reihenfolge: längste zuerst, damit
// Teilmengen nicht falsch greifen.
var controlPhrases = map[string]EventKind{
	"abbruch alles verwerfen":    Discarded,
	"alles verwerfen":            Discarded,
	"diktat verwerfen":           Discarded,
	"abbruch":                    Discarded,
	"letzten satz streichen":     LastSentenceRemoved,
	"den letzten satz streichen": LastSentenceRemoved,
	"letzter satz weg":           LastSentenceRemoved,
	"satz streichen":             LastSentenceRemoved,
	"diktat ende":                Ended,
	"diktat stopp":               Ended,
	"stopp":                      Ended,
	"fertig":                     Ended,
	"enter":                      EnterRequested,
	"eingabe":                    EnterRequested,
	"senden":                     SendRequested,
	"absenden":                   SendRequested,
	"neue zeile":                 TextAdded, // Formatierung, siehe formatControl
	"neuer absatz":               TextAdded,
}

// normalize bringt ein Segment oder eine Phrase in Vergleichsform:
// klein, Satzzeichen entfernt (auch innen, z. B. „Abbruch, alles
// verwerfen“), Leerzeichen vereinheitlicht.
func normalize(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.NewReplacer(".", " ", "!", " ", "?", " ", ",", " ", ";", " ", ":", " ").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

// splitClauses zerlegt ein Segment in Sätze (an . ! ?), damit
// zusammengesetzte Steuerungen wie „Stopp. Den letzten Satz
// streichen.“ erkannt werden.
func splitClauses(segment string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(segment, func(r rune) bool {
		return r == '.' || r == '!' || r == '?'
	}) {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Feed verarbeitet ein STT-Segment und liefert die Ereignisse in
// Reihenfolge. Besteht das Segment vollständig aus Steuerphrasen,
// werden sie der Reihe nach ausgeführt; sonst ist das Segment Text.
func (s *Session) Feed(segment string) []Event {
	if !s.active || s.suspended {
		return []Event{{Kind: Ignored}}
	}
	clauses := splitClauses(segment)
	if len(clauses) > 0 {
		kinds := make([]EventKind, 0, len(clauses))
		allControl := true
		for _, c := range clauses {
			kind, ok := controlPhrases[normalize(c)]
			if !ok {
				allControl = false
				break
			}
			kinds = append(kinds, kind)
		}
		if allControl {
			return s.runControl(clauses, kinds)
		}
	}
	formatted := FormatText(segment)
	if formatted == "" {
		return []Event{{Kind: TextAdded}}
	}
	s.appendText(formatted)
	return []Event{{Kind: TextAdded, Text: formatted}}
}

func (s *Session) runControl(clauses []string, kinds []EventKind) []Event {
	var events []Event
	for i, kind := range kinds {
		switch kind {
		case Discarded:
			s.text = ""
			s.active = false
			events = append(events, Event{Kind: Discarded})
			return events
		case Ended:
			s.active = false
			events = append(events, Event{Kind: Ended})
			// Nach „Stopp“ darf dieselbe Äußerung noch „letzten Satz
			// streichen“ enthalten (T-06) — weiter auswerten.
			if i == len(kinds)-1 {
				return events
			}
		case LastSentenceRemoved:
			s.removeLastSentence()
			events = append(events, Event{Kind: LastSentenceRemoved})
		case EnterRequested:
			events = append(events, Event{Kind: EnterRequested})
		case SendRequested:
			events = append(events, Event{Kind: SendRequested})
		case TextAdded: // „neue zeile“ / „neuer absatz“ als eigenes Segment
			if normalize(clauses[i]) == "neuer absatz" {
				s.text = strings.TrimRight(s.text, " ") + "\n\n"
			} else {
				s.text = strings.TrimRight(s.text, " ") + "\n"
			}
			events = append(events, Event{Kind: TextAdded})
		}
	}
	return events
}

// appendText hängt formatierten Text an und hält Satzanfänge groß.
func (s *Session) appendText(t string) {
	if s.text == "" {
		s.text = t
		return
	}
	if strings.HasSuffix(s.text, "\n") {
		s.text += t
		return
	}
	s.text += " " + t
}

// removeLastSentence entfernt den letzten Satz des Entwurfs.
func (s *Session) removeLastSentence() {
	txt := strings.TrimRight(s.text, " \n")
	if txt == "" {
		s.text = ""
		return
	}
	// Letzte Satzgrenze suchen (. ! ? gefolgt von Leerzeichen oder Zeilenumbruch).
	last := -1
	for i := 0; i < len(txt)-1; i++ {
		if (txt[i] == '.' || txt[i] == '!' || txt[i] == '?') && (txt[i+1] == ' ' || txt[i+1] == '\n') {
			last = i
		}
	}
	if last < 0 {
		s.text = "" // nur ein Satz vorhanden
		return
	}
	s.text = txt[:last+1]
}

// punctuationWords werden im Fließtext als Formatierung umgesetzt.
// Nur ganze Wörter (Token-Vergleich), nie Wortteile — „Treffpunkt“
// bleibt „Treffpunkt“.
var punctuationWords = map[string]string{
	"punkt":          ".",
	"komma":          ",",
	"fragezeichen":   "?",
	"ausrufezeichen": "!",
	"doppelpunkt":    ":",
	"semikolon":      ";",
	"klammer auf":    "(",
	"klammer zu":     ")",
	"neue zeile":     "\n",
	"neuer absatz":   "\n\n",
}

// fillers sind Füllwörter, die im Diktat nicht mitgeschrieben werden.
var fillers = map[string]bool{"äh": true, "ähm": true, "hm": true}

// FormatText setzt ein Textsegment um: Füllwörter raus,
// Selbstkorrektur anwenden („…, äh, nein, ich meine Y“ ersetzt das
// letzte Wort vor der Korrektur durch Y), Satzzeichen-Befehle als
// Formatierung, Satzanfänge groß.
func FormatText(segment string) string {
	segment = applySelfCorrection(segment)
	tokens := strings.Fields(segment)
	var out []string
	for i := 0; i < len(tokens); i++ {
		// Zwei-Wort-Befehle zuerst prüfen.
		if i+1 < len(tokens) {
			two := strings.ToLower(strings.Trim(tokens[i], ",")) + " " + strings.ToLower(strings.Trim(tokens[i+1], ","))
			if rep, ok := punctuationWords[two]; ok {
				out = appendPunct(out, rep)
				i++
				continue
			}
		}
		raw := tokens[i]
		word := strings.ToLower(strings.Trim(raw, ","))
		if fillers[word] {
			continue
		}
		if rep, ok := punctuationWords[word]; ok {
			out = appendPunct(out, rep)
			continue
		}
		out = append(out, raw)
	}
	joined := FormatNumbersDE(strings.Join(out, " "))
	joined = strings.ReplaceAll(joined, "\n ", "\n")
	joined = strings.ReplaceAll(joined, "\n\n ", "\n\n")
	return capitalizeSentences(joined)
}

// appendPunct hängt ein Satzzeichen ohne Leerzeichen davor an.
func appendPunct(out []string, punct string) []string {
	if strings.HasPrefix(punct, "\n") {
		if len(out) == 0 {
			return out
		}
		out[len(out)-1] += punct
		return out
	}
	if len(out) == 0 {
		return out
	}
	out[len(out)-1] += punct
	return out
}

// applySelfCorrection setzt „X, äh, nein, ich meine Y“ um: Das letzte
// Wort vor der Korrektur wird durch den Text nach „ich meine“ ersetzt
// (bis zum Satzende). Ohne Korrektur-Marker bleibt der Text unverändert.
func applySelfCorrection(s string) string {
	lower := strings.ToLower(s)
	idx := -1
	markerLen := 0
	for _, marker := range []string{"nein ich meine", "nein, ich meine", "ich meine"} {
		if j := strings.Index(lower, marker); j >= 0 && (idx < 0 || j < idx) {
			// „ich meine“ zählt nur mit vorangehendem Korrektur-Signal.
			if marker == "ich meine" {
				before := lower[:j]
				if !strings.Contains(before, "nein") && !strings.Contains(before, "äh") {
					continue
				}
			}
			idx, markerLen = j, len(marker)
		}
	}
	if idx < 0 {
		return s
	}
	before := strings.TrimRight(s[:idx], " ,")
	after := strings.TrimLeft(s[idx+markerLen:], " ,")
	if before == "" || after == "" {
		return s
	}
	// Füllwörter am Ende des Vorher-Teils („…, äh, nein, ich meine“)
	// dürfen nicht das Ersetzungsziel werden.
	for {
		cut := strings.LastIndex(before, " ")
		last := before
		if cut >= 0 {
			last = before[cut+1:]
		}
		if !fillers[strings.ToLower(strings.Trim(last, ","))] {
			break
		}
		if cut < 0 {
			return s
		}
		before = strings.TrimRight(before[:cut], " ,")
	}
	// Letztes Wort des Vorher-Teils ersetzen.
	cut := strings.LastIndex(before, " ")
	if cut < 0 {
		return after
	}
	return before[:cut+1] + after
}

// capitalizeSentences schreibt Satzanfänge groß (nach . ! ? und am Anfang).
func capitalizeSentences(s string) string {
	runes := []rune(s)
	capNext := true
	for i, r := range runes {
		if capNext && ((r >= 'a' && r <= 'z') || r == 'ä' || r == 'ö' || r == 'ü') {
			runes[i] = []rune(strings.ToUpper(string(r)))[0]
			capNext = false
			continue
		}
		if r == '.' || r == '!' || r == '?' || r == '\n' {
			capNext = true
		} else if r != ' ' {
			capNext = false
		}
	}
	return string(runes)
}
