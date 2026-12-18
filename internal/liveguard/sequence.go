package liveguard

// Sequence guards one batch of dependent tool calls from a single
// model answer (Codex review PR6, finding 1).
//
// Rules:
//   - A failed / abort_stale / confirm-pending / cancelled step ends
//     the dependent chain: every later dependent step is skipped
//     with a reason per tool ID, no keys are sent for it.
//   - Numeric element IDs belong to one snapshot generation. After
//     an action renumbered the table (post-action observe), a later
//     click_id from the same model answer must never resolve
//     against the new table (old #2 "Vorschau" vs new #2
//     "Absenden"). It is skipped; the model re-observes.
//   - observe_screen is never dependent: looking is always allowed.
type Sequence struct {
	TaskID     string
	failed     string // reason the chain ended, "" while healthy
	renumbered bool   // an action produced a fresh ID table
}

// NewSequence starts a batch guard for one task/utterance.
func NewSequence(taskID string) *Sequence { return &Sequence{TaskID: taskID} }

// Dependent reports whether a tool's effect depends on earlier
// steps of the batch having succeeded.
func Dependent(tool string) bool { return tool != "observe_screen" }

// SkipReason returns "" if the call may run, else why it is skipped.
func (s *Sequence) SkipReason(tool string) string {
	if !Dependent(tool) {
		return ""
	}
	if s.failed != "" {
		return "übersprungen: abhängige Aktionsfolge nach Fehlschlag beendet (" + s.failed + "). Keine Tasten/Klicks für diesen Schritt. Erst observe_screen und neu planen."
	}
	if tool == "click_id" && s.renumbered {
		return "übersprungen: Die Element-Nummern stammen aus der alten Bildschirmaufnahme, die Tabelle wurde nach der vorigen Aktion neu nummeriert. Alte IDs nie gegen die neue Tabelle auflösen. observe_screen aufrufen und ID aus dem frischen Snapshot wählen."
	}
	return ""
}

// RecordResult feeds one executed call's outcome back. ok=false,
// abort_stale and confirm-pending verdicts end the chain. A
// successful action that produced a fresh snapshot renumbers IDs.
func (s *Sequence) RecordResult(tool string, ok bool, verdict string, renumbered bool) {
	if renumbered {
		s.renumbered = true
	}
	if s.failed != "" {
		return
	}
	switch {
	case verdict == "abort_stale":
		s.failed = "abort_stale"
	case verdict == "confirm_required" || verdict == "clarify":
		s.failed = "Bestätigung/Rückfrage ausstehend"
	case !ok && Dependent(tool):
		s.failed = tool + " fehlgeschlagen"
	}
}

// Fail ends the chain explicitly (cancel, window change mid-batch).
func (s *Sequence) Fail(reason string) {
	if s.failed == "" {
		s.failed = reason
	}
}

// Failed reports whether the chain has ended and why.
func (s *Sequence) Failed() (string, bool) { return s.failed, s.failed != "" }
