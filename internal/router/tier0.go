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
	ActionClickAt     ActionKind = "click_at"     // Direct click at current cursor ("klick hier")
	ActionClickTarget ActionKind = "click_target" // Ground visual target via Win32/Clef-2
	ActionNeedsPlan   ActionKind = "needs_plan"   // Complex multi-step intent -> Planner
)

// Decision is the output of the deterministic German Tier-0 router.
type Decision struct {
	Kind            ActionKind
	AppName         string
	URL             string
	Text            string
	Keys            []string
	ScrollNotches   int
	ClickButton     string // "left", "right", "double"
	VisualTarget    string
	NeedsCursorHalo bool
	Destructive     bool
	Reason          string
}

var knownSites = map[string]string{
	"google":     "https://www.google.de",
	"youtube":    "https://www.youtube.com",
	"github":     "https://github.com",
	"wikipedia":  "https://de.wikipedia.org",
	"amazon":     "https://www.amazon.de",
	"heise":      "https://www.heise.de",
	"spiegel":    "https://www.spiegel.de",
	"tagesschau": "https://www.tagesschau.de",
	"gmail":      "https://mail.google.com",
	"linkedin":   "https://www.linkedin.com",
	"x":          "https://x.com",
	"twitter":    "https://x.com",
	"chatgpt":    "https://chatgpt.com",
	"claude":     "https://claude.ai",
	"deepl":      "https://www.deepl.com",
	"maps":       "https://maps.google.de",
	"google maps": "https://maps.google.de",
}

