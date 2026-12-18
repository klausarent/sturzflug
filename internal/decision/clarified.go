package decision

import (
	"regexp"
	"strings"

	"github.com/klausarent/sturzflug/internal/conversation"
	"github.com/klausarent/sturzflug/internal/router"
)

var (
	// No \b around umlaut verbs: Go regexp word boundaries are
	// ASCII-only, so \böffne\b and \bschließ\b would never match.
	reIntentClose  = regexp.MustCompile(`(?i)(schließ|schliesse|schließen|schliessen|mach.*\bzu\b|beende|beenden)`)
	reIntentOpen   = regexp.MustCompile(`(?i)(öffne|öffnen|oeffne|starte|starten|zeig|zeige|wechsel|wechsle|geh|gehe)`)
	reIntentClick  = regexp.MustCompile(`(?i)(klick|klicke|drück|drücke|tipp|tippe)`)
	reIntentSearch = regexp.MustCompile(`(?i)(such|suche|suchen)`)
)

// ClarifiedDecision turns a resolved pending clarification into an
// executable Tier-0 decision: original intent plus picked candidate.
// "schließ das" + Excel becomes a planned, destructive "schließ
// Excel" (the planner focuses the right window first; the confirm
// gate still applies), "öffne das" + Excel opens the app directly,
// "klick dort" + Einstellungen clicks the target. Anything without a
// recognized verb goes to the planner as the resolved sentence, so
// the intent is never dropped and never re-asked from scratch.
func ClarifiedDecision(ans conversation.Answer) router.Decision {
	cand := ans.Candidate
	intent := ans.Pending.Utterance
	resolved := ans.ResolvedUtterance
	if resolved == "" {
		resolved = intent
	}
	reason := "Rückfrage beantwortet: " + ans.Pending.Question + " -> " + cand.Name

	switch {
	case reIntentClose.MatchString(intent):
		// Closing is destructive and window-bound: plan it (focus
		// the candidate first) and let the confirm gate judge it.
		return router.Decision{
			Kind: router.ActionNeedsPlan, Text: resolved,
			Destructive: true, Reason: reason,
		}
	case reIntentOpen.MatchString(intent) && cand.App != "":
		return router.Decision{
			Kind: router.ActionOpenApp, AppName: cand.App, Reason: reason,
		}
	case reIntentOpen.MatchString(intent) && cand.URL != "":
		return router.Decision{
			Kind: router.ActionOpenURL, URL: cand.URL,
			SearchQuery: cand.Query, Reason: reason,
		}
	case reIntentClick.MatchString(intent) && cand.Name != "":
		return router.Decision{
			Kind: router.ActionClickTarget, ClickButton: "left",
			VisualTarget: cand.Name,
			Destructive:  RiskyLabel(cand.Name) || RiskyLabel(intent),
			Reason:       reason,
		}
	case reIntentSearch.MatchString(intent) && cand.App != "" && cand.Query != "":
		return router.Decision{
			Kind: router.ActionInAppSearch, AppName: cand.App,
			SearchQuery: cand.Query, Reason: reason,
		}
	default:
		return router.Decision{
			Kind: router.ActionNeedsPlan, Text: resolved,
			Destructive: RiskyLabel(intent) || strings.Contains(strings.ToLower(intent), "lösch"),
			Reason:      reason,
		}
	}
}
