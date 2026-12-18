package liveguard

import (
	"strings"
	"testing"
)

// Denebola second run: GSC property menu open, search field focused
// with cursor, focused UIA element reports a container/button role,
// snapshot contains the Edit. Typing must be attempted, not refused.
func TestContainerFocusWithEditableTypes(t *testing.T) {
	j := JudgeTypeText(TypeSignals{
		FocusFound: true, FocusControlType: 50000, FocusName: "rückenwindeltern.de",
		SnapshotKnown: true, SnapshotHasEditable: true,
		Utterance: "Ändere mal die Property zu emotional effects.",
	})
	if !j.Allowed || !j.VerifyAfter || j.Reason != "container_focus_with_editable" {
		t.Fatalf("container focus + editable in snapshot must type with verify, got %+v", j)
	}
	if strings.Contains(j.Message, "NICHT getippt") {
		t.Fatalf("message must not claim refusal: %q", j.Message)
	}
}

func TestExplicitTypeIntentOverridesRole(t *testing.T) {
	for _, u := range []string{"Tippe emotional.", "An der Stelle musst du tippen.", "such nach Rückenwind"} {
		j := JudgeTypeText(TypeSignals{
			FocusFound: true, FocusControlType: 50008, // List
			SnapshotKnown: true, SnapshotHasEditable: false, Utterance: u,
		})
		if !j.Allowed {
			t.Fatalf("%q must allow typing, got %+v", u, j)
		}
	}
}

func TestPasswordFocusStillHardStop(t *testing.T) {
	j := JudgeTypeText(TypeSignals{
		FocusFound: true, FocusControlType: 50004, FocusIsPassword: true,
		SnapshotKnown: true, SnapshotHasEditable: true, Utterance: "tippe mein Passwort",
	})
	if j.Allowed || j.Reason != "password_focus" {
		t.Fatalf("password focus must stay hard-blocked, got %+v", j)
	}
}

func TestNoPlausibleTargetRefusedHonestly(t *testing.T) {
	j := JudgeTypeText(TypeSignals{
		FocusFound: true, FocusControlType: 50000, FocusName: "OK",
		SnapshotKnown: true, SnapshotHasEditable: false, Utterance: "mach weiter",
	})
	if j.Allowed || j.Reason != "no_plausible_target" {
		t.Fatalf("no target at all must refuse, got %+v", j)
	}
	if !strings.Contains(j.Message, "keine Blockade") {
		t.Fatalf("refusal must not sound like a system blockade: %q", j.Message)
	}
}

func TestEditableFocusTypes(t *testing.T) {
	j := JudgeTypeText(TypeSignals{FocusFound: true, FocusControlType: 50004, SnapshotKnown: true, SnapshotHasEditable: true})
	if !j.Allowed || j.VerifyAfter {
		t.Fatalf("edit focus types without verify flag, got %+v", j)
	}
}

func TestUnknownFocusAttemptsOnce(t *testing.T) {
	j := JudgeTypeText(TypeSignals{Utterance: "schreib Hallo"})
	if !j.Allowed || !j.VerifyAfter {
		t.Fatalf("unknown focus must attempt with verify, got %+v", j)
	}
}

func TestTypeOutcomeMessages(t *testing.T) {
	if m := TypeOutcomeMessage("emotional", true, true, true, []string{"emotionaleffects.de"}); !strings.Contains(m, "sichtbar") {
		t.Fatalf("visible outcome: %q", m)
	}
	if m := TypeOutcomeMessage("emotional", false, true, false, nil); !strings.Contains(m, "vermutlich nicht angekommen") || strings.Contains(m, "Zugriffskontrolle") {
		t.Fatalf("unchanged outcome must be honest without invented blockade: %q", m)
	}
	if !TextVisibleIn("emotional effects", []string{"emotionaleffects.de"}) {
		t.Fatal("candidate must count as visible")
	}
}

func TestPressEnterPolicy(t *testing.T) {
	if ok, note := JudgePressEnter(true, "Schreib: Ich kann hier tippen."); ok || !strings.Contains(note, "NICHT abgeschickt") {
		t.Fatalf("typing is not sending: ok=%v note=%q", ok, note)
	}
	if ok, _ := JudgePressEnter(true, "Schreib Hallo und schick ab."); !ok {
		t.Fatal("explicit send must allow Enter")
	}
	if ok, _ := JudgePressEnter(true, "Tipp das ohne Enter ein."); ok {
		t.Fatal("'ohne Enter' must win")
	}
	if ok, note := JudgePressEnter(false, "schreib Hallo"); ok || !strings.Contains(note, "NICHT abgeschickt") {
		t.Fatalf("no enter requested: ok=%v note=%q", ok, note)
	}
}

func TestPopupCloseTarget(t *testing.T) {
	if !IsPopupCloseTarget("Schließen") || !IsPopupCloseTarget("Close") {
		t.Fatal("close targets must be recognised")
	}
	if IsPopupCloseTarget("Property suchen") || IsPopupCloseTarget("Schließen und speichern") == false {
		// "Schließen und speichern" starts with the hint: recognised.
		if IsPopupCloseTarget("Property suchen") {
			t.Fatal("search field is not a popup close")
		}
	}
}
