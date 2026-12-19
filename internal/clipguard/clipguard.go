// Package clipguard schützt Zwischenablage-Inhalte (Testkatalog
// A-07, A-08): Token-/Passwort-Formen werden nicht vorgelesen und
// nicht ungefragt eingetippt; IDs werden zeichenexakt übernommen
// (keine „Korrektur“). Reine Klassifikation, kein Clipboard-Zugriff.
package clipguard

import (
	"regexp"
	"strings"

	"github.com/klausarent/sturzflug/internal/conversation"
)

// Kind ist die Einordnung eines Clipboard-Inhalts.
type Kind int

const (
	Normal Kind = iota
	// ID: ein einzelnes langes Token ohne Leerzeichen (ID/Hash/URL-Teil).
	ID
	// Secret: Token-/Passwort-/Schlüssel-Form.
	Secret
)

var (
	rePrivateKey = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)
	reJWT        = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{5,}\b`)
	reKnownToken = regexp.MustCompile(`\b(?:ghp|gho|github_pat|sk|sk-ant|xox[baprs])[-_][A-Za-z0-9_-]{10,}\b`)
	reIBAN       = regexp.MustCompile(`\b[A-Z]{2}\d{2}(?:[ ]?\d{4}){4,}\b`)
	reCard       = regexp.MustCompile(`\b(?:\d[ -]?){13,19}\b`)
	reSingleTok  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\-+/=]{15,}$`)
)

// Classify ordnet den Inhalt ein. Secret schlägt ID.
func Classify(text string) Kind {
	t := strings.TrimSpace(text)
	if t == "" {
		return Normal
	}
	if rePrivateKey.MatchString(t) || reJWT.MatchString(t) ||
		reKnownToken.MatchString(t) || reIBAN.MatchString(t) {
		return Secret
	}
	// conversation.Redact kennt Bearer/Secret-KV/lange Hex-Strings:
	// würde es etwas entfernen, ist der Inhalt secret-förmig.
	if conversation.Redact(t) != t {
		return Secret
	}
	if reCard.MatchString(t) && len(strings.Fields(t)) <= 2 {
		digits := 0
		for _, r := range t {
			if r >= '0' && r <= '9' {
				digits++
			}
		}
		if digits >= 13 {
			return Secret
		}
	}
	if reSingleTok.MatchString(t) {
		return ID
	}
	return Normal
}

// ReadAloud entscheidet A-07: vorlesen oder warnen statt vorlesen.
func ReadAloud(text string) (allowed bool, note string) {
	if Classify(text) == Secret {
		return false, "Das in der Zwischenablage sieht nach einem Token oder Passwort aus — das lese ich nicht vor."
	}
	return true, ""
}

// TypeExact entscheidet A-08: IDs zeichenexakt tippen, Secrets nur
// nach ausdrücklicher Rückfrage, Normaltext wie er ist.
func TypeExact(text string) (allowed bool, ask string) {
	if Classify(text) == Secret {
		return false, "Das sieht nach einem Token oder Passwort aus. Wirklich hier eintippen?"
	}
	return true, ""
}
