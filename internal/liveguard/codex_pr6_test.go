package liveguard

import "testing"

// Codex review PR6 acceptance cases.

func TestSequenceWindowChangeStopsDependentType(t *testing.T) {
	s := NewSequence("t1")
	s.RecordResult("click_id", false, "abort_stale", false)
	if s.SkipReason("type_text") == "" {
		t.Fatal("window-change: type_text after abort_stale must be skipped (no Ctrl+A/Entf/Hallo)")
	}
	if s.SkipReason("observe_screen") != "" {
		t.Fatal("observe_screen must stay allowed")
	}
}

func TestSequenceBadIDAndOldSnapshot(t *testing.T) {
	for _, verdict := range []string{"", "abort_stale", "confirm_required"} {
		s := NewSequence("t")
		s.RecordResult("click_id", false, verdict, false)
		if s.SkipReason("type_text") == "" || s.SkipReason("hotkey") == "" {
			t.Fatalf("verdict %q: dependent steps must stop", verdict)
		}
	}
}

func TestSequenceIDShift(t *testing.T) {
	s := NewSequence("t")
	s.RecordResult("click_id", true, "", true) // renumbered table
	if s.SkipReason("click_id") == "" {
		t.Fatal("id-shift: old numeric ID must not resolve against new table")
	}
	if s.SkipReason("type_text") != "" {
		t.Fatal("type_text after successful click stays allowed")
	}
}

func TestIntentNegationsAllPaths(t *testing.T) {
	cases := []struct {
		utterance string
		eff       Effect
		allowed   bool
	}{
		{"Schreib Hallo, aber sende es noch nicht", EffectSend, false},
		{"Schreib Hallo ohne Enter", EffectSend, false},
		{"Wir treffen uns im Center", EffectSend, false},
		{"Füll das Formular aus, aber bitte nicht absenden", EffectSend, false},
		{"Bitte das Fenster nicht schließen", EffectClose, false},
		{"Lösch das bitte nicht", EffectDelete, false},
		{"Schreib Hallo und schick ab", EffectSend, true},
		{"Schließe bitte das Fenster", EffectClose, true},
		{"Lösch die Datei", EffectDelete, true},
		{"Nur Entwurf, schreib Hallo", EffectSend, false},
	}
	for _, c := range cases {
		if got := JudgeEffect(c.eff, c.utterance).Allowed; got != c.allowed {
			t.Errorf("%q effect %s: allowed=%v want %v", c.utterance, c.eff, got, c.allowed)
		}
	}
	// Same wish on click and hotkey paths.
	if JudgeClickTarget("Absenden", "Füll das Formular aus, aber bitte nicht absenden").Allowed {
		t.Error("click on Absenden must be refused")
	}
	if JudgeClickTarget("Löschen", "Lösch das bitte nicht").Allowed {
		t.Error("click on Löschen must be refused")
	}
	if JudgeHotkey([]string{"enter"}, "Schreib Hallo ohne Enter").Allowed {
		t.Error("separate Enter hotkey must be refused")
	}
	if JudgeHotkey([]string{"alt", "f4"}, "Bitte das Fenster nicht schließen").Allowed {
		t.Error("Alt+F4 must be refused")
	}
	if ok, _ := JudgePressEnter(true, "Wir treffen uns im Center"); ok {
		t.Error("Center must not trigger Enter")
	}
}

func TestHonestStatus(t *testing.T) {
	if (TypeStatus{Requested: true, KeysHandedOver: true, EnterPressed: true, Failed: "Enter fehlgeschlagen"}).Sent() {
		t.Fatal("failed Enter must not be sent")
	}
	st := TypeStatus{Requested: true, KeysHandedOver: true, EnterPressed: true}
	if st.Sent() || st.Message() == "" {
		t.Fatal("unconfirmed send must not report sent")
	}
	if ArrivedInFieldProof("Projekt Nord", []string{"Projektarchiv"}, []string{"Projektarchiv"}) {
		t.Fatal("substring hit is not arrival proof")
	}
	if !ArrivedInFieldProof("Projekt Nord", []string{"Projektarchiv"}, []string{"Projektarchiv", "Projekt Nord"}) {
		t.Fatal("new exact value is arrival proof")
	}
}

func TestLoopGuardToggleVsSearchField(t *testing.T) {
	g := New()
	g.BeginTask("task-1", "Ändere die Property")
	toggle := Action{Tool: "click_id", Target: "rückenwindeltern.de", Role: "Button", ElementID: "toggle", Window: "chrome", TaskID: "task-1", X: 388, Y: 362, Changed: true, ChangedKnown: true}
	g.RecordAfter(toggle)
	g.RecordAfter(toggle)
	if g.CheckBefore(toggle).Verdict != WarnStuck {
		t.Fatal("third toggle click must be stuck")
	}
	field := Action{Tool: "click_id", Target: "Property suchen", Role: "Edit", ElementID: "search", Window: "chrome", TaskID: "task-1", X: 384, Y: 362}
	if g.CheckBefore(field).Verdict == WarnStuck {
		t.Fatal("search field 4px away must not share the toggle counter")
	}
	// New speech order, same wording: counter resets.
	g.BeginTask("task-2", "Ändere die Property")
	toggle.TaskID = "task-2"
	if g.CheckBefore(toggle).Verdict == WarnStuck {
		t.Fatal("new task must reset counters")
	}
}

func TestForegroundProcessFirst(t *testing.T) {
	if AppForegroundMatch("excel", "chrome.exe", "Excel-Vorlagen — Google Chrome") {
		t.Fatal("Chrome tab Excel-Vorlagen is not Excel")
	}
	if !AppForegroundMatch("excel", "excel.exe", "Mappe1") {
		t.Fatal("excel.exe must match")
	}
}
