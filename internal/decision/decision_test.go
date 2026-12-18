package decision

import (
	"strings"
	"testing"
	"time"

	"github.com/klausarent/sturzflug/internal/conversation"
	"github.com/klausarent/sturzflug/internal/loopguard"
	"github.com/klausarent/sturzflug/internal/privacy"
	"github.com/klausarent/sturzflug/internal/router"
)

func ambiguous() conversation.Resolution {
	return conversation.Resolution{
		Kind:     conversation.ResolutionAmbiguous,
		Question: "Meinst du Excel oder Outlook?",
	}
}

func TestJudgeEveryVerdict(t *testing.T) {
	cases := []struct {
		name string
		in   Signals
		want Verdict
	}{
		{"proceed clear", Signals{}, Proceed},
		{"proceed single target", Signals{Resolution: conversation.Resolution{Kind: conversation.ResolutionTarget, Target: "Outlook"}}, Proceed},
		{"clarify ambiguous", Signals{Resolution: ambiguous()}, Clarify},
		{"confirm destructive", Signals{Destructive: true}, Confirm},
		{"confirm risky label", Signals{RiskyLabel: "Löschen"}, Confirm},
		{"proceed confirmed risky", Signals{Destructive: true, Confirmed: true}, Proceed},
		{"abort stale age", Signals{SnapshotAge: 3 * time.Second, SnapshotMaxAge: time.Second}, AbortStale},
		{"abort stale fingerprint", Signals{PlannedFingerprint: "aaa", CurrentFingerprint: "bbb"}, AbortStale},
		{"proceed same fingerprint", Signals{PlannedFingerprint: "aaa", CurrentFingerprint: "aaa"}, Proceed},
		{"abort privacy", Signals{Privacy: privacy.Verdict{Blocked: true, Reason: "x"}}, Abort},
		{"abort loop stuck", Signals{Loop: loopguard.Stuck, HasLoop: true}, Abort},
		{"abort loop oscillation", Signals{Loop: loopguard.Oscillation, HasLoop: true}, Abort},
		{"abort loop budget", Signals{Loop: loopguard.BudgetExhausted, HasLoop: true}, Abort},
		{"proceed loop continue", Signals{Loop: loopguard.Continue, HasLoop: true}, Proceed},
		{"done goal", Signals{GoalReached: true}, Done},
	}
	for _, c := range cases {
		j := Judge(c.in)
		if j.Verdict != c.want {
			t.Errorf("%s: verdict = %s (%s), want %s", c.name, j.Verdict, j.Reason, c.want)
		}
		if j.Reason == "" {
			t.Errorf("%s: empty reason", c.name)
		}
		if (c.want == Clarify || c.want == Confirm) && j.Question == "" {
			t.Errorf("%s: %s without question", c.name, c.want)
		}
	}
}

func TestJudgePriority(t *testing.T) {
	// Done schlägt riskant+mehrdeutig: nichts mehr ausführen.
	if j := Judge(Signals{GoalReached: true, Destructive: true, Resolution: ambiguous()}); j.Verdict != Done {
		t.Fatalf("done priority: %s", j.Verdict)
	}
	// Veraltet schlägt Rückfrage/Bestätigung: erst neu beobachten.
	j := Judge(Signals{
		PlannedFingerprint: "a", CurrentFingerprint: "b",
		Destructive: true, Resolution: ambiguous(),
	})
	if j.Verdict != AbortStale {
		t.Fatalf("stale priority: %s", j.Verdict)
	}
	// Mehrdeutig schlägt riskant: erst klären, was gemeint ist.
	if j := Judge(Signals{Destructive: true, Resolution: ambiguous()}); j.Verdict != Clarify {
		t.Fatalf("clarify before confirm: %s", j.Verdict)
	}
	// Privacy schlägt Rückfrage.
	j = Judge(Signals{Privacy: privacy.Verdict{Blocked: true}, Resolution: ambiguous()})
	if j.Verdict != Abort {
		t.Fatalf("privacy priority: %s", j.Verdict)
	}
}