var (
	reDictate = regexp.MustCompile(`(?i)^(?:schreib(?:e)?|tipp(?:e)?|diktier(?:e)?|gib\s+ein)\s+(?:bitte\s+)?(.+)$`)
	reSearch  = regexp.MustCompile(`(?i)^(?:such(?:e)?|google|googeln|recherchier(?:e)?)\s+(?:(?:auf|bei|in)\s+(google|youtube|amazon|wikipedia|github)\s+)?(?:nach\s+)?(.+)$`)
	reSearch2 = regexp.MustCompile(`(?i)^(?:auf|bei|in)\s+(google|youtube|amazon|wikipedia|github)\s+(?:nach\s+)?(.+?)\s+suchen$`)
	reOpen    = regexp.MustCompile(`(?i)^(?:öffne|oeffne|starte|wechsel(?:e)?\s+zu|geh(?:e)?\s+(?:zu|auf)|zeig(?:e)?\s+(?:mir\s+)?|mach(?:e)?)\s+(.+?)(?:\s+auf)?$`)
	reClick   = regexp.MustCompile(`(?i)^(doppelklick(?:e)?|rechtsklick(?:e)?|klick(?:e)?|drück(?:e)?|tipp(?:e)?)\s+(?:bitte\s+)?(?:auf\s+|in\s+|ins\s+|an\s+)?(.+)$`)
	reDomain  = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+(?:/[^\s]*)?$`)
)

var destructiveHints = []string{
	"löschen", "loeschen", "entfernen", "formatieren", "deinstallieren",
	"senden", "absenden", "abschicken", "überweisen", "kaufen", "bestellen", "kündigen",
	"herunterfahren", "neu starten", "ausschalten",
}

// RouteGerman evaluates a German spoken transcript in < 1 ms without network calls.
// matchKnownApp is injected so router stays platform-independent for unit testing.
func RouteGerman(transcript string, matchKnownApp func(string) (string, bool)) Decision {
	raw := strings.TrimSpace(transcript)
	if raw == "" {
		return Decision{Kind: ActionNone, Reason: "leer"}
	}
	norm := normalizeGermanCommand(raw)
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

	// 2. Pure cursor clicks ("klick hier", "doppelklick hier", "rechtsklick da")
	if btn, ok := IsPureCursorClickDE(norm); ok {
		return Decision{Kind: ActionClickAt, ClickButton: btn, Reason: "Tier-0 Direktklick am Cursor"}
	}

	// 3. Common scroll & navigation / editing hotkeys
	if d, ok := matchScrollOrHotkeyDE(norm); ok {
		return d
	}

	// 4. Multi-step compound phrasing -> let the Planner decompose it
	if looksMultiStep(norm) {
		return Decision{
			Kind:            ActionNeedsPlan,
			Text:            raw,
			NeedsCursorHalo: ContainsDeicticDE(raw),
			Destructive:     hasDestructiveHint(norm),
			Reason:          "Mehrstufiger Befehl -> Planer",
		}
	}

	// 5. Dictation ("schreib Hallo Welt", "tipp ...", NOT "tipp auf ...")
	if m := reDictate.FindStringSubmatch(raw); len(m) == 2 {
		lowerRaw := strings.ToLower(strings.TrimSpace(raw))
		if !strings.HasPrefix(lowerRaw, "tipp auf ") && !strings.HasPrefix(lowerRaw, "tippe auf ") &&
			!strings.HasPrefix(lowerRaw, "tipp an ") && !strings.HasPrefix(lowerRaw, "tippe an ") {
			txt := strings.TrimSpace(m[1])
			txt = strings.TrimRight(txt, ".")
			if txt != "" {
				return Decision{Kind: ActionTypeText, Text: txt, Reason: "Tier-0 Diktat"}
			}
		}
	}

	// 6. Direct web search ("such auf YouTube nach ...", "google nach ...")
	if m := reSearch.FindStringSubmatch(norm); len(m) == 3 {
		engine := strings.ToLower(strings.TrimSpace(m[1]))
		query := strings.TrimSpace(m[2])
		if query != "" {
			return Decision{
				Kind:   ActionOpenURL,
				URL:    buildSearchURL(engine, query),
				Reason: fmt.Sprintf("Tier-0 Suche (%s)", defaultEngineName(engine)),
			}
		}
	}
	if m := reSearch2.FindStringSubmatch(norm); len(m) == 3 {
		engine := strings.ToLower(strings.TrimSpace(m[1]))
		query := strings.TrimSpace(m[2])
		if query != "" {
			return Decision{
				Kind:   ActionOpenURL,
				URL:    buildSearchURL(engine, query),
				Reason: fmt.Sprintf("Tier-0 Suche (%s)", defaultEngineName(engine)),
			}
		}
	}

	// 7. Open known Windows app or website / spoken German domain ("heise punkt de")
	if m := reOpen.FindStringSubmatch(norm); len(m) == 2 {
		target := cleanArticle(strings.TrimSpace(m[1]))
		if matchKnownApp != nil {
			if canonical, ok := matchKnownApp(target); ok {
				return Decision{Kind: ActionOpenApp, AppName: canonical, Reason: "Tier-0 App-Start/Fokus"}
			}
		}
		if u, ok := ResolveSpokenURL(target); ok {
			return Decision{Kind: ActionOpenURL, URL: u, Reason: "Tier-0 Webseite"}
		}
	}

	// Direct bare app or known site name? Only if explicitly matched with "öffne" above,
	// except exact spoken URLs like "heise punkt de".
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

	// 9. Fallback: treat short concise UI target phrases (e.g. "Chatbox", "Einstellungen", "Neuer Tab")
	// directly as visual click targets; longer sentences go to the Planner.
	words := strings.Fields(norm)
	if len(words) <= 4 {
		return Decision{
			Kind:            ActionClickTarget,
			ClickButton:     "left",
			VisualTarget:    cleanArticle(norm),
			NeedsCursorHalo: ContainsDeicticDE(raw),
			Destructive:     hasDestructiveHint(norm),
			Reason:          "Kurzes Klickziel -> Hybrid-Grounding",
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
	for _, h := range destructiveHints {
		if strings.Contains(norm, h) {
			return true
		}
	}
	return false
}

func cleanArticle(s string) string {
	lower := strings.ToLower(strings.TrimSpace(s))
	for _, pref := range []string{"die ", "der ", "das ", "den ", "dem ", "ein ", "eine ", "einen ", "meine ", "meinen ", "mein "} {
		if strings.HasPrefix(lower, pref) && len(s) > len(pref) {
			return strings.TrimSpace(s[len(pref):])
		}
	}
	return strings.TrimSpace(s)
}

func normalizeGermanCommand(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Trim(s, ".!?,;:\"'„“")
	// Collapse multiple whitespace
	return strings.Join(strings.Fields(s), " ")
}
