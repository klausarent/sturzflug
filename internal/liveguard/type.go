package liveguard

import "strings"

// TypeSignals describes everything known before type_text sends keys.
//
// Denebola 2026-12-18 (second run): the GSC property menu was open,
// the search field had focus and a visible cursor, Klaus could type
// himself — but the focused UIA element reported a container/button
// role, so the PR #5 button-focus refusal rejected every type_text.
// The model turned that refusal into an invented "Windows UI access
// control blocks input" story and gave up.
//
// Keyboard input is not a UIA invoke: SendInput goes to whatever has
// keyboard focus, and web UIs routinely report the focus on a
// container/list while the caret sits in a nested input. A
// non-editable focus role is therefore evidence to verify after
// typing, not a reason to refuse before trying.
type TypeSignals struct {
	FocusFound       bool
	FocusControlType int32
	FocusName        string
	FocusIsPassword  bool
	// SnapshotHasEditable: the last observe_screen contained at
	// least one Edit/ComboBox/Document element.
	SnapshotHasEditable bool
	// SnapshotKnown: a snapshot exists at all. Without one we know
	// nothing about plausible targets.
	SnapshotKnown bool
	Utterance     string
}

// TypeJudgment is the typed verdict for one type_text call.
type TypeJudgment struct {
	Allowed bool
	Reason  string
	// Message is surfaced verbatim in the tool result. It must say
	// what actually happens, so the model cannot invent a blockade.
	Message string
	// VerifyAfter: the focus role was not editable, so the engine
	// must report from the post-type snapshot whether the text
	// visibly arrived instead of claiming success.
	VerifyAfter bool
}

var explicitTypeHints = []string{
	"tipp", "schreib", "eingeben", "gib ein", "gib mal", "such",
	"filter", "type", "enter the", "write",
}

// ExplicitTypeIntent reports whether the user expressly asked for
// typing/searching in this utterance.
func ExplicitTypeIntent(utterance string) bool {
	u := strings.ToLower(utterance)
	for _, h := range explicitTypeHints {
		if strings.Contains(u, h) {
			return true
		}
	}
	return false
}

// JudgeTypeText decides whether keys may be sent.
//
// Refusal is reserved for the two cases where typing is wrong or
// pointless: a password field (hard stop, unchanged) and no
// plausible target at all (snapshot known, no editable element in
// it, focus not editable, user did not ask to type). Every other
// combination sends the keys and verifies afterwards.
func JudgeTypeText(sig TypeSignals) TypeJudgment {
	if sig.FocusIsPassword {
		return TypeJudgment{Reason: "password_focus",
			Message: "Sicherheitsstopp: Fokus liegt auf einem Passwortfeld. Text wurde NICHT getippt."}
	}
	if sig.FocusFound && EditableControlType(sig.FocusControlType) {
		return TypeJudgment{Allowed: true, Reason: "editable_focus",
			Message: "Eingabefeld fokussiert, Tasten werden gesendet."}
	}
	if sig.SnapshotHasEditable {
		return TypeJudgment{Allowed: true, Reason: "container_focus_with_editable", VerifyAfter: true,
			Message: "Fokus-Rolle ist kein Edit (Container/Liste), aber der Snapshot enthält ein Eingabefeld und der Cursor kann darin stehen. Tastatureingabe ist kein UIA-Invoke: Tasten werden gesendet und danach per Snapshot geprüft, ob der Text sichtbar angekommen ist. Nicht als blockiert melden, bevor das geprüft ist."}
	}
	if ExplicitTypeIntent(sig.Utterance) {
		return TypeJudgment{Allowed: true, Reason: "explicit_user_type", VerifyAfter: true,
			Message: "Der Nutzer verlangt ausdrücklich Tippen/Suchen. Tasten werden gesendet, auch wenn die Fokus-Rolle kein Edit meldet, und danach per Snapshot geprüft, ob der Text sichtbar angekommen ist. Nicht als blockiert melden, bevor das geprüft ist."}
	}
	if !sig.SnapshotKnown && !sig.FocusFound {
		// No evidence either way: one attempt with verification is
		// cheaper than a refusal the model turns into a blockade
		// story. The post-type snapshot decides.
		return TypeJudgment{Allowed: true, Reason: "unknown_focus_attempt", VerifyAfter: true,
			Message: "Fokus unbekannt, kein Snapshot. Ein Tipp-Versuch mit anschließender Prüfung per Snapshot statt Verweigerung."}
	}
	return TypeJudgment{Reason: "no_plausible_target",
		Message: "Kein plausibles Eingabeziel: Snapshot ohne Eingabefeld und Fokus ist kein Edit. Text wurde NICHT getippt. observe_screen aufrufen und ein Eingabefeld per click_id fokussieren, dann erneut tippen. Das ist keine Blockade des Systems, nur ein fehlendes Ziel."}
}

