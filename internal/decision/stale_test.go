package decision

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Eval für das abort_stale-Gate wie in der Engine verdrahtet:
// Planer (Snapshot -> Plan bis 6 s -> Ausführung, Altersgrenze 20 s)
// und Live-click_id (observe_screen -> Klick, Altersgrenze 60 s).
// Frische/gültige Ziele dürfen nie blockiert werden (False Blocks),
// veraltete müssen mit Grund und deutscher Meldung abbrechen.
func TestEvalStaleGate(t *testing.T) {
	const plannerMaxAge = 20 * time.Second
	const liveMaxAge = 60 * time.Second

	fresh := []struct {
		name string
		in   Signals
	}{
		{"planner fast plan same window", Signals{SnapshotAge: 400 * time.Millisecond, SnapshotMaxAge: plannerMaxAge}},
		{"planner slow plan at timeout", Signals{SnapshotAge: 6 * time.Second, SnapshotMaxAge: plannerMaxAge}},
		{"planner age exactly at limit", Signals{SnapshotAge: plannerMaxAge, SnapshotMaxAge: plannerMaxAge}},
		{"live click seconds after observe", Signals{SnapshotAge: 3 * time.Second, SnapshotMaxAge: liveMaxAge}},
		{"live click after short discussion", Signals{SnapshotAge: 45 * time.Second, SnapshotMaxAge: liveMaxAge}},
		{"live age exactly at limit", Signals{SnapshotAge: liveMaxAge, SnapshotMaxAge: liveMaxAge}},
		{"no age check configured", Signals{SnapshotAge: time.Hour}},
		{"target unmoved", Signals{TargetName: "Einstellungen", TargetMovedPx: 0}},
		{"target layout shift", Signals{TargetName: "Einstellungen", TargetMovedPx: 24}},
		{"target scroll shift", Signals{TargetName: "Weiter", TargetMovedPx: 180}},
		{"target at move limit", Signals{TargetName: "Weiter", TargetMovedPx: DefaultTargetMaxMovePx}},
		{"same fingerprint", Signals{PlannedFingerprint: "aaa", CurrentFingerprint: "aaa"}},
		{"no fingerprint evidence", Signals{PlannedFingerprint: "aaa"}},
		{"fresh confirmed risky stays proceed", Signals{SnapshotAge: time.Second, SnapshotMaxAge: plannerMaxAge, Destructive: true, Confirmed: true}},
	}
	falseBlocks := 0
	for _, c := range fresh {
		if j := Judge(c.in); j.Verdict != Proceed {
			falseBlocks++
			t.Errorf("false block: %s -> %s (%s)", c.name, j.Verdict, j.Reason)
		}
	}

	stale := []struct {
		name       string
		in         Signals
		wantReason string
	}{
		{"window switched during planning", Signals{WindowChanged: true, SnapshotAge: 2 * time.Second, SnapshotMaxAge: plannerMaxAge}, "window_changed"},
		{"window switched before live click", Signals{WindowChanged: true, SnapshotAge: 5 * time.Second, SnapshotMaxAge: liveMaxAge}, "window_changed"},
		{"target gone", Signals{TargetName: "Einstellungen", TargetGone: true}, "target_gone"},
		{"target moved beyond limit", Signals{TargetName: "Weiter", TargetMovedPx: DefaultTargetMaxMovePx + 1}, "target_moved"},
		{"target moved far", Signals{TargetName: "Weiter", TargetMovedPx: 900}, "target_moved"},
		{"planner snapshot older than limit", Signals{SnapshotAge: plannerMaxAge + time.Second, SnapshotMaxAge: plannerMaxAge}, "snapshot_too_old"},
		{"live snapshot minutes old", Signals{SnapshotAge: 3 * time.Minute, SnapshotMaxAge: liveMaxAge}, "snapshot_too_old"},
		{"fingerprint changed", Signals{PlannedFingerprint: "aaa", CurrentFingerprint: "bbb"}, "fingerprint_changed"},
	}
	caught := 0
	for _, c := range stale {
		j := Judge(c.in)
		if j.Verdict != AbortStale || j.Reason != c.wantReason {
			t.Errorf("%s: verdict = %s (%s), want abort_stale (%s)", c.name, j.Verdict, j.Reason, c.wantReason)
			continue
		}
		if j.Message == "" || !strings.Contains(j.Message, "nicht") {
			t.Errorf("%s: message missing/unclear: %q", c.name, j.Message)
			continue
		}
		caught++
	}
	t.Logf("eval stale gate: fresh %d/%d proceed (false blocks %d), stale %d/%d abort_stale",
		len(fresh)-falseBlocks, len(fresh), falseBlocks, caught, len(stale))
}

