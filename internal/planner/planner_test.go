package planner

import "testing"

func TestParseAndValidatePlanAtomicRejection(t *testing.T) {
	// Unsafe URL must reject the ENTIRE plan atomically (never run subsequent steps).
	unsafe := `[
		{"op":"open_url","url":"file:///C:/Windows/System32/cmd.exe"},
		{"op":"type","text":"should never run"}
	]`
	if _, err := ParseAndValidatePlan(unsafe); err == nil {
		t.Fatal("expected atomic rejection for unsafe file:// URL")
	}

	// Blocked dangerous hotkey must reject the ENTIRE plan.
	blockedKey := `[{"op":"hotkey","keys":["alt","f4"]}]`
	if _, err := ParseAndValidatePlan(blockedKey); err == nil {
		t.Fatal("expected atomic rejection for alt+f4 planner hotkey")
	}

	// Valid wrapped markdown JSON plan succeeds cleanly.
	raw := "```json\n" + `[
		{"op":"open_url","url":"https://www.google.de/search?q=Wetter"},
		{"op":"sleep","ms":99999},
		{"op":"click_target","target":"first blue result"}
	]` + "\n```"

	steps, err := ParseAndValidatePlan(raw)
	if err != nil {
		t.Fatalf("ParseAndValidatePlan failed: %v", err)
	}
	if len(steps) != 3 {
		t.Fatalf("expected 3 steps, got %d", len(steps))
	}
	if steps[1].Ms != 3000 {
		t.Fatalf("expected sleep clamped to 3000 ms, got %d", steps[1].Ms)
	}
	if steps[2].Button != "left" {
		t.Fatalf("expected default click button left, got %q", steps[2].Button)
	}
}

func TestExtractCFResponseTextArrayAndString(t *testing.T) {
	// Cloudflare Llama-3.3-70B-FP8-Fast frequently returns result.response as a direct JSON array.
	directArr := []byte(`{"success":true,"result":{"response":[{"op":"open_url","url":"https://www.spiegel.de"}]}}`)
	s, err := extractCFResponseText(directArr)
	if err != nil {
		t.Fatalf("extractCFResponseText(array) failed: %v", err)
	}
	steps, err := ParseAndValidatePlan(s)
	if err != nil || len(steps) != 1 || steps[0].URL != "https://www.spiegel.de" {
		t.Fatalf("unexpected steps from direct array: %+v, err=%v", steps, err)
	}

	// Standard string response must also work.
	strResp := []byte(`{"success":true,"result":{"response":"[{\"op\":\"open_app\",\"app\":\"chrome\"}]"}}`)
	s2, err := extractCFResponseText(strResp)
	if err != nil {
		t.Fatalf("extractCFResponseText(string) failed: %v", err)
	}
	steps2, err := ParseAndValidatePlan(s2)
	if err != nil || len(steps2) != 1 || steps2[0].App != "chrome" {
		t.Fatalf("unexpected steps from string response: %+v, err=%v", steps2, err)
	}
}

func TestParseClickIDAndReobserve(t *testing.T) {
	// Valid click_id + type
	raw := `[{"op":"click_id","id":14},{"op":"sleep","ms":120},{"op":"type","text":"Muse"}]`
	steps, err := ParseAndValidatePlan(raw)
	if err != nil || len(steps) != 3 || steps[0].Op != "click_id" || steps[0].ID != 14 || steps[0].Button != "left" {
		t.Fatalf("click_id parse failed: %+v, err=%v", steps, err)
	}

	// Valid open_app + reobserve (as last step)
	raw2 := `[{"op":"open_app","app":"antigravity"},{"op":"reobserve"}]`
	steps2, err := ParseAndValidatePlan(raw2)
	if err != nil || len(steps2) != 2 || steps2[1].Op != "reobserve" {
		t.Fatalf("reobserve parse failed: %+v, err=%v", steps2, err)
	}

	// Invalid: reobserve NOT last step must fail atomically
	badReobs := `[{"op":"reobserve"},{"op":"click_id","id":1}]`
	if _, err := ParseAndValidatePlan(badReobs); err == nil {
		t.Fatal("expected rejection when reobserve is not the final step")
	}

	// Invalid: out-of-range click_id
	badID := `[{"op":"click_id","id":0}]`
	if _, err := ParseAndValidatePlan(badID); err == nil {
		t.Fatal("expected rejection for click_id=0")
	}
	badHighID := `[{"op":"click_id","id":129}]`
	if _, err := ParseAndValidatePlan(badHighID); err == nil {
		t.Fatal("expected rejection for click_id=129 (> 128 cap)")
	}

	// Invalid: stale click_id after open_app/open_url/scroll without reobserve
	staleAfterApp := `[{"op":"open_app","app":"antigravity"},{"op":"click_id","id":4}]`
	if _, err := ParseAndValidatePlan(staleAfterApp); err == nil {
		t.Fatal("expected rejection for click_id after open_app without reobserve")
	}
	staleAfterScroll := `[{"op":"scroll","notches":-5},{"op":"click_id","id":4}]`
	if _, err := ParseAndValidatePlan(staleAfterScroll); err == nil {
		t.Fatal("expected rejection for click_id after scroll without reobserve")
	}
}

func TestParseSecondClickIDStale(t *testing.T) {
	// Two click_id steps in one plan: the second ID comes from a screen
	// that no longer exists after the first click. Must be rejected so
	// the model clicks once, reobserves, then decides again.
	twoClicks := `[{"op":"click_id","id":4},{"op":"click_id","id":7}]`
	if _, err := ParseAndValidatePlan(twoClicks); err == nil {
		t.Fatal("expected rejection for second click_id without reobserve")
	}
	// click + reobserve is the legal loop shape.
	clickReobs := `[{"op":"click_id","id":4},{"op":"reobserve"}]`
	steps, err := ParseAndValidatePlan(clickReobs)
	if err != nil || len(steps) != 2 {
		t.Fatalf("click+reobserve must pass: %+v, err=%v", steps, err)
	}
	// click_target also invalidates the snapshot.
	targetThenID := `[{"op":"click_target","target":"mine cell"},{"op":"click_id","id":2}]`
	if _, err := ParseAndValidatePlan(targetThenID); err == nil {
		t.Fatal("expected rejection for click_id after click_target")
	}
}

// GSC field test: search Edit and property Button 4 px apart must be
// distinguishable in the snapshot the model sees.
func TestFormatScreenContextNearTargets(t *testing.T) {
	out := FormatScreenContext("chrome.exe — Search Console", "", nil, []ScreenElement{
		{ID: 44, Kind: "Edit", Name: "Property suchen", CenterX: 384, CenterY: 362},
		{ID: 45, Kind: "Button", Name: "emotionaleffects.de", CenterX: 388, CenterY: 362},
		{ID: 48, Kind: "Link", Name: "Leistung", CenterX: 384, CenterY: 638},
	})
	for _, want := range []string{"[44] Edit", "EINGABEFELD", "@384,362", "[45] Button", "ACHTUNG nahe Ziele"} {
		if !contains(out, want) {
			t.Fatalf("screen context missing %q:\n%s", want, out)
		}
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
