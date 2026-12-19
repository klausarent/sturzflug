package router

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// ActionKind classifies deterministic Tier-0 and planned desktop actions.
type ActionKind string

const (
	ActionNone        ActionKind = "none"
	ActionCancel      ActionKind = "cancel"
	ActionConfirm     ActionKind = "confirm"
	ActionUndo        ActionKind = "undo"
	ActionOpenApp     ActionKind = "open_app"
	ActionOpenURL     ActionKind = "open_url"
	ActionTypeText    ActionKind = "type_text"
	ActionHotkey      ActionKind = "hotkey"
	ActionScroll      ActionKind = "scroll"
	ActionClickAt     ActionKind = "click_at"      // Direct click at current cursor ("klick hier")
	ActionClickTarget ActionKind = "click_target"  // Ground visual target via Win32/Clef-2
	ActionInAppSearch ActionKind = "in_app_search" // Search inside the active or named desktop app
	ActionNeedsPlan   ActionKind = "needs_plan"    // Complex multi-step intent -> Planner
	ActionClarify     ActionKind = "clarify"       // Ambiguous reference -> ask Question (Text), execute nothing
)

// Decision is the output of the deterministic German Tier-0 router.
type Decision struct {
	Kind            ActionKind
	AppName         string
	URL             string
	SearchEngine    string
	SearchQuery     string
	Text            string
	Keys            []string
	ScrollNotches   int
	ClickButton     string // "left", "right", "double"
	VisualTarget    string
	NeedsCursorHalo bool
	Destructive     bool
	Confirmed       bool // user already confirmed this destructive action
	Reason          string
}

var knownSites = map[string]string{
	"google":      "https://www.google.de",
	"youtube":     "https://www.youtube.com",
	"github":      "https://github.com",
	"wikipedia":   "https://de.wikipedia.org",
	"amazon":      "https://www.amazon.de",
	"heise":       "https://www.heise.de",
	"spiegel":     "https://www.spiegel.de",
	"tagesschau":  "https://www.tagesschau.de",
	"gmail":       "https://mail.google.com",
	"linkedin":    "https://www.linkedin.com",
	"x":           "https://x.com",
	"twitter":     "https://x.com",
	"chatgpt":     "https://chatgpt.com",
	"claude":      "https://claude.ai",
	"deepl":       "https://www.deepl.com",
	"maps":        "https://maps.google.de",
	"google maps": "https://maps.google.de",
}

