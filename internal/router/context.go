package router

import (
	"regexp"
	"strings"
)

// Correction represents a parsed German self-correction referencing the previous action.
type Correction struct {
	IsCorrection bool
	Replacement  string // e.g. "JEV drive", "Outlook", "Hallo Klaus"
	SwitchEngine string // e.g. "youtube" when user says "lieber auf YouTube" or "Nein, auf YouTube nach Jazz"
}

var (
	// Strict full-utterance engine change: requires correction cue so "Auf YouTube ist viel los" NEVER matches!
	reSwitchEngine = regexp.MustCompile(`(?i)^(?:nee|ne|nein|doch|lieber|stattdessen)[,\s]+(?:lieber\s+)?(?:auf|bei|in)\s+(google|youtube|amazon|wikipedia|github)(?:\s+nach\s+(.+))?$`)
	reNotBut       = regexp.MustCompile(`(?i)^(?:nee|ne|nein)?\s*,?\s*nicht\s+.+?\s*,?\s*sondern\s+(.+)$`)
	reCorrection   = regexp.MustCompile(`(?i)^(?:nee|ne|nein|doch|falsch|korrektur|ich\s+meinte|meinte|eher|lieber|stattdessen)\b[\s,.:;-]*(?:ich\s+meinte\s+|meinte\s+|lieber\s+|doch\s+|eigentlich\s+)?(.+)$`)
	reSearchVerb   = regexp.MustCompile(`(?i)^(?:jetzt\s+|bitte\s+|mal\s+)*such(?:e|en|t)?\s+`)
)

// ParseCorrectionDE detects natural German corrections like "Nee JEV drive", "Ich meinte Outlook",
// "Nicht Jeff sondern Jevdrive", "Lieber auf YouTube", or "Nein, auf YouTube nach Jazz".
func ParseCorrectionDE(transcript string) Correction {
	raw := strings.TrimSpace(transcript)
	raw = strings.TrimRight(raw, ".!?,;:")
	if raw == "" {
		return Correction{}
	}

	if m := reSwitchEngine.FindStringSubmatch(raw); len(m) == 3 {
		return Correction{
			IsCorrection: true,
			SwitchEngine: strings.ToLower(strings.TrimSpace(m[1])),
			Replacement:  strings.TrimSpace(m[2]),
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
		low := strings.ToLower(rep)
		if rep != "" && low != "danke" && low != "egal" && low != "lass es" && low != "vergiss es" &&
			!reNoAction.MatchString(low) {
			return Correction{IsCorrection: true, Replacement: rep}
		}
	}
	return Correction{}
}

// LastActionContext captures the previous confirmed action so corrections and follow-up searches work cleanly.
type LastActionContext struct {
	Utterance    string
	Kind         ActionKind
	AppName      string
	URL          string
	SearchEngine string
	SearchQuery  string
	TypedText    string
	VisualTarget string
	WindowHWND   uintptr
}

// ResolveCorrection applies a German correction ("Nee JEV drive", "Lieber auf YouTube", "Nein, auf YouTube nach Jazz",
// "Ich meinte Outlook") against the previous confirmed action context in < 1 ms.
func ResolveCorrection(corr Correction, prev LastActionContext, matchKnownApp func(string) (string, bool)) (Decision, bool) {
	if !corr.IsCorrection {
		return Decision{}, false
	}

	// 1. Engine switch (optionally with new query too: "Nein, auf YouTube nach Jazz" or "Lieber auf YouTube")
	if corr.SwitchEngine != "" {
		if rep := strings.TrimSpace(corr.Replacement); rep != "" {
			d := RouteGerman("such auf "+corr.SwitchEngine+" nach "+rep, matchKnownApp)
			d.Reason = "Korrektur -> Suche auf " + defaultEngineName(corr.SwitchEngine)
			return d, true
		}
		if prev.SearchQuery != "" {
			return Decision{
				Kind:         ActionOpenURL,
				URL:          buildSearchURL(corr.SwitchEngine, prev.SearchQuery),
				SearchEngine: corr.SwitchEngine,
				SearchQuery:  prev.SearchQuery,
				Reason:       "Korrektur -> Suche auf " + defaultEngineName(corr.SwitchEngine),
			}, true
		}
		return Decision{}, false
	}

	rep := collapseSpelledTail(strings.TrimSpace(corr.Replacement))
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

	case ActionInAppSearch:
		q := cleanSearchQuery(rep)
		if q != "" {
			return Decision{
				Kind:        ActionInAppSearch,
				AppName:     prev.AppName,
				SearchQuery: q,
				Reason:      "Korrektur -> App-Suche",
			}, true
		}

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

// ApplySearchScope rewrites an unqualified search ("Such mal nach Kopfhörern") to stay on the
// recently visited/searched site (e.g. Amazon, YouTube, GitHub, Wikipedia) when within scope TTL.
func ApplySearchScope(utterance string, d Decision, prev LastActionContext) Decision {
	if d.Kind != ActionOpenURL || d.SearchQuery == "" || d.SearchEngine != "" {
		return d
	}
	norm := normalizeGermanCommand(utterance)
	if !reSearchVerb.MatchString(norm) || reForcedEng.MatchString(norm) {
		return d
	}
	scope := prev.SearchEngine
	if scope == "" && prev.URL != "" {
		for _, name := range []string{"amazon", "youtube", "github", "wikipedia"} {
			if u, ok := ResolveSpokenURL(name); ok && prev.URL == u {
				scope = name
				break
			}
		}
	}
	if scope == "" || scope == "google" {
		return d
	}
	d.SearchEngine = scope
	d.URL = buildSearchURL(scope, d.SearchQuery)
	d.Reason = "Kontext-Suche (" + defaultEngineName(scope) + ")"
	return d
}
