package liveguard

import (
	"strings"
	"unicode"
)

// Effect is an externally visible consequence the user can allow or
// forbid in words. Codex review PR6: the same wish must hold for
// every input path that produces the effect — type_text+Enter, a
// separate Enter hotkey, click_id on "Absenden" and a visual click
// are the same effect and get the same judgment.
type Effect int

const (
	EffectSend Effect = iota
	EffectClose
	EffectDelete
)

func (e Effect) String() string {
	switch e {
	case EffectSend:
		return "send"
	case EffectClose:
		return "close"
	case EffectDelete:
		return "delete"
	}
	return "unknown"
}

// Intent is the parsed user wish for one utterance. Forbidden wins
// over Allowed; a negation binds to its clause, so "Schreib Hallo,
// aber sende es noch nicht" forbids sending while the dictation
// itself stays allowed. Only the current utterance counts — an old
// "schick ab" never authorises a later send.
type Intent struct {
	Forbidden map[Effect]bool
	Allowed   map[Effect]bool
	// DraftOnly: user wants a draft ("nur Entwurf", "nur schreiben").
	DraftOnly bool
}

// effectWords are whole-word stems per effect. Matching is by word,
// never substring: "Center" must not trigger Enter/send.
var effectWords = map[Effect][]string{
	EffectSend:   {"senden", "sende", "sendet", "abschicken", "schick", "schicke", "absenden", "enter", "eingabetaste", "submit", "bestätigen", "bestätige"},
	EffectClose:  {"schließen", "schliessen", "schließ", "schließe", "schliesse", "zumachen", "beenden", "beende", "close"},
	EffectDelete: {"löschen", "loeschen", "lösch", "entfernen", "entferne", "delete", "wegwerfen"},
}

var negationWords = map[string]bool{
	"nicht": true, "nie": true, "niemals": true, "ohne": true,
	"kein": true, "keine": true, "keinen": true, "noch": false,
}

// words splits into lowercase word tokens (letters/digits/umlauts).
func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// clauses splits an utterance at punctuation and contrast words so a
// negation only binds to its own clause.
func clauses(s string) []string {
	s = strings.ToLower(s)
	for _, sep := range []string{",", ";", ".", " aber ", " sondern ", " und dann "} {
		s = strings.ReplaceAll(s, sep, "\x00")
	}
	return strings.Split(s, "\x00")
}

// ParseIntent extracts allowed/forbidden effects from one utterance.
func ParseIntent(utterance string) Intent {
	in := Intent{Forbidden: map[Effect]bool{}, Allowed: map[Effect]bool{}}
	u := strings.ToLower(utterance)
	if strings.Contains(u, "nur entwurf") || strings.Contains(u, "nur schreiben") ||
		strings.Contains(u, "nur tippen") || strings.Contains(u, "als entwurf") {
		in.DraftOnly = true
		in.Forbidden[EffectSend] = true
	}
	for _, cl := range clauses(utterance) {
		toks := words(cl)
		negated := false
		for _, t := range toks {
			if negationWords[t] {
				negated = true
			}
		}
		// "noch nicht" / "erstmal nicht": negation present anyway.
		for eff, stems := range effectWords {
			for _, t := range toks {
				for _, stem := range stems {
					if t == stem {
						if negated {
							in.Forbidden[eff] = true
							delete(in.Allowed, eff)
						} else if !in.Forbidden[eff] {
							in.Allowed[eff] = true
						}
					}
				}
			}
		}
	}
	// Forbidden always wins over an earlier clause's allowance for
	// send/close/delete corrections ("schließ das, nein, nicht
	// schließen" style corrections arrive as their own clause).
	return in
}

// EffectJudgment is the verdict for one attempted effect.
type EffectJudgment struct {
	Allowed bool
	Reason  string
	Message string
}

// JudgeEffect decides whether an effect may happen under this
// utterance. Forbidden -> refused on every path. Send/close/delete
// without explicit allowance -> confirm-required (draft preserved,
// one short question), never silent.
func JudgeEffect(eff Effect, utterance string) EffectJudgment {
	in := ParseIntent(utterance)
	if in.Forbidden[eff] {
		return EffectJudgment{Reason: "user_forbade_" + eff.String(),
			Message: "Nicht ausgeführt: Der Nutzer hat das in dieser Äußerung ausdrücklich ausgeschlossen. Entwurf/Zustand bleibt erhalten. Höchstens eine kurze Rückfrage stellen, nicht trotzdem ausführen."}
	}
	if in.Allowed[eff] {
		return EffectJudgment{Allowed: true, Reason: "explicit_" + eff.String()}
	}
	return EffectJudgment{Reason: eff.String() + "_needs_explicit_wish",
		Message: "Nicht ausgeführt: Der Nutzer hat das in dieser Äußerung nicht ausdrücklich verlangt. Entwurf/Zustand bleibt erhalten; eine kurze Rückfrage stellen statt zu raten."}
}

// EffectForTargetLabel maps a clicked element's label to the effect
// it would produce, if any. Whole-word matching on the label.
func EffectForTargetLabel(label string) (Effect, bool) {
	toks := words(label)
	for _, t := range toks {
		switch t {
		case "absenden", "senden", "abschicken", "submit", "send":
			return EffectSend, true
		case "schließen", "schliessen", "close":
			return EffectClose, true
		case "löschen", "loeschen", "delete", "entfernen":
			return EffectDelete, true
		}
	}
	return 0, false
}

// JudgeClickTarget applies the user wish to a click (click_id and
// visual click_target alike). Ordinary targets pass.
func JudgeClickTarget(label, utterance string) EffectJudgment {
	eff, ok := EffectForTargetLabel(label)
	if !ok {
		return EffectJudgment{Allowed: true, Reason: "clear"}
	}
	return JudgeEffect(eff, utterance)
}
