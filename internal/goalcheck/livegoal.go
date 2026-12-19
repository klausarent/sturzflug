package goalcheck

import (
	"net/url"
	"strings"
)

// Zielableitung für den Gemini-Live-Pfad (eigene Tool-Schleife in
// engine/live_gemini.go). Bisher meldete dort jedes Tool sein eigenes
// ok:true — open_url sogar ganz ohne Prüfung, ob überhaupt ein
// Browser nach vorne kam. LiveGoal leitet aus einem Tool-Aufruf das
// deterministisch prüfbare Ziel ab, damit das Tool-Ergebnis ein
// ehrliches Verdikt trägt statt nur der Modell-Einschätzung.
//
// Hart (hard=true) ist nur open_app auf eine bekannte App: Steht
// nachweislich ein anderer Prozess im Vordergrund, darf das Ergebnis
// kein Erfolg sein — auch dann nicht, wenn der Fenstertitel zur App
// passt (Chrome-Tab „Excel-Vorlagen“ ist nicht Excel).
// Weich sind open_url und type_text: Seiten-Titel und Feldwerte sind
// über UIA nicht zuverlässig sichtbar, ein Nicht-Treffer wird deshalb
// als Warnung gemeldet, blockiert aber nicht.
//
// Für click_id/click_target/hotkey/scroll gibt es bewusst kein
// abgeleitetes Ziel: Ob ein Klick „das Ziel erreicht“ hat, ist ohne
// Kenntnis der Absicht nicht deterministisch prüfbar (Element weg
// kann Erfolg oder Seitenwechsel sein). Dort bleibt es bei
// screen_changed + frischem Snapshot als Evidenz.
func LiveGoal(tool string, args map[string]any, appProcesses func(app string) []string) (goal Goal, hard bool, ok bool) {
	switch tool {
	case "open_app":
		app := argString(args, "app")
		if app == "" || appProcesses == nil {
			return Goal{}, false, false
		}
		procs := appProcesses(app)
		if len(procs) == 0 {
			return Goal{}, false, false // unbekannte App: Prozess nicht prüfbar
		}
		g := Goal{Desc: app + " geöffnet und im Vordergrund"}
		for _, p := range procs {
			g.Any = append(g.Any, Expect{Kind: AppForeground, Value: p})
		}
		return g, true, true
	case "open_url":
		raw := argString(args, "url")
		host := urlHost(raw)
		if host == "" {
			return Goal{}, false, false
		}
		// Die Adresszeile liest die Engine (noch) nicht aus; prüfbar
		// ist nur, ob Hostname in Titel oder Elementen auftaucht.
		// Deshalb weich: Viele Seiten zeigen den Host nirgends.
		return Goal{
			Desc: "Seite geöffnet: " + host,
			Any: []Expect{
				{Kind: TitleContains, Value: host},
				{Kind: ElementVisible, Value: host},
				{Kind: URLContains, Value: host},
			},
		}, false, true
	case "type_text":
		text := argString(args, "text")
		if text == "" {
			return Goal{}, false, false
		}
		return TypedText(text), false, true
	}
	return Goal{}, false, false
}

func argString(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	s, _ := args[key].(string)
	return strings.TrimSpace(s)
}

// urlHost zieht den Hostnamen aus einer URL, auch ohne Schema
// („klaus-arent.de“ statt „https://klaus-arent.de“).
func urlHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// BlocksSuccess entscheidet, ob ein Verdikt den Erfolg des Tools
// kippen muss: nur hart + nachweislich nicht erreicht. Unknown
// blockiert nie (nicht prüfbar ist kein Misserfolg), weiche Ziele
// blockieren nie (nur Warnung im Ergebnis).
func BlocksSuccess(r Result, hard bool) bool {
	return hard && r.Status == NotReached
}

// VerdictFields baut die goal_check-Felder für ein Tool-Ergebnis.
// Das Modell bekommt damit das deterministische Verdikt samt
// Begründung und eine klare Anweisung, statt Erfolg zu raten.
func VerdictFields(g Goal, r Result, hard bool) map[string]any {
	out := map[string]any{
		"goal":        g.Desc,
		"goal_status": r.Status.String(),
		"goal_reason": r.Reason,
		"goal_hard":   hard,
	}
	switch {
	case r.Status == Reached:
		out["goal_note"] = "Ziel deterministisch verifiziert."
	case BlocksSuccess(r, hard):
		out["goal_note"] = "Ziel nachweislich NICHT erreicht. Nicht als erledigt melden; observe_screen aufrufen und Ursache prüfen."
	case r.Status == NotReached:
		out["goal_note"] = "Ziel nicht verifiziert (weiche Prüfung). Ergebnis im Snapshot prüfen, keinen Erfolg behaupten, der nicht sichtbar ist."
	default:
		out["goal_note"] = "Zielzustand nicht prüfbar. Erfolg weder behaupten noch verneinen; observe_screen zur Klärung."
	}
	return out
}