func TestJudgeEmptyPlan(t *testing.T) {
	if j := JudgeEmptyPlan(true); j.Verdict != Proceed || j.Reason != "goal_check_required" {
		t.Fatalf("first empty plan: %+v", j)
	}
	if j := JudgeEmptyPlan(false); j.Verdict != Done {
		t.Fatalf("second empty plan: %+v", j)
	}
}

func TestRiskyLabel(t *testing.T) {
	risky := []string{"Löschen", "Jetzt kaufen", "Senden", "Absenden", "Delete", "Buy now", "Archivieren", "Bestellen"}
	safe := []string{"", "Einstellungen", "Chatbox", "Sender", "Kaufhaus", "Speichern", "Suchfeld", "Weiter"}
	for _, l := range risky {
		if !RiskyLabel(l) {
			t.Errorf("RiskyLabel(%q) = false, want true", l)
		}
	}
	for _, l := range safe {
		if RiskyLabel(l) {
			t.Errorf("RiskyLabel(%q) = true, want false", l)
		}
	}
}

func TestLooksLikeReference(t *testing.T) {
	yes := []string{"nochmal", "mach das nochmal", "schließ das", "das gleiche", "noch einmal bitte", "klick dort", "das da"}
	no := []string{"", "öffne Chrome", "such nach Kopfhörern", "öffne das Dokument über die Quartalszahlen im Ordner Berichte", "schreib Hallo Welt und dann bis morgen", "klick auf das Suchfeld", "schließ das Fenster"}
	for _, u := range yes {
		if !LooksLikeReference(u) {
			t.Errorf("LooksLikeReference(%q) = false, want true", u)
		}
	}
	for _, u := range no {
		if LooksLikeReference(u) {
			t.Errorf("LooksLikeReference(%q) = true, want false", u)
		}
	}
}