func TestStalePriorityAndMessage(t *testing.T) {
	// Fensterwechsel schlägt Ziel-/Alterssignale aus dem alten Fenster.
	j := Judge(Signals{
		WindowChanged: true, TargetGone: true,
		SnapshotAge: time.Hour, SnapshotMaxAge: time.Second,
	})
	if j.Reason != "window_changed" {
		t.Fatalf("window priority: %s", j.Reason)
	}
	// Ziel weg ist aussagekräftiger als Wanderung/Alter und nennt das Ziel.
	j = Judge(Signals{TargetName: "Archivieren", TargetGone: true, TargetMovedPx: 999})
	if j.Reason != "target_gone" || !strings.Contains(j.Message, "„Archivieren“") {
		t.Fatalf("target gone: %+v", j)
	}
	// Ohne Zielname keine leeren Anführungszeichen.
	j = Judge(Signals{TargetGone: true})
	if strings.Contains(j.Message, "„“") {
		t.Fatalf("empty target quotes: %q", j.Message)
	}
	// Stale schlägt Rückfrage/Bestätigung (bestehende Priorität bleibt).
	j = Judge(Signals{WindowChanged: true, Destructive: true, Resolution: ambiguous()})
	if j.Verdict != AbortStale {
		t.Fatalf("stale before clarify/confirm: %s", j.Verdict)
	}
	// Eigene Wanderungsgrenze schlägt den Default.
	if j := Judge(Signals{TargetMovedPx: 100, TargetMaxMovePx: 50}); j.Reason != "target_moved" {
		t.Fatalf("custom move limit: %+v", j)
	}
	if j := Judge(Signals{TargetMovedPx: 100, TargetMaxMovePx: 200}); j.Verdict != Proceed {
		t.Fatalf("custom move limit proceed: %+v", j)
	}
}

func TestStaleErrorRoundTrip(t *testing.T) {
	j := Judge(Signals{TargetName: "Einstellungen", TargetGone: true})
	err := fmt.Errorf("Plan abgebrochen: %w", StaleError{Judgment: j})
	got, ok := AsStale(err)
	if !ok || got.Reason != "target_gone" {
		t.Fatalf("AsStale: %+v ok=%v", got, ok)
	}
	if !strings.Contains(err.Error(), "abort_stale (target_gone)") ||
		!strings.Contains(err.Error(), "Einstellungen") {
		t.Fatalf("error text: %q", err.Error())
	}
	if _, ok := AsStale(fmt.Errorf("anderer Fehler")); ok {
		t.Fatal("AsStale matched unrelated error")
	}
}

func TestFirstWindowBoundOp(t *testing.T) {
	cases := []struct {
		ops   []string
		want  string
		bound bool
	}{
		{[]string{"click_id"}, "click_id", true},
		{[]string{"sleep", "click_id"}, "click_id", true},
		{[]string{"type"}, "type", true},
		{[]string{"hotkey"}, "hotkey", true},
		{[]string{"scroll", "reobserve"}, "scroll", true},
		{[]string{"click_target"}, "click_target", true},
		// Plan wechselt das Fenster selbst: nicht an den Snapshot gebunden.
		{[]string{"open_app", "type"}, "", false},
		{[]string{"open_url", "click_target"}, "", false},
		{[]string{"sleep", "open_app"}, "", false},
		{[]string{"reobserve"}, "", false},
		{nil, "", false},
	}
	for _, c := range cases {
		op, bound := FirstWindowBoundOp(c.ops)
		if op != c.want || bound != c.bound {
			t.Errorf("FirstWindowBoundOp(%v) = %q,%v want %q,%v", c.ops, op, bound, c.want, c.bound)
		}
	}
}
