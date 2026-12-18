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