// TextVisibleIn reports whether the typed text (or its first token)
// shows up in the post-type element names, e.g. a filtered result
// list or the field content echoed as an element name.
func TextVisibleIn(typed string, names []string) bool {
	return len(CandidatesFor(typed, names, 1)) > 0
}

// TypeOutcomeMessage phrases the honest post-type result.
func TypeOutcomeMessage(typed string, screenChanged, changedKnown, textVisible bool, candidates []string) string {
	switch {
	case textVisible:
		return "Tasten gesendet, Text ist im frischen Snapshot sichtbar (Feld/Ergebnisliste). Ergebnis-Kandidaten prüfen und den passenden Eintrag klicken."
	case changedKnown && screenChanged:
		return "Tasten gesendet, Bildschirm hat sich verändert, der Text selbst ist in den Elementnamen aber nicht sichtbar. Frischen Snapshot prüfen: Steht der Text im Feld oder ist die Liste gefiltert? Erst dann Erfolg oder Misserfolg melden."
	case changedKnown && !screenChanged:
		return "Tasten gesendet, Bildschirm unverändert: Der Text ist vermutlich nicht angekommen. Einmal Eingabefeld per click_id fokussieren und mit replace_all=true erneut tippen. Erst wenn auch das nichts verändert, ehrlich melden, dass die Eingabe hier nicht ankommt — keine erfundene System-Blockade behaupten."
	default:
		return "Tasten gesendet, Wirkung nicht vergleichbar (kein Vorher-Snapshot). Frischen Snapshot prüfen, ob der Text im Feld steht, bevor Erfolg gemeldet wird."
	}
}

var explicitEnterHints = []string{
	"enter", "eingabetaste", "abschicken", "schick ab", "senden",
	"sende", "send", "bestätige", "bestätigen", "submit", "suchen und öffnen",
}

// JudgePressEnter: typing is not sending. press_enter from the
// model is honoured only when the user expressly asked for Enter /
// sending in this utterance; otherwise Enter is stripped and the
// tool result says so, so the model cannot claim "abgeschickt"
// for text that was only typed (Antigravity chatbox, Denebola).
func JudgePressEnter(requested bool, utterance string) (allowed bool, note string) {
	if !requested {
		return false, "Nur getippt, NICHT abgeschickt (kein Enter). Nicht als gesendet melden."
	}
	u := strings.ToLower(utterance)
	// "ohne Enter" / "nicht abschicken" wins over any hint.
	if strings.Contains(u, "ohne enter") || strings.Contains(u, "nicht abschicken") ||
		strings.Contains(u, "nicht senden") || strings.Contains(u, "nur tippen") {
		return false, "Enter wurde nicht gedrückt: Nutzer wollte nur tippen, nicht senden. Text steht im Feld, ist NICHT abgeschickt."
	}
	for _, h := range explicitEnterHints {
		if strings.Contains(u, h) {
			return true, "Enter gedrückt, weil der Nutzer Senden/Bestätigen ausdrücklich verlangt hat."
		}
	}
	return false, "Enter wurde nicht gedrückt: Tippen ist nicht Senden, und der Nutzer hat kein Enter/Senden verlangt. Text steht im Feld, ist NICHT abgeschickt."
}

// IsPopupCloseTarget reports whether a clicked element plausibly
// closed a popup/dialog, after which keyboard focus is usually
// lost and must be restored or honestly reported.
func IsPopupCloseTarget(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	for _, h := range []string{"schließen", "schliessen", "close", "dismiss", "verwerfen", "abbrechen"} {
		if n == h || strings.HasPrefix(n, h+" ") || strings.HasSuffix(n, " "+h) {
			return true
		}
	}
	return false
}
