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
