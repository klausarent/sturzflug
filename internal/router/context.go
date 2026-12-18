package router

import (
	"regexp"
	"strings"
)

// Correction represents a parsed German self-correction referencing the previous action.
type Correction struct {
	IsCorrection  bool
	Replacement   string // e.g. "JEV drive", "Outlook", "Hallo Klaus"
	SwitchEngine  string // e.g. "youtube" when user says "lieber auf YouTube"
}

var (
	reSwitchEngine = regexp.MustCompile(`(?i)^(?:nee|ne|nein|doch|lieber|stattdessen|nein\s+lieber|nee\s+lieber)?\s*,?\s*(?:auf|bei|in)\s+(google|youtube|amazon|wikipedia|github)\b`)
	reNotBut       = regexp.MustCompile(`(?i)^(?:nee|ne|nein)?\s*,?\s*nicht\s+.+?\s*,?\s*sondern\s+(.+)$`)
	reCorrection   = regexp.MustCompile(`(?i)^(?:nee|ne|nein|doch|falsch|korrektur|ich\s+meinte|meinte|eher|lieber|stattdessen)\b[\s,.:;-]*(?:ich\s+meinte\s+|meinte\s+|lieber\s+|doch\s+|eigentlich\s+)?(.+)$`)
)

// ParseCorrectionDE detects natural German corrections like "Nee JEV drive", "Ich meinte Outlook",
// "Nicht Jeff sondern Jevdrive", or "Lieber auf YouTube".
func ParseCorrectionDE(transcript string) Correction {
	raw := strings.TrimSpace(transcript)
	raw = strings.TrimRight(raw, ".!?,;:")
	if raw == "" {
		return Correction{}
	}

	if m := reSwitchEngine.FindStringSubmatch(raw); len(m) == 2 {
		return Correction{
			IsCorrection: true,
			SwitchEngine: strings.ToLower(strings.TrimSpace(m[1])),
		}
	}
	if m := reNotBut.FindStringSubmatch(raw); len(m) == 2 {
		rep := strings.TrimSpace(m[1])
		if rep != "" {
			return Correction{IsCorrection: true, Replacement: rep}
		}
	}
	if m := reCorrection.FindStringSubmatch(raw); len(m) == 2 {
		rep := strings.TrimSpace(m[1])
		// Avoid stealing pure cancel words like "nein danke"
		low := strings.ToLower(rep)
		if rep != "" && low != "danke" && low != "egal" && low != "lass es" && low != "vergiss es" {
			return Correction{IsCorrection: true, Replacement: rep}
		}
	}
	return Correction{}
}

// LastActionContext captures the previous executed turn so corrections & follow-ups work seamlessly.
type LastActionContext struct {
	Utterance    string
	Kind         ActionKind
	AppName      string
	URL          string
	SearchEngine string
	SearchQuery  string
	TypedText    string
	VisualTarget string
}

// ResolveCorrection applies a German correction ("Nee JEV drive", "Lieber auf YouTube", "Ich meinte Outlook")
// against the previous action context in < 1 ms.
func ResolveCorrection(corr Correction, prev LastActionContext, matchKnownApp func(string) (string, bool)) (Decision, bool) {
	if !corr.IsCorrection {
		return Decision{}, false
	}

	// 1. Engine switch on a previous search ("Such nach X" -> "Lieber auf YouTube")
	if corr.SwitchEngine != "" && prev.SearchQuery != "" {
		return Decision{
			Kind:         ActionOpenURL,
			URL:          buildSearchURL(corr.SwitchEngine, prev.SearchQuery),
			SearchEngine: corr.SwitchEngine,
			SearchQuery:  prev.SearchQuery,
			Reason:       "Korrektur -> gleiche Suche auf " + defaultEngineName(corr.SwitchEngine),
		}, true
	}

	rep := strings.TrimSpace(corr.Replacement)
	if rep == "" {
		return Decision{}, false
	}

	// 2. If the correction itself is already a complete command ("Nee, öffne Outlook"), route it directly.
	direct := RouteGerman(rep, matchKnownApp)
	if direct.Kind != ActionNone && direct.Kind != ActionNeedsPlan && direct.Kind != ActionClickTarget {
		direct.Reason = "Korrektur -> " + direct.Reason
		return direct, true
	}

	// 3. Apply replacement to the previous action's slot!
	switch prev.Kind {
	case ActionOpenURL:
		if prev.SearchQuery != "" {
			eng := prev.SearchEngine
			return Decision{
				Kind:         ActionOpenURL,
				URL:          buildSearchURL(eng, rep),
				SearchEngine: eng,
				SearchQuery:  rep,
				Reason:       "Korrektur -> neue Suche (" + defaultEngineName(eng) + ")",
			}, true
		}
		if u, ok := ResolveSpokenURL(rep); ok {
			return Decision{Kind: ActionOpenURL, URL: u, Reason: "Korrektur -> neue Webseite"}, true
		}
		if matchKnownApp != nil {
			if app, ok := matchKnownApp(cleanArticle(strings.ToLower(rep))); ok {
				return Decision{Kind: ActionOpenApp, AppName: app, Reason: "Korrektur -> andere App"}, true
			}
		}

	case ActionOpenApp:
		if matchKnownApp != nil {
			if app, ok := matchKnownApp(cleanArticle(strings.ToLower(rep))); ok {
				return Decision{Kind: ActionOpenApp, AppName: app, Reason: "Korrektur -> andere App"}, true
			}
		}
		if u, ok := ResolveSpokenURL(rep); ok {
			return Decision{Kind: ActionOpenURL, URL: u, Reason: "Korrektur -> Webseite"}, true
		}

	case ActionTypeText:
		return Decision{
			Kind:   ActionTypeText,
			Text:   rep,
			Reason: "Korrektur -> Text ersetzen",
		}, true

	case ActionClickTarget:
		return Decision{
			Kind:         ActionClickTarget,
			ClickButton:  "left",
			VisualTarget: cleanArticle(rep),
			Reason:       "Korrektur -> anderes Klickziel",
		}, true
	}

	return Decision{}, false
}