func storeWith(t *testing.T, turns ...conversation.Turn) *conversation.Store {
	t.Helper()
	s, err := conversation.New(conversation.Options{Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range turns {
		s.Record(turn)
	}
	return s
}

// Gate-Verhalten wie in der Engine verdrahtet: Referenzauflösung nur bei
// kurzen Folge-Äußerungen, Urteil darüber, Wiederholung rekonstruieren.
func gate(t *testing.T, s *conversation.Store, utterance string) (Judgment, router.Decision, bool) {
	t.Helper()
	if !LooksLikeReference(utterance) {
		return Judgment{Verdict: Proceed, Reason: "not_a_reference"}, router.Decision{}, false
	}
	res := s.ResolveReference(utterance, "private", 2*time.Minute)
	j := Judge(Signals{Resolution: res})
	dec, ok := RepeatDecision(res)
	return j, dec, ok
}

func TestGateAmbiguousAsks(t *testing.T) {
	s := storeWith(t,
		conversation.Turn{Utterance: "Öffne Outlook", App: "Outlook", Target: "Outlook"},
		conversation.Turn{Utterance: "Öffne Excel", App: "Excel", Target: "Excel"},
	)
	j, _, _ := gate(t, s, "schließ das")
	if j.Verdict != Clarify {
		t.Fatalf("verdict = %s, want clarify", j.Verdict)
	}
	if !strings.Contains(j.Question, "Excel") || !strings.Contains(j.Question, "Outlook") {
		t.Fatalf("question = %q", j.Question)
	}
}

func TestGateRepeatWithoutModel(t *testing.T) {
	cases := []struct {
		name string
		turn conversation.Turn
		want router.ActionKind
	}{
		{"search url", conversation.Turn{Utterance: "Such nach Kopfhörern", Query: "Kopfhörer", URL: "https://www.google.de/search?q=Kopfh%C3%B6rer"}, router.ActionOpenURL},
		{"app search", conversation.Turn{Utterance: "Such in Outlook nach Rechnung", App: "Outlook", Query: "Rechnung"}, router.ActionInAppSearch},
		{"query only", conversation.Turn{Utterance: "Such nach Jazz", Query: "Jazz"}, router.ActionOpenURL},
		{"app", conversation.Turn{Utterance: "Öffne Outlook", App: "Outlook", Target: "Outlook"}, router.ActionOpenApp},
		{"click target", conversation.Turn{Utterance: "Klick auf Einstellungen", Target: "Einstellungen"}, router.ActionClickTarget},
	}
	for _, c := range cases {
		s := storeWith(t, c.turn)
		j, dec, ok := gate(t, s, "nochmal")
		if j.Verdict != Proceed || !ok || dec.Kind != c.want {
			t.Errorf("%s: judgment=%s ok=%v dec=%+v, want proceed/%s", c.name, j.Verdict, ok, dec, c.want)
		}
	}
	// Kein Verlauf: kein Repeat, Engine fällt auf Tier-0 (Strg+Y) zurück.
	s := storeWith(t)
	if _, _, ok := gate(t, s, "nochmal"); ok {
		t.Fatal("repeat without history reconstructed a decision")
	}
	// Wiederholter riskanter Klick bleibt bestätigungspflichtig.
	s = storeWith(t, conversation.Turn{Utterance: "Klick auf Löschen", Target: "Löschen"})
	_, dec, ok := gate(t, s, "nochmal")
	if !ok || !dec.Destructive {
		t.Fatalf("risky repeat not destructive: %+v ok=%v", dec, ok)
	}
	if j := Judge(FromDecision(dec)); j.Verdict != Confirm {
		t.Fatalf("risky repeat verdict = %s, want confirm", j.Verdict)
	}
}

// Eval: normale Befehle dürfen nicht blockiert werden (False Blocks),
// riskante müssen ins Confirm-Gate. Gezählt und geloggt.
func TestEvalNoFalseBlocks(t *testing.T) {
	s := storeWith(t,
		conversation.Turn{Utterance: "Öffne Outlook", App: "Outlook", Target: "Outlook"},
		conversation.Turn{Utterance: "Öffne Excel", App: "Excel", Target: "Excel"},
	)
	matchApp := func(name string) (string, bool) {
		for _, app := range []string{"chrome", "outlook", "excel"} {
			if strings.EqualFold(name, app) {
				return app, true
			}
		}
		return "", false
	}
	safe := []string{
		"öffne Chrome", "öffne Outlook", "such nach Kopfhörern",
		"such nach Löschkonzept für Daten", "such nach Jazz auf YouTube",
		"klick auf die Chatbox", "klick auf Einstellungen",
		"klick auf das Suchfeld", "scroll runter", "neuer tab",
		"speichern", "kopieren", "einfügen", "zurück", "neu laden",
		"öffne das Dokument über die Quartalszahlen im Ordner Berichte",
		"geh auf heise punkt de", "fenster wechseln", "vollbild",
		"such in Outlook nach Rechnung", "schreib Hallo Welt",
		"was ist das da", "klick hier", "weiter", "escape",
		"such nach dem Sender der E-Mail", "klick auf den Sender",
	}
	falseBlocks := 0
	for _, u := range safe {
		dec := router.RouteGerman(u, matchApp)
		sig := FromDecision(dec)
		if LooksLikeReference(u) {
			sig.Resolution = s.ResolveReference(u, "private", 2*time.Minute)
		}
		if j := Judge(sig); j.Verdict != Proceed {
			falseBlocks++
			t.Errorf("false block: %q -> router %s, verdict %s (%s)", u, dec.Kind, j.Verdict, j.Reason)
		}
	}
	risky := []string{
		"klick auf Löschen", "klick auf Senden", "abschicken",
		"fenster schließen", "klick auf Jetzt kaufen",
		"öffne den Papierkorb und dann lösche alle Dateien darin",
	}
	confirmed := 0
	for _, u := range risky {
		dec := router.RouteGerman(u, matchApp)
		if j := Judge(FromDecision(dec)); j.Verdict == Confirm {
			confirmed++
		} else {
			t.Errorf("risky not gated: %q -> router %s destructive=%v verdict %s", u, dec.Kind, dec.Destructive, j.Verdict)
		}
	}
	t.Logf("eval: safe %d/%d proceed (false blocks %d), risky %d/%d confirm",
		len(safe)-falseBlocks, len(safe), falseBlocks, confirmed, len(risky))
}
