package scenarios

import "testing"

// TestSimulatedScenarios runs the whole simulated everyday/work
// suite. Real-window counterparts live in
// tools/test-harness/windows-harness.ps1 (docs/test-harness.md).
func TestSimulatedScenarios(t *testing.T) {
	results := RunSimulated()
	if len(results) < 20 {
		t.Fatalf("only %d scenarios, want >= 20", len(results))
	}
	passed := 0
	for _, r := range results {
		if r.Pass {
			passed++
			t.Logf("PASS %-18s %s (%s)", r.ID, r.Name, r.Detail)
		} else {
			t.Errorf("FAIL %-18s %s (%s)", r.ID, r.Name, r.Detail)
		}
	}
	t.Logf("simulated: %d/%d passed", passed, len(results))
}
