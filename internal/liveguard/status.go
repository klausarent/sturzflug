package liveguard

import "strings"

// TypeStatus keeps the four honest stages apart (Codex review PR6,
// finding 3): requested, keys handed to Windows, text arrived in
// the target field, send confirmed. Permission is never reported
// as outcome; a failed Enter is "not sent"; without proof the
// wording is "Enter gedrückt, Versand unbestätigt" and an
// unconfirmed send is never repeated automatically.
type TypeStatus struct {
	Requested      bool
	KeysHandedOver bool
	ArrivedInField bool
	EnterPressed   bool
	SendConfirmed  bool
	Failed         string // abort/error, takes precedence over all
}

// Sent reports only a confirmed send.
func (s TypeStatus) Sent() bool { return s.SendConfirmed && s.Failed == "" }

// Message phrases the status honestly for the tool result.
func (s TypeStatus) Message() string {
	switch {
	case s.Failed != "":
		return "Eingabe abgebrochen/fehlgeschlagen: " + s.Failed + " Nicht als getippt oder gesendet melden. Unbestätigten Versand nicht automatisch wiederholen."
	case s.SendConfirmed:
		return "Versand bestätigt."
	case s.EnterPressed:
		return "Enter gedrückt, Versand unbestätigt. Nicht als gesendet melden und nicht automatisch wiederholen; erst per observe_screen prüfen."
	case s.ArrivedInField:
		return "Text ist im Zielfeld angekommen, NICHT abgeschickt."
	case s.KeysHandedOver:
		return "Tasten an Windows übergeben, Ankunft im Zielfeld nicht nachgewiesen. Frischen Snapshot prüfen, bevor Erfolg gemeldet wird."
	default:
		return "Eingabe nur angefordert, keine Tasten übergeben."
	}
}

// ArrivedInFieldProof: a new exact value at the target. Substring
// hits are search suggestions, not proof — "Projekt Nord" must not
// count as visible because "Projektarchiv" was already on screen.
// Proof = an element name in `after` that equals the typed text
// (trimmed, case-insensitive) and was not already present in
// `before`, or the count of exact matches grew.
func ArrivedInFieldProof(typed string, before, after []string) bool {
	t := strings.ToLower(strings.TrimSpace(typed))
	if t == "" {
		return false
	}
	count := func(names []string) int {
		n := 0
		for _, name := range names {
			if strings.ToLower(strings.TrimSpace(name)) == t {
				n++
			}
		}
		return n
	}
	return count(after) > count(before)
}
