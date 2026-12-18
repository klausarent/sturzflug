package grounding

import "testing"

func TestTryUIAMatchStrictSafetyAndAliases(t *testing.T) {
	cands := []UIACandidate{
		{Name: "Settings", ControlType: uiaTypeButton, Left: 20, Top: 1900, Right: 140, Bottom: 1960, KeyboardFocusable: true},
		{Name: "Message input", ControlType: uiaTypeComboBox, Left: 600, Top: 1700, Right: 2000, Bottom: 1850, KeyboardFocusable: true},
		{Name: "New Chat", ControlType: uiaTypeButton, Left: 20, Top: 100, Right: 160, Bottom: 150, KeyboardFocusable: true},
		{Name: "Passwort", ControlType: uiaTypeEdit, Left: 600, Top: 900, Right: 1200, Bottom: 950, IsPassword: true, KeyboardFocusable: true},
		{Name: "Save", ControlType: uiaTypeButton, Left: 100, Top: 100, Right: 180, Bottom: 140},
		{Name: "Save", ControlType: uiaTypeButton, Left: 200, Top: 100, Right: 280, Bottom: 140},
	}

	// German "Einstellungen" -> English UIA "Settings"
	res, ok := TryUIAMatch("Einstellungen", cands, 58.2)
	if !ok || res.Source != "uia_local" || res.ScreenX != 80 || res.ScreenY != 1930 {
		t.Fatalf("Einstellungen match = (%+v, %v)", res, ok)
	}

	// German "Chatbox" -> Antigravity UIA ComboBox "Message input" (and NOT the "New Chat" button!)
	res2, ok := TryUIAMatch("Chatbox", cands, 59.0)
	if !ok || res2.ScreenX != 1300 || res2.ScreenY != 1775 {
		t.Fatalf("Chatbox match = (%+v, %v)", res2, ok)
	}

	// Password field must NEVER match
	if _, ok := TryUIAMatch("Passwort", cands, 50.0); ok {
		t.Fatal("password UIA element must never match")
	}

	// Ambiguous duplicate "Save" buttons must fail closed -> false (fall back to Clef-2)
	if _, ok := TryUIAMatch("Speichern", cands, 50.0); ok {
		t.Fatal("ambiguous duplicate Save buttons must fail closed")
	}

	// Regression cases from Council review: negated/dangerous buttons must NEVER match!
	dangerCands := []UIACandidate{
		{Name: "Don't Save", ControlType: uiaTypeButton, Left: 100, Top: 100, Right: 200, Bottom: 140, KeyboardFocusable: true},
		{Name: "Close account", ControlType: uiaTypeButton, Left: 100, Top: 200, Right: 220, Bottom: 240, KeyboardFocusable: true},
		{Name: "Resend", ControlType: uiaTypeButton, Left: 100, Top: 300, Right: 200, Bottom: 340, KeyboardFocusable: true},
		{Name: "New Chat", ControlType: uiaTypeButton, Left: 100, Top: 400, Right: 200, Bottom: 440, KeyboardFocusable: true},
	}
	for _, q := range []string{"Speichern", "Schließen", "Senden", "Chatbox"} {
		if r, ok := TryUIAMatch(q, dangerCands, 50.0); ok {
			t.Errorf("target %q MUST NOT match dangerous/non-edit candidate %+v", q, r)
		}
	}
}
