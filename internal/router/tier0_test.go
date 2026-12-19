package router

import "testing"

func mockKnownApp(q string) (string, bool) {
	switch q {
	case "chrome", "browser", "outlook", "terminal", "antigravity", "rechner":
		return q, true
	case "anti gravity":
		return "antigravity", true
	}
	return "", false
}

func TestRouteGermanTier0(t *testing.T) {
	cases := []struct {
		in       string
		wantKind ActionKind
		wantSub  string
	}{
		{"Stopp!", ActionCancel, ""},
		{"abbrechen", ActionCancel, ""},
		{"ja bitte", ActionConfirm, ""},
		{"rückgängig", ActionUndo, ""},
		{"mach das rückgängig", ActionUndo, ""},
		{"öffne Chrome", ActionOpenApp, "chrome"},
		{"öffne Chrome bitte sofort", ActionOpenApp, "chrome"},
		{"Chrome bitte", ActionOpenApp, "chrome"},
		{"Öffnen Chrome", ActionOpenApp, "chrome"},
		{"Chrome öffnen", ActionOpenApp, "chrome"},
		{"Chrome", ActionOpenApp, "chrome"},
		{"wechsel zu Outlook", ActionOpenApp, "outlook"},
		{"Navigiere zu Amazon", ActionOpenURL, "https://www.amazon.de"},
		{"geht zu Amazon bitte.", ActionOpenURL, "https://www.amazon.de"},
		{"Geh jetzt zu Amazon.", ActionOpenURL, "https://www.amazon.de"},
		{"Such mal nach Jeff Drive.", ActionOpenURL, "https://www.google.de/search?q=jeff+drive"},
		{"such nach Jazz auf YouTube", ActionOpenURL, "https://www.youtube.com/results?search_query=jazz"},
		{"Navigiere zu Spiegel Online", ActionNeedsPlan, ""},
		{"Esmecron", ActionNone, ""},
		{"After Chrome", ActionNone, ""},
		{"That's McCrone.", ActionNone, ""},
		{"Chatbox", ActionClickTarget, "Chatbox"},
		{"geh auf heise punkt de", ActionOpenURL, "https://heise.de"},
		{"öffne YouTube", ActionOpenURL, "https://www.youtube.com"},
		{"such auf YouTube nach Go Tutorial", ActionOpenURL, "https://www.youtube.com/results?search_query=go+tutorial"},
		{"google nach Wetter Berlin", ActionOpenURL, "https://www.google.de/search?q=wetter+berlin"},
		{"schreib Hallo schöne Grüße", ActionTypeText, "Hallo schöne Grüße"},
		{"schreib Hallo und dann bis morgen", ActionTypeText, "Hallo und dann bis morgen"},
		{"schreib bitte nicht antworten", ActionTypeText, "nicht antworten"},
		{"öffne Chrome, nein, ich meinte Outlook", ActionOpenApp, "outlook"},
		{"was ist das da?", ActionNone, ""},
		{"klick nicht auf Senden", ActionNone, ""},
		{"ja nicht abschicken", ActionNone, ""},
		{"tipp auf Speichern", ActionClickTarget, "Speichern"},
		{"tippe auf die Chatbox", ActionClickTarget, "Chatbox"},
		{"klick auf die Chatbox", ActionClickTarget, "Chatbox"},
		{"klick hier", ActionClickAt, "left"},
		{"doppelklick hier", ActionClickAt, "double"},
		{"rechtsklick da", ActionClickAt, "right"},
		{"scroll runter", ActionScroll, ""},
		{"neuer Tab", ActionHotkey, ""},
		{"öffne Chrome und such nach Wetter Berlin", ActionNeedsPlan, ""},
		// Live voice-session regressions (Antigravity in-app search, spelled-out clarification, STT fillers):
		{"öffne n Anti Gravity.", ActionOpenApp, "antigravity"},
		{"in Antigravity sucht nach dem News Chat.", ActionInAppSearch, "antigravity:news chat"},
		{"such innerhalb von Anti Gravity nach Muse, m u s e", ActionInAppSearch, "antigravity:muse"},
		{"hier such nach Muse", ActionInAppSearch, ":muse"},
		{"jetzt such nach Muse, m u s e.", ActionOpenURL, "https://www.google.de/search?q=muse"},
		{"sucht nach dem News Chat.", ActionOpenURL, "https://www.google.de/search?q=news+chat"},
		{"suche in WhatsApp nach meinem Chat mit Nike.", ActionNeedsPlan, ""},
		{"such im Posteingang nach Rechnung", ActionNeedsPlan, ""},
	}

	for _, tc := range cases {
		dec := RouteGerman(tc.in, mockKnownApp)
		if dec.Kind != tc.wantKind {
			t.Errorf("RouteGerman(%q): got kind=%s, want %s (reason=%s)", tc.in, dec.Kind, tc.wantKind, dec.Reason)
			continue
		}
		switch tc.wantKind {
		case ActionOpenApp:
			if dec.AppName != tc.wantSub {
				t.Errorf("RouteGerman(%q): got app=%q, want %q", tc.in, dec.AppName, tc.wantSub)
			}
		case ActionOpenURL:
			if dec.URL != tc.wantSub {
				t.Errorf("RouteGerman(%q): got url=%q, want %q", tc.in, dec.URL, tc.wantSub)
			}
		case ActionTypeText:
			if dec.Text != tc.wantSub {
				t.Errorf("RouteGerman(%q): got text=%q, want %q", tc.in, dec.Text, tc.wantSub)
			}
		case ActionClickTarget:
			if dec.VisualTarget != tc.wantSub {
				t.Errorf("RouteGerman(%q): got target=%q, want %q", tc.in, dec.VisualTarget, tc.wantSub)
			}
		case ActionClickAt:
			if dec.ClickButton != tc.wantSub {
				t.Errorf("RouteGerman(%q): got button=%q, want %q", tc.in, dec.ClickButton, tc.wantSub)
			}
		case ActionInAppSearch:
			got := dec.AppName + ":" + dec.SearchQuery
			if got != tc.wantSub {
				t.Errorf("RouteGerman(%q): got in_app=%q, want %q", tc.in, got, tc.wantSub)
			}
		}
	}
}

