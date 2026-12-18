package liveguard

import "testing"

// GSC loop: toggle at (388,362) clicked repeatedly, alternating
// labels, screen toggling each time. Third repetition is refused.
func TestRepeatedToggleRefused(t *testing.T) {
	g := New()
	g.BeginUtterance("zeig mir die Leistung von Rückenwind Eltern")
	labels := []string{"emotionaleffects.de", "landorya.world", "emotionaleffects.de"}
	for i, label := range labels {
		a := Action{Tool: "click_id", Target: label, X: 388, Y: 362, Changed: true, ChangedKnown: true}
		j := g.CheckBefore(a)
		if i < 2 && j.Verdict != Allow {
			t.Fatalf("click %d should be allowed, got %+v", i+1, j)
		}
		if i == 2 {
			if j.Verdict != WarnStuck || j.Reason != "repeated_target" {
				t.Fatalf("third toggle click must be refused as stuck, got %+v", j)
			}
			if j.Message == "" {
				t.Fatal("stuck judgment needs a recovery instruction")
			}
			return
		}
		g.RecordAfter(a)
	}
}

// Search field (384,362) and toggle (388,362) are the same bucket:
// alternating between them is still one loop.
func TestNearCoordinatesSameBucket(t *testing.T) {
	g := New()
	g.BeginUtterance("suche Rückenwind Eltern")
	for _, x := range []int{384, 388} {
		a := Action{Tool: "click_id", Target: "Property suchen", X: x, Y: 362, Changed: true, ChangedKnown: true}
		if j := g.CheckBefore(a); j.Verdict != Allow {
			t.Fatalf("x=%d should be allowed first, got %+v", x, j)
		}
		g.RecordAfter(a)
	}
	a := Action{Tool: "click_id", Target: "emotionaleffects.de", X: 386, Y: 362}
	if j := g.CheckBefore(a); j.Verdict != WarnStuck {
		t.Fatalf("third click on same spot must be refused, got %+v", j)
	}
}

// Installer: two clicks, screen unchanged both times -> third is
// refused as ineffective (UIPI), with honest user message.
func TestIneffectiveClicksRefused(t *testing.T) {
	g := New()
	g.BeginUtterance("schließ die Installation ab")
	for i := 0; i < 2; i++ {
		a := Action{Tool: "click_target", Target: "OK button in the Installer Language dialog",
			Changed: false, ChangedKnown: true}
		if j := g.CheckBefore(a); j.Verdict != Allow {
			t.Fatalf("attempt %d should be allowed, got %+v", i+1, j)
		}
		g.RecordAfter(a)
	}
	a := Action{Tool: "click_target", Target: "OK button in the installer language window"}
	j := g.CheckBefore(a)
	if j.Verdict != WarnStuck || j.Reason != "ineffective_repeat" {
		t.Fatalf("third ineffective click must be refused, got %+v", j)
	}
}

// A new utterance resets: closing two Excel windows, then asking
// again later, is not a loop.
func TestNewUtteranceResets(t *testing.T) {
	g := New()
	g.BeginUtterance("schließ beides")
	for i := 0; i < 2; i++ {
		a := Action{Tool: "click_id", Target: "Schließen", X: 3152, Y: 48, Changed: true, ChangedKnown: true}
		g.RecordAfter(a)
	}
	g.BeginUtterance("schließ das auch noch")
	a := Action{Tool: "click_id", Target: "Schließen", X: 3152, Y: 48}
	if j := g.CheckBefore(a); j.Verdict != Allow {
		t.Fatalf("new utterance must reset guard, got %+v", j)
	}
}

func TestZeroElementsWarning(t *testing.T) {
	if w := ZeroElementsWarning(0, true); w == "" {
		t.Fatal("0 elements with foreground must warn (UIPI)")
	}
	if w := ZeroElementsWarning(9, true); w != "" {
		t.Fatalf("elements present must not warn, got %q", w)
	}
	if w := ZeroElementsWarning(0, false); w != "" {
		t.Fatalf("no foreground must not warn, got %q", w)
	}
}

func TestAltF4Policy(t *testing.T) {
	if p := JudgeHotkey([]string{"alt", "f4"}, "Schließ beides, Luno."); !p.Allowed {
		t.Fatalf("explicit close must allow Alt+F4, got %+v", p)
	}
	if p := JudgeHotkey([]string{"alt", "f4"}, "öffne Excel"); p.Allowed || !p.ConfirmRequired {
		t.Fatalf("Alt+F4 without close intent must need confirmation, got %+v", p)
	}
	if p := JudgeHotkey([]string{"win", "r"}, "schließ das"); p.Allowed {
		t.Fatal("Win+R stays blocked")
	}
	if p := JudgeHotkey([]string{"ctrl", "n"}, "mach das noch mal"); !p.Allowed {
		t.Fatal("Ctrl+N must stay allowed")
	}
}

func TestAppForegroundMatch(t *testing.T) {
	if !AppForegroundMatch("notepad", "notepad.exe", "Unbenannt – Editor") {
		t.Fatal("notepad foreground must match")
	}
	if AppForegroundMatch("notepad", "chrome.exe", "Google Search Console") {
		t.Fatal("chrome foreground must not count as notepad")
	}
	if !AppForegroundMatch("excel", "excel.exe", "Mappe1 – Excel") {
		t.Fatal("excel foreground must match")
	}
}

func TestEditableAndCandidates(t *testing.T) {
	if !EditableControlType(50004) || EditableControlType(50000) {
		t.Fatal("Edit editable, Button not")
	}
	got := CandidatesFor("Rückenwind Eltern", []string{
		"emotionaleffects.de", "rueckenwind-eltern.de", "landorya.world", "Eltern Portal",
	}, 8)
	if len(got) != 2 || got[0] != "rueckenwind-eltern.de" || got[1] != "Eltern Portal" {
		t.Fatalf("candidates = %v, want eltern matches incl. rueckenwind-eltern.de", got)
	}
}
