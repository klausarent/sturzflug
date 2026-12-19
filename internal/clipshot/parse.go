package clipshot

import (
	"regexp"
	"strings"
	"time"
)

// Engine-Anbindung (Katalog K-02, K-03, K-04): Äußerungen erkennen
// und die Einfüge-Entscheidung als gegateten Plan liefern. Die
// Engine führt nur aus, was hier erlaubt wird; Senden/Enter ist in
// keinem Plan enthalten.

// Kind ist die Art des erkannten Screenshot-Auftrags.
type Kind int

const (
	// ScreenshotAndPaste: neuen Screenshot machen und bei Ziel einfügen (K-02).
	ScreenshotAndPaste Kind = iota
	// PasteExisting: vorhandenes Zwischenablage-Bild einfügen (K-03).
	PasteExisting
	// Describe: Bild beschreiben, nichts einfügen (K-04).
	Describe
)

// Request ist ein erkannter Screenshot-Auftrag.
type Request struct {
	Kind   Kind
	Target string // Ziel-App, z. B. "Codex" (leer bei Describe)
	Text   string // optionaler Begleittext („schreib dazu: …“)
}

var (
	// „mach einen Screenshot und füge ihn bei Codex ein“
	reShotPaste = regexp.MustCompile(`(?i)^(?:mach(?:e)?\s+(?:einen\s+)?screenshot|nimm\s+(?:einen\s+)?screenshot|screenshot\s+machen)\s+und\s+füg(?:e)?\s+(?:ihn|das|es)?\s*(?:bei|in)\s+(.+?)\s+ein\.?$`)
	// „füge das Bild bei Claude ein und schreib dazu: Was ist hier falsch?“
	rePasteText = regexp.MustCompile(`(?i)^füg(?:e)?\s+(?:das\s+bild|den\s+screenshot|das|es)\s+(?:bei|in)\s+(.+?)\s+ein(?:\s+und\s+schreib(?:e)?\s+dazu:?\s*(.+))?\.?$`)
	// „was ist auf dem Bild in meiner Zwischenablage?“
	reDescribe = regexp.MustCompile(`(?i)^was\s+ist\s+auf\s+dem\s+bild\s+in\s+(?:meiner\s+)?zwischenablage\??$`)
)

// ParseRequest erkennt Screenshot-Aufträge. ok=false: Router zuständig.
func ParseRequest(utterance string) (Request, bool) {
	s := strings.TrimSpace(utterance)
	if reDescribe.MatchString(s) {
		return Request{Kind: Describe}, true
	}
	if m := reShotPaste.FindStringSubmatch(s); m != nil {
		return Request{Kind: ScreenshotAndPaste, Target: cleanTarget(m[1])}, true
	}
	if m := rePasteText.FindStringSubmatch(s); m != nil {
		return Request{Kind: PasteExisting, Target: cleanTarget(m[1]),
			Text: strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(m[2]), "."))}, true
	}
	return Request{}, false
}

func cleanTarget(s string) string {
	s = strings.TrimSpace(strings.Trim(s, "„“\"'."))
	for _, art := range []string{"dem ", "der ", "das ", "die ", "den "} {
		if strings.HasPrefix(strings.ToLower(s), art) {
			s = strings.TrimSpace(s[len(art):])
			break
		}
	}
	return s
}

// Decision ist der gegatete Ausführungsplan für einen Request.
type Decision struct {
	Allowed  bool   // Engine darf ausführen
	Question string // Rückfrage, wenn nicht erlaubt
	Plan     Plan   // Schritte (nie mit Senden/Enter)
	Verdict  Verdict
	Note     string // Herkunfts-Vermerk für Log/Rückmeldung
}

// DecidePasteRequest wendet die Ledger-Regeln auf einen Request an.
// ScreenshotAndPaste ist immer erlaubt (das Bild wird frisch von
// Luno erzeugt und vermerkt, bevor eingefügt wird). PasteExisting
// nur bei PasteOK; AskStale/AskForeign werden Rückfragen.
func (l *Ledger) DecidePasteRequest(req Request, now time.Time, currentHash string) Decision {
	plan := Plan{TargetApp: req.Target, PasteImage: true, TypeText: req.Text}
	switch req.Kind {
	case ScreenshotAndPaste:
		return Decision{Allowed: true, Plan: plan, Verdict: PasteOK,
			Note: "neuer Screenshot wird erzeugt, vermerkt und dann eingefügt — ohne Senden"}
	case PasteExisting:
		verdict, note := l.DecidePaste(now, currentHash)
		if verdict != PasteOK {
			return Decision{Allowed: false, Plan: plan, Verdict: verdict,
				Question: note + " Soll ich stattdessen einen neuen Screenshot machen?",
				Note:     note}
		}
		return Decision{Allowed: true, Plan: plan, Verdict: verdict, Note: note}
	default: // Describe: nie einfügen
		return Decision{Allowed: false, Verdict: AskForeign,
			Note: l.DescribeNote(now, currentHash)}
	}
}
