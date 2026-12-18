package decision

import (
	"strings"
	"testing"
	"time"

	"github.com/klausarent/sturzflug/internal/conversation"
	"github.com/klausarent/sturzflug/internal/router"
)

// Ende-zu-Ende auf Logikebene, wie in der Engine verdrahtet:
// „schließ das“ bei Excel+Outlook -> Clarify + Pending setzen,
// Antwort „Excel“ -> verbundene Absicht „schließ Excel“ als
// ausführbare, bestätigungspflichtige Entscheidung statt App-Start.
func TestPendingClarificationEndToEnd(t *testing.T) {
	s := storeWith(t,
		conversation.Turn{Utterance: "Öffne Outlook", App: "Outlook", Target: "Outlook"},
		conversation.Turn{Utterance: "Öffne Excel", App: "Excel", Target: "Excel"},
	)
	if !LooksLikeReference("schließ das") {
		t.Fatal("schließ das not recognized as reference")
	}
	res := s.ResolveReference("schließ das", "private", 2*time.Minute)
	j := Judge(Signals{Resolution: res})
	if j.Verdict != Clarify {
		t.Fatalf("verdict = %s, want clarify", j.Verdict)
	}
	if len(res.Candidates) != 2 {
		t.Fatalf("candidates = %+v, want 2", res.Candidates)
	}
	s.SetPending(conversation.PendingClarification{
		Utterance: "schließ das", Question: j.Question,
		Candidates: res.Candidates, Scope: "private",
	})

	ans := s.AnswerPending("Excel", "private")
	if ans.Kind != conversation.AnswerResolved {
		t.Fatalf("answer kind = %v, want resolved", ans.Kind)
	}
	dec := ClarifiedDecision(ans)
	if dec.Kind == router.ActionOpenApp {
		t.Fatalf("answer opened the app instead of closing it: %+v", dec)
	}
	if dec.Kind != router.ActionNeedsPlan || dec.Text != "schließ Excel" {
		t.Fatalf("decision = %+v, want needs_plan %q", dec, "schließ Excel")
	}
	if !dec.Destructive {
		t.Fatal("closing must stay destructive (confirm gate)")
	}
	if j := Judge(FromDecision(dec)); j.Verdict != Confirm {
		t.Fatalf("clarified close verdict = %s, want confirm", j.Verdict)
	}
}

func TestClarifiedDecisionVerbs(t *testing.T) {
	cases := []struct {
		name   string
		intent string
		cand   conversation.Candidate
		want   router.ActionKind
	}{
		{"open app", "öffne das", conversation.Candidate{Name: "Excel", App: "Excel"}, router.ActionOpenApp},
		{"open url", "öffne das", conversation.Candidate{Name: "heise", URL: "https://www.heise.de"}, router.ActionOpenURL},
		{"click", "klick dort", conversation.Candidate{Name: "Einstellungen", Target: "Einstellungen"}, router.ActionClickTarget},
		{"search", "such dort", conversation.Candidate{Name: "Outlook", App: "Outlook", Query: "Rechnung"}, router.ActionInAppSearch},
		{"close", "schließ das", conversation.Candidate{Name: "Excel", App: "Excel"}, router.ActionNeedsPlan},
		{"unknown verb", "mach das weiter", conversation.Candidate{Name: "Excel", App: "Excel"}, router.ActionNeedsPlan},
	}
	for _, c := range cases {
		ans := conversation.Answer{
			Kind:              conversation.AnswerResolved,
			Pending:           conversation.PendingClarification{Utterance: c.intent, Question: "Meinst du " + c.cand.Name + "?"},
			Candidate:         c.cand,
			ResolvedUtterance: strings.Replace(c.intent, "das", c.cand.Name, 1),
		}
		if dec := ClarifiedDecision(ans); dec.Kind != c.want {
			t.Errorf("%s: kind = %s, want %s (%+v)", c.name, dec.Kind, c.want, dec)
		}
	}
	// Risky click target stays confirm-gated after clarification.
	ans := conversation.Answer{
		Kind:              conversation.AnswerResolved,
		Pending:           conversation.PendingClarification{Utterance: "klick dort", Question: "Meinst du Löschen oder Abbrechen?"},
		Candidate:         conversation.Candidate{Name: "Löschen", Target: "Löschen"},
		ResolvedUtterance: "klick Löschen",
	}
	dec := ClarifiedDecision(ans)
	if !dec.Destructive || Judge(FromDecision(dec)).Verdict != Confirm {
		t.Fatalf("risky clarified click not gated: %+v", dec)
	}
}