func TestDeicticDE(t *testing.T) {
	yes := []string{
		"klick dort drüben",
		"mach das da auf",
		"klick auf diesen Button hier",
		"was ist unter der Maus",
		"klick auf dieses Feld",
	}
	for _, s := range yes {
		if !ContainsDeicticDE(s) {
			t.Errorf("expected deictic=true for %q", s)
		}
	}
	no := []string{
		"klick auf die Chatbox",
		"öffne Chrome",
		"schreib Hallo Welt",
		"Einstellungen öffnen",
	}
	for _, s := range no {
		if ContainsDeicticDE(s) {
			t.Errorf("expected deictic=false for %q", s)
		}
	}
}

func TestDestructiveFlag(t *testing.T) {
	d := RouteGerman("Fenster schließen", mockKnownApp)
	if !d.Destructive {
		t.Errorf("expected Fenster schließen to be flagged destructive")
	}
	d2 := RouteGerman("klick auf Löschen", mockKnownApp)
	if !d2.Destructive {
		t.Errorf("expected klick auf Löschen to be flagged destructive")
	}
}

// T-04 regression: "schreib: <Text>" with colon is dictation,
// not a planner task.
func TestDictateWithColon(t *testing.T) {
	d := RouteGerman("schreib: Prüfe den Build und sag mir, was fehlschlägt", nil)
	if d.Kind != ActionTypeText || d.Text != "Prüfe den Build und sag mir, was fehlschlägt" {
		t.Fatalf("schreib: muss tippen, got %+v", d)
	}
}