var (
	reDictate  = regexp.MustCompile(`(?i)^(?:schreib(?:e|en)?|tipp(?:e|en)?|diktier(?:e|en)?|gib\s+ein)\s*[:\-]?\s+(?:bitte\s+)?(.+)$`)
	reNoAction = regexp.MustCompile(`(?i)^(?:was|wo|wer|wie|warum|wozu|welch[a-z]*)\b|\b(?:nicht|kein(?:e|en|er|em|es)?|niemals|auf\s+keinen\s+fall)\b`)
	// Lautes Nachdenken / Aufgabe ohne Auftrag (Katalog I-01 bis I-04):
	// „Vielleicht sollte ich …“, „Ich muss noch …“, „Ich überlege …“
	// sind Gedanken, keine Befehle — der Planer darf daraus keine
	// Aktion machen. Enthält der Satz einen direkten Imperativ an
	// Luno („vielleicht öffne mal Chrome“), greift die Regel nicht.
	reMusing           = regexp.MustCompile(`(?i)^(?:vielleicht\s+(?:sollte|müsste|muesste|könnte|koennte|wäre|waere|ist|war)\s+(?:ich|man|wir)|ich\s+(?:überlege|ueberlege|denke|frage\s+mich|muss\s+noch|müsste|muesste|sollte|könnte|koennte|wollte\s+noch)|man\s+(?:müsste|muesste|sollte|könnte|koennte)|eigentlich\s+(?:sollte|müsste|muesste|wollte)\s+ich)\b`)
	reDirectImperative = regexp.MustCompile(`(?i)\b(?:öffne|oeffne|klick|schreib|mach\s+mal|starte|zeig\s+mir|such\s+mal)\b`)
	reInlineFix        = regexp.MustCompile(`(?i)^(.+?)\s*[,–—-]?\s+(?:nein|nee|ne)[,\s]+\s*(?:ich\s+meinte|meinte|lieber|stattdessen)\s+(.+)$`)
	reInAppSearchFront = regexp.MustCompile(`(?i)^(?:(?:in|innerhalb\s+von)\s+(.+?)|(hier|im\s+chat|auf\s+dieser\s+seite|in\s+dieser\s+app))\s+(?:(?:bitte|mal|jetzt|kurz|schnell)\s+)*such(?:e|en|t)?\s+(?:(?:bitte|mal|jetzt|kurz|schnell)\s+)*(?:nach\s+)?(.+)$`)
	reInAppSearchMid   = regexp.MustCompile(`(?i)^such(?:e|en|t)?\s+(?:(?:bitte|mal|jetzt|kurz|schnell)\s+)*(?:(?:in|innerhalb\s+von)\s+(.+?)|(hier|im\s+chat|auf\s+dieser\s+seite|in\s+dieser\s+app))\s+nach\s+(.+)$`)
	reSearch           = regexp.MustCompile(`(?i)^(?:such(?:e|en|t)?|google|googeln|recherchier(?:e|en)?)\s+(?:(?:bitte|mal|jetzt|kurz|schnell|einfach)\s+)*(?:(?:auf|bei|in)\s+(google|youtube|amazon|wikipedia|github)\s+)?(?:(?:bitte|mal|jetzt|kurz|schnell)\s+)*(?:nach\s+)?(.+)$`)
	reSearchEnd        = regexp.MustCompile(`(?i)^(.+?)\s+(?:auf|bei|in)\s+(google|youtube|amazon|wikipedia|github)$`)
	reSearch2          = regexp.MustCompile(`(?i)^(?:auf|bei|in)\s+(google|youtube|amazon|wikipedia|github)\s+(?:(?:bitte|mal|jetzt)\s+)*(?:nach\s+)?(.+?)\s+suchen$`)
	reSpelledTail      = regexp.MustCompile(`(?i)^(.*?)(?:,|\s+)?\b([a-zäöü](?:[\s-]+[a-zäöü]){2,11})$`)
	reOpen             = regexp.MustCompile(`(?i)^(?:öffne(?:n)?|oeffne(?:n)?|open|starte(?:n)?|navigier(?:e|en)?\s+(?:(?:bitte|mal|jetzt|kurz|schnell)\s+)*(?:zu|auf)|wechsel(?:e|n)?(?:\s+(?:bitte|mal|jetzt)\s+)?(?:\s+zu)?|geh(?:e|en|t)?\s+(?:(?:bitte|mal|jetzt|kurz|schnell)\s+)*(?:zu|auf)|zeig(?:e|en)?(?:\s+mir)?|mach(?:e|en)?|ruf(?:e|en)?)\s+(?:(?:bitte|mal|jetzt|kurz|schnell)\s+)*(.+?)(?:\s+auf)?$`)
	reOpenAfter        = regexp.MustCompile(`(?i)^(.+?)\s+(?:öffnen|oeffnen|starten|aufmachen)$`)
	reClick            = regexp.MustCompile(`(?i)^(doppelklick(?:e|en)?|rechtsklick(?:e|en)?|klick(?:e|en)?|drück(?:e|en)?|tipp(?:e|en)?)\s+(?:(?:bitte|mal|jetzt|kurz|schnell)\s+)*(?:auf\s+|in\s+|ins\s+|an\s+)?(.+)$`)
	reDomain           = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+(?:/[^\s]*)?$`)
	reForcedEng        = regexp.MustCompile(`(?i)\b(?:auf|bei|in)\s+(google|youtube|amazon|wikipedia|github)\b|^google\b`)
)

// knownDirectUITargets are unambiguous German UI names allowed even without an explicit "klick auf ..." verb.
var knownDirectUITargets = map[string]bool{
	"chatbox": true, "chat": true, "textfeld": true, "eingabefeld": true,
	"suchfeld": true, "suche": true, "suchleiste": true,
	"absenden": true, "senden": true, "einstellungen": true,
	"neuer chat": true, "neue unterhaltung": true,
	"erstes ergebnis": true, "erstes suchergebnis": true,
	"anmelden": true, "speichern": true, "minimieren": true, "maximieren": true,
}

// webApps are browser work apps searched in-app, never via google.de.
var webApps = map[string]bool{
	"whatsapp": true, "notion": true, "shopify": true, "hubspot": true,
	"google ads": true, "google analytics": true, "analytics": true,
	"search console": true, "google search console": true,
	"gmail": true, "slack": true, "linkedin": true,
}

var destructiveHints = []string{
	"löschen", "lösche", "loeschen", "loesche", "entfernen", "entferne",
	"formatieren", "formatiere", "deinstallieren",
	"senden", "sende", "absenden", "abschicken", "schick",
	"überweisen", "überweise", "kaufen", "kaufe", "bestellen", "bestelle",
	"kündigen", "kündige", "herunterfahren", "neu starten", "ausschalten",
}

// RouteGerman evaluates a German spoken transcript in < 1 ms without network calls.
// matchKnownApp is injected so router stays platform-independent for unit testing.
func RouteGerman(transcript string, matchKnownApp func(string) (string, bool)) Decision {
	raw := strings.TrimSpace(transcript)
	if raw == "" {
		return Decision{Kind: ActionNone, Reason: "leer"}
	}
	norm := stripTrailingFillers(stripLeadingFillers(normalizeGermanCommand(raw)))
	if norm == "" {
		return Decision{Kind: ActionNone, Reason: "leer"}
	}

	// 1. Immediate Cancel / Stop / Confirm / Undo
	switch norm {
	case "stopp", "stop", "halt", "abbrechen", "abbruch", "vergiss es", "lass es", "nicht machen", "nein":
		return Decision{Kind: ActionCancel, Reason: "Tier-0 Abbruch"}
	case "ja", "ja bitte", "genau", "bestätigen", "bestaetigen", "ausführen", "ausfuehren", "mach das", "okay", "ok":
		return Decision{Kind: ActionConfirm, Reason: "Tier-0 Bestätigung"}
	case "rückgängig", "rueckgaengig", "mach das rückgängig", "mach das rueckgaengig", "zurücknehmen", "undo":
		return Decision{Kind: ActionUndo, Keys: []string{"ctrl", "z"}, Reason: "Tier-0 Rückgängig"}
	}

	// 2. Dictation MUST run BEFORE negation and BEFORE multi-step splitting so
	// "schreib Hallo und dann bis morgen" and "schreib bitte nicht antworten" stay verbatim.
	if m := reDictate.FindStringSubmatch(raw); len(m) == 2 {
		lowerRaw := strings.ToLower(strings.TrimSpace(raw))
		if !strings.HasPrefix(lowerRaw, "tipp auf ") && !strings.HasPrefix(lowerRaw, "tippe auf ") &&
			!strings.HasPrefix(lowerRaw, "tipp an ") && !strings.HasPrefix(lowerRaw, "tippe an ") &&
			!strings.HasPrefix(lowerRaw, "tipp in ") && !strings.HasPrefix(lowerRaw, "tippe in ") {
			txt := strings.TrimSpace(m[1])
			if txt != "" {
				return Decision{Kind: ActionTypeText, Text: txt, Reason: "Tier-0 Diktat"}
			}
		}
	}

	// 3. Inline self-repair ("öffne Chrome, nein, ich meinte Outlook") BEFORE negation guard.
	if m := reInlineFix.FindStringSubmatch(strings.Trim(raw, ".!?,;:\"'„“")); len(m) == 3 {
		prior := RouteGerman(strings.Trim(m[1], ", -"), matchKnownApp)
		replacement := strings.TrimSpace(m[2])
		if replacement != "" && !reNoAction.MatchString(replacement) {
			if prior.Kind == ActionOpenApp {
				if matchKnownApp != nil {
					if app, ok := matchKnownApp(cleanArticle(strings.ToLower(replacement))); ok {
						return Decision{Kind: ActionOpenApp, AppName: app, Reason: "Inline-Korrektur -> App"}
					}
				}
				if u, ok := ResolveSpokenURL(cleanArticle(replacement)); ok {
					return Decision{Kind: ActionOpenURL, URL: u, Reason: "Inline-Korrektur -> Webseite"}
				}
			}
			if prior.Kind == ActionOpenURL {
				if u, ok := ResolveSpokenURL(cleanArticle(replacement)); ok {
					return Decision{Kind: ActionOpenURL, URL: u, Reason: "Inline-Korrektur -> Webseite"}
				}
			}
		}
		return Decision{Kind: ActionNone, Reason: "Inline-Korrektur unklar"}
	}

	// 4. Questions ("Was ist das da?") and Negations ("Klick nicht auf Senden", "ja nicht abschicken")
	// MUST NEVER trigger clicks, confirmations, or input.
	if reNoAction.MatchString(norm) {
		return Decision{Kind: ActionNone, Reason: "Frage oder Verneinung — keine Aktion"}
	}

	// 4b. Gedanken/Aufgaben ohne Auftrag (I-01 bis I-04) nie an den
	// Planer geben: Lautes Denken ist kein Befehl.
	if reMusing.MatchString(norm) && !reDirectImperative.MatchString(norm) {
		return Decision{Kind: ActionNone, Reason: "Gedanke/Aufgabe ohne Auftrag — keine Sofortaktion"}
	}

	// 5. Pure cursor clicks ("klick hier", "doppelklick hier", "rechtsklick da")
	if btn, ok := IsPureCursorClickDE(norm); ok {
		return Decision{Kind: ActionClickAt, ClickButton: btn, Reason: "Tier-0 Direktklick am Cursor"}
	}

	// 6. Common scroll & navigation / editing hotkeys
	if d, ok := matchScrollOrHotkeyDE(norm); ok {
		return d
	}

	// 7. Multi-step compound phrasing -> let the Planner decompose it (only if not split by engine clauses)
	if looksMultiStep(norm) {
		return Decision{
			Kind:            ActionNeedsPlan,
			Text:            raw,
			NeedsCursorHalo: ContainsDeicticDE(raw),
			Destructive:     hasDestructiveHint(norm),
			Reason:          "Mehrstufiger Befehl -> Planer",
		}
	}

	// 7b. Explicit In-App Search ("in Antigravity such nach Muse", "such innerhalb von Anti Gravity nach Muse, m u s e", "hier such nach ...")
	if dec, ok := matchInAppSearchDE(norm, matchKnownApp); ok {
		return dec
	}

	// 8. Direct web search ("such mal nach Jeff Drive", "such nach Jazz auf YouTube", "such auf YouTube nach ...", "google nach ...")
	if m := reSearch.FindStringSubmatch(norm); len(m) == 3 {
		engine := strings.ToLower(strings.TrimSpace(m[1]))
		rawQuery := strings.TrimSpace(m[2])
		// Never swallow "suche in <WebApp/App> nach ..." (e.g. "suche in WhatsApp nach ...", "suche in Notion nach ...")
		// as a literal Google search query! Hand it to the Screen-Aware Planner.
		if engine == "" {
			lowQ := strings.ToLower(rawQuery)
			if strings.HasPrefix(lowQ, "in ") || strings.HasPrefix(lowQ, "im ") || strings.HasPrefix(lowQ, "innerhalb von ") {
				return Decision{
					Kind:   ActionNeedsPlan,
					Text:   raw,
					Reason: "App-/WebApp-Suche -> Screen-Aware Planer",
				}
			}
		}
		query := cleanSearchQuery(rawQuery)
		if engine == "" {
			if em := reSearchEnd.FindStringSubmatch(query); len(em) == 3 {
				query = cleanSearchQuery(em[1])
				engine = strings.ToLower(strings.TrimSpace(em[2]))
			}
		}
		if query != "" {
			if engine == "" && strings.HasPrefix(norm, "google") {
				engine = "google"
			}
			return Decision{
				Kind:         ActionOpenURL,
				URL:          buildSearchURL(engine, query),
				SearchEngine: engine,
				SearchQuery:  query,
				Reason:       fmt.Sprintf("Tier-0 Suche (%s)", defaultEngineName(engine)),
			}
		}
	}
	if m := reSearch2.FindStringSubmatch(norm); len(m) == 3 {
		engine := strings.ToLower(strings.TrimSpace(m[1]))
		query := cleanSearchQuery(m[2])
		if query != "" {
			return Decision{
				Kind:         ActionOpenURL,
				URL:          buildSearchURL(engine, query),
				SearchEngine: engine,
				SearchQuery:  query,
				Reason:       fmt.Sprintf("Tier-0 Suche (%s)", defaultEngineName(engine)),
			}
		}
	}

	// 7. Open known Windows app or website / spoken German domain ("öffne Chrome", "öffnen Chrome", "Chrome öffnen", "geh auf heise punkt de")
	tryOpenTarget := func(rawTarget string) (Decision, bool) {
		target := cleanArticle(strings.TrimSpace(rawTarget))
		if target == "" {
			return Decision{}, false
		}
		if matchKnownApp != nil {
			if canonical, ok := matchKnownApp(target); ok {
				return Decision{Kind: ActionOpenApp, AppName: canonical, Reason: "Tier-0 App-Start/Fokus"}, true
			}
		}
		if u, ok := ResolveSpokenURL(target); ok {
			return Decision{Kind: ActionOpenURL, URL: u, Reason: "Tier-0 Webseite"}, true
		}
		return Decision{}, false
	}

	if m := reOpen.FindStringSubmatch(norm); len(m) == 2 {
		if d, ok := tryOpenTarget(m[1]); ok {
			return d
		}
		// Navigation phrasing ("navigiere zu X", "geh zu X", "geht zu X", "geh jetzt zu X") with unknown target -> Planner
		if strings.HasPrefix(norm, "navigier") || strings.HasPrefix(norm, "geh ") ||
			strings.HasPrefix(norm, "gehe ") || strings.HasPrefix(norm, "geht ") {
			return Decision{
				Kind:   ActionNeedsPlan,
				Text:   raw,
				Reason: "Web-Navigation -> Planer",
			}
		}
	}
	if m := reOpenAfter.FindStringSubmatch(norm); len(m) == 2 {
		if d, ok := tryOpenTarget(m[1]); ok {
			return d
		}
	}
	// Bare known app name (e.g. just "Chrome", "Outlook", "Antigravity")
	if matchKnownApp != nil {
		if canonical, ok := matchKnownApp(cleanArticle(norm)); ok {
			return Decision{Kind: ActionOpenApp, AppName: canonical, Reason: "Tier-0 App-Fokus"}
		}
	}

	// Exact spoken URLs like "heise punkt de".
	if strings.Contains(norm, " punkt ") {
		if u, ok := ResolveSpokenURL(norm); ok {
			return Decision{Kind: ActionOpenURL, URL: u, Reason: "Tier-0 Gesprochene Domain"}
		}
	}

	// 8. Explicit click target ("klick auf die Chatbox", "doppelklick auf Einstellungen", "rechtsklick auf Datei")
	trimmedRaw := strings.Trim(raw, ".!?,;:\"'„“")
	if m := reClick.FindStringSubmatch(trimmedRaw); len(m) == 3 {
		verb := strings.ToLower(m[1])
		target := strings.TrimSpace(m[2])
		btn := "left"
		if strings.HasPrefix(verb, "doppel") {
			btn = "double"
		} else if strings.HasPrefix(verb, "rechts") {
			btn = "right"
		}
		if target != "" {
			return Decision{
				Kind:            ActionClickTarget,
				ClickButton:     btn,
				VisualTarget:    cleanArticle(target),
				NeedsCursorHalo: ContainsDeicticDE(raw),
				Destructive:     hasDestructiveHint(norm),
				Reason:          "Direktes visuelles Klickziel",
			}
		}
	}

	// 9. Allow unambiguous known German UI targets ("Chatbox", "Einstellungen", "Suchfeld") directly.
	// Require an explicit action verb (rule 8) or known target — NEVER treat bare "da" in free speech as a click!
	cleanedNorm := cleanArticle(norm)
	if knownDirectUITargets[cleanedNorm] {
		return Decision{
			Kind:            ActionClickTarget,
			ClickButton:     "left",
			VisualTarget:    cleanArticle(trimmedRaw),
			NeedsCursorHalo: ContainsDeicticDE(raw),
			Destructive:     hasDestructiveHint(norm),
			Reason:          "Bekanntes Klickziel -> Hybrid-Grounding",
		}
	}

	words := strings.Fields(norm)
	if len(words) <= 3 && !(len(words) >= 2 && startsWithActionVerb(words[0])) {
		return Decision{
			Kind:   ActionNone,
			Reason: fmt.Sprintf("nicht als Befehl erkannt: %q (sag z. B. \"öffne Chrome\" oder \"klick auf ...\")", raw),
		}
	}

	return Decision{
		Kind:            ActionNeedsPlan,
		Text:            raw,
		NeedsCursorHalo: ContainsDeicticDE(raw),
		Destructive:     hasDestructiveHint(norm),
		Reason:          "Freier Befehl -> Planer",
	}
}

func matchScrollOrHotkeyDE(norm string) (Decision, bool) {
	switch norm {
	case "scroll runter", "runterscrollen", "runter scrollen", "nach unten scrollen", "weiter runter", "seite runter":
		return Decision{Kind: ActionScroll, ScrollNotches: -5, Reason: "Tier-0 Scroll runter"}, true
	case "weit runter", "ganz runter", "viel weiter runter":
		return Decision{Kind: ActionScroll, ScrollNotches: -12, Reason: "Tier-0 Weit runter"}, true
	case "scroll hoch", "hochscrollen", "hoch scrollen", "nach oben scrollen", "weiter hoch", "seite hoch":
		return Decision{Kind: ActionScroll, ScrollNotches: 5, Reason: "Tier-0 Scroll hoch"}, true
	case "weit hoch", "ganz hoch", "viel weiter hoch":
		return Decision{Kind: ActionScroll, ScrollNotches: 12, Reason: "Tier-0 Weit hoch"}, true
	case "neuer tab", "neuen tab", "neuen tab öffnen", "tab öffnen":
		return Decision{Kind: ActionHotkey, Keys: []string{"ctrl", "t"}, Reason: "Tier-0 Neuer Tab"}, true
	case "tab schließen", "tab schliessen", "tab zu", "diesen tab schließen":
		return Decision{Kind: ActionHotkey, Keys: []string{"ctrl", "w"}, Reason: "Tier-0 Tab schließen"}, true
	case "nächster tab", "naechster tab", "tab wechseln", "ein tab weiter", "tab weiter":
		return Decision{Kind: ActionHotkey, Keys: []string{"ctrl", "tab"}, Reason: "Tier-0 Nächster Tab"}, true
	case "vorheriger tab", "letzter tab", "ein tab zurück", "tab zurück":
		return Decision{Kind: ActionHotkey, Keys: []string{"ctrl", "shift", "tab"}, Reason: "Tier-0 Vorheriger Tab"}, true
	case "tab wiederherstellen", "geschlossenen tab öffnen":
		return Decision{Kind: ActionHotkey, Keys: []string{"ctrl", "shift", "t"}, Reason: "Tier-0 Tab wiederherstellen"}, true
	case "zurück", "zurueck", "seite zurück", "eine seite zurück":
		return Decision{Kind: ActionHotkey, Keys: []string{"alt", "left"}, Reason: "Tier-0 Zurück"}, true
	case "vorwärts", "vorwaerts", "seite vor", "weiter":
		return Decision{Kind: ActionHotkey, Keys: []string{"alt", "right"}, Reason: "Tier-0 Vorwärts"}, true
	case "neu laden", "aktualisieren", "seite neu laden", "refresh":
		return Decision{Kind: ActionHotkey, Keys: []string{"f5"}, Reason: "Tier-0 Neu laden"}, true
	case "adressleiste", "url eingeben", "adresszeile":
		return Decision{Kind: ActionHotkey, Keys: []string{"ctrl", "l"}, Reason: "Tier-0 Adressleiste"}, true
	case "kopieren", "kopier das":
		return Decision{Kind: ActionHotkey, Keys: []string{"ctrl", "c"}, Reason: "Tier-0 Kopieren"}, true
	case "einfügen", "einfuegen", "füg das ein":
		return Decision{Kind: ActionHotkey, Keys: []string{"ctrl", "v"}, Reason: "Tier-0 Einfügen"}, true
	case "ausschneiden":
		return Decision{Kind: ActionHotkey, Keys: []string{"ctrl", "x"}, Reason: "Tier-0 Ausschneiden"}, true
	case "alles markieren", "alles auswählen":
		return Decision{Kind: ActionHotkey, Keys: []string{"ctrl", "a"}, Reason: "Tier-0 Alles markieren"}, true
	case "speichern", "sichern":
		return Decision{Kind: ActionHotkey, Keys: []string{"ctrl", "s"}, Reason: "Tier-0 Speichern"}, true
	case "wiederholen", "nochmal":
		return Decision{Kind: ActionHotkey, Keys: []string{"ctrl", "y"}, Reason: "Tier-0 Wiederholen"}, true
	case "enter", "eingabe", "eingabetaste":
		return Decision{Kind: ActionHotkey, Keys: []string{"enter"}, Reason: "Tier-0 Enter"}, true
	case "abschicken":
		return Decision{Kind: ActionHotkey, Keys: []string{"enter"}, Destructive: true, Reason: "Tier-0 Abschicken"}, true
	case "escape", "esc", "schließen", "schliessen":
		return Decision{Kind: ActionHotkey, Keys: []string{"esc"}, Reason: "Tier-0 Escape"}, true
	case "fenster schließen", "fenster schliessen", "app schließen", "programm schließen":
		return Decision{Kind: ActionHotkey, Keys: []string{"alt", "f4"}, Destructive: true, Reason: "Tier-0 Fenster schließen"}, true
	case "nächstes fenster", "fenster wechseln":
		return Decision{Kind: ActionHotkey, Keys: []string{"alt", "tab"}, Reason: "Tier-0 Fenster wechseln"}, true
	case "vollbild":
		return Decision{Kind: ActionHotkey, Keys: []string{"f11"}, Reason: "Tier-0 Vollbild"}, true
	case "suchen auf seite", "auf seite suchen", "text suchen":
		return Decision{Kind: ActionHotkey, Keys: []string{"ctrl", "f"}, Reason: "Tier-0 Seitensuche"}, true
	}
	return Decision{}, false
}

// ResolveSpokenURL resolves known site names or spoken German domains ("heise punkt de") to https:// URLs.
func ResolveSpokenURL(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.Trim(s, ".!?,;:\"'")
	if s == "" {
		return "", false
	}
	if u, ok := knownSites[s]; ok {
		return u, true
	}
	// Replace German spoken "punkt" / "dot" / "slash"
	s = strings.ReplaceAll(s, " punkt ", ".")
	s = strings.ReplaceAll(s, " dot ", ".")
	s = strings.ReplaceAll(s, " schrägstrich ", "/")
	s = strings.ReplaceAll(s, " slash ", "/")
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimPrefix(s, "https://")
	s = strings.ReplaceAll(s, " ", "")

	if reDomain.MatchString(s) {
		return "https://" + s, true
	}
	return "", false
}

func buildSearchURL(engine, query string) string {
	q := url.QueryEscape(query)
	switch engine {
	case "youtube":
		return "https://www.youtube.com/results?search_query=" + q
	case "amazon":
		return "https://www.amazon.de/s?k=" + q
	case "wikipedia":
		return "https://de.wikipedia.org/w/index.php?search=" + q
	case "github":
		return "https://github.com/search?q=" + q
	default:
		return "https://www.google.de/search?q=" + q
	}
}

func defaultEngineName(engine string) string {
	if engine == "" {
		return "Google"
	}
	return strings.ToUpper(engine[:1]) + engine[1:]
}

func looksMultiStep(norm string) bool {
	if strings.Contains(norm, " und dann ") || strings.Contains(norm, " danach ") || strings.Contains(norm, " anschließend ") {
		return true
	}
	// "öffne X und such/klick/schreib Y"
	if strings.Contains(norm, " und ") {
		for _, v := range []string{" und klick", " und such", " und schreib", " und tipp", " und öffne", " und geh", " und drück"} {
			if strings.Contains(norm, v) {
				return true
			}
		}
	}
	return false
}

func hasDestructiveHint(norm string) bool {
	// Wortgenau statt Teilstring, damit „Sender“ nicht als „sende“ zählt.
	fields := strings.Fields(norm)
	for _, h := range destructiveHints {
		if strings.Contains(h, " ") {
			if strings.Contains(norm, h) {
				return true
			}
			continue
		}
		for _, f := range fields {
			if strings.Trim(f, ".!?,;:\"'„“") == h {
				return true
			}
		}
	}
	return false
}

func cleanArticle(s string) string {
	lower := strings.ToLower(strings.TrimSpace(s))
	for _, pref := range []string{"die ", "der ", "das ", "den ", "dem ", "ein ", "eine ", "einen ", "einem ", "'n ", "n ", "ne ", "nen ", "meine ", "meinen ", "mein "} {
		if strings.HasPrefix(lower, pref) && len(s) > len(pref) {
			return strings.TrimSpace(s[len(pref):])
		}
	}
	return strings.TrimSpace(s)
}

func matchInAppSearchDE(norm string, matchKnownApp func(string) (string, bool)) (Decision, bool) {
	resolveScope := func(appCandidate, localScope, rawQuery string) (Decision, bool) {
		query := cleanSearchQuery(rawQuery)
		if query == "" {
			return Decision{}, false
		}
		if localScope != "" {
			return Decision{
				Kind:        ActionInAppSearch,
				SearchQuery: query,
				Reason:      "Tier-0 App-Suche (aktives Fenster)",
			}, true
		}
		cleanedApp := cleanArticle(strings.TrimSpace(appCandidate))
		// Do not hijack web search engines like "in YouTube" / "in Google" / "in Amazon".
		// But "in Google Ads/Analytics/Search Console" is a web app,
		// not the search engine: without this, reSearch swallows it
		// as a google.de query ("ads nach kampagnen").
		switch strings.ToLower(cleanedApp) {
		case "google", "youtube", "amazon", "wikipedia", "github":
			return Decision{}, false
		}
		// Known browser work apps are searched inside the app even
		// though they are not Windows apps MatchKnownApp can launch.
		if webApps[strings.ToLower(cleanedApp)] {
			// Screen-aware planner, not Tier-0: it sees the live
			// UIA tree and clicks the app's own search box. The
			// point here is only to never fall through to google.de.
			return Decision{
				Kind:   ActionNeedsPlan,
				Text:   fmt.Sprintf("suche in %s nach %s", cleanedApp, query),
				Reason: "WebApp-Suche -> Screen-Aware Planer (" + cleanedApp + ")",
			}, true
		}
		if matchKnownApp != nil {
			if canonical, ok := matchKnownApp(cleanedApp); ok {
				return Decision{
					Kind:        ActionInAppSearch,
					AppName:     canonical,
					SearchQuery: query,
					Reason:      "Tier-0 App-Suche (" + canonical + ")",
				}, true
			}
		}
		return Decision{}, false
	}
	if m := reInAppSearchFront.FindStringSubmatch(norm); len(m) == 4 {
		if dec, ok := resolveScope(m[1], m[2], m[3]); ok {
			return dec, true
		}
	}
	if m := reInAppSearchMid.FindStringSubmatch(norm); len(m) == 4 {
		if dec, ok := resolveScope(m[1], m[2], m[3]); ok {
			return dec, true
		}
	}
	return Decision{}, false
}

// cleanSearchQuery removes leading German articles and collapses spelled-out tails
// ("Muse, m u s e" -> "muse", "News, m u s e" -> "muse").
func cleanSearchQuery(raw string) string {
	q := strings.TrimSpace(strings.Trim(raw, ".!?,;:\"'„“"))
	q = collapseSpelledTail(q)
	q = cleanArticle(q)
	return strings.TrimSpace(q)
}

// collapseSpelledTail folds a trailing spelled-out clarification ("Muse, m u s e" or "News, m u s e")
// into the clean spelled word instead of searching for literal spaced letters.
func collapseSpelledTail(q string) string {
	m := reSpelledTail.FindStringSubmatch(strings.TrimSpace(q))
	if len(m) != 3 {
		return q
	}
	prefix := strings.TrimSpace(strings.TrimRight(m[1], ",;:- "))
	spelled := strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(m[2]))
	if len([]rune(spelled)) < 3 {
		return q
	}
	if prefix == "" {
		return spelled
	}
	fields := strings.Fields(prefix)
	if len(fields) == 0 {
		return spelled
	}
	// Replace the last word before the spelling clarification ("News, m u s e" -> "muse", "Muse, m u s e" -> "muse").
	fields[len(fields)-1] = spelled
	return strings.Join(fields, " ")
}

func stripLeadingFillers(norm string) string {
	if strings.HasPrefix(norm, "schreib") || strings.HasPrefix(norm, "diktier") || strings.HasPrefix(norm, "gib ein") {
		return norm
	}
	changed := true
	for changed {
		changed = false
		for _, pref := range []string{"jetzt ", "bitte ", "mal ", "und jetzt ", "dann ", "bitte mal "} {
			if strings.HasPrefix(norm, pref) && len(norm) > len(pref)+2 {
				norm = strings.TrimSpace(strings.TrimPrefix(norm, pref))
				changed = true
			}
		}
	}
	return norm
}

func startsWithActionVerb(word string) bool {
	for _, p := range []string{"öffn", "oeffn", "open", "mach", "schreib", "klick", "such", "zeig", "geh", "wechsel", "wechsl", "schließ", "schliess", "find", "start"} {
		if strings.HasPrefix(word, p) {
			return true
		}
	}
	return false
}

func normalizeGermanCommand(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Trim(s, ".!?,;:\"'„“")
	// Collapse multiple whitespace
	return strings.Join(strings.Fields(s), " ")
}

func stripTrailingFillers(norm string) string {
	// Never strip fillers from explicit dictation ("schreib bitte Hallo")
	if strings.HasPrefix(norm, "schreib") || strings.HasPrefix(norm, "diktier") || strings.HasPrefix(norm, "gib ein") {
		return norm
	}
	changed := true
	for changed {
		changed = false
		for _, suffix := range []string{" bitte", " sofort", " mal", " jetzt", " schnell", " gerade", " danke"} {
			if strings.HasSuffix(norm, suffix) && len(norm) > len(suffix)+2 {
				norm = strings.TrimSpace(strings.TrimSuffix(norm, suffix))
				changed = true
			}
		}
	}
	return norm
}
