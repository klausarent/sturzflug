package grounding

import (
	"strings"
)

// UIACandidate is the platform-independent representation of a visible interactive UIA control.
type UIACandidate struct {
	Name              string
	AutomationID      string
	ControlType       int32 // 50000=Button, 50003=ComboBox, 50004=Edit, 50005=Hyperlink, 50011=MenuItem, 50019=TabItem
	Left, Top         int
	Right, Bottom     int
	KeyboardFocusable bool
	HasKeyboardFocus  bool
	IsPassword        bool
}

const (
	uiaTypeButton    = 50000
	uiaTypeComboBox  = 50003
	uiaTypeEdit      = 50004
	uiaTypeHyperlink = 50005
	uiaTypeMenuItem  = 50011
	uiaTypeTabItem   = 50019
)

var germanUIAlias = map[string][]string{
	"einstellungen":     {"settings", "einstellungen", "preferences"},
	"schließen":         {"close", "schließen", "schliessen"},
	"schliessen":        {"close", "schließen", "schliessen"},
	"minimieren":        {"minimize", "minimieren"},
	"maximieren":        {"maximize", "maximieren"},
	"absenden":          {"send", "absenden", "submit"},
	"senden":            {"send", "senden", "submit"},
	"speichern":         {"save", "speichern"},
	"abbrechen":         {"cancel", "abbrechen"},
	"anmelden":          {"sign in", "log in", "login", "anmelden"},
	"neuer tab":         {"new tab", "neuer tab"},
	"neuer chat":        {"new conversation", "new chat", "neuer chat", "neue unterhaltung"},
	"neue unterhaltung": {"new conversation", "new chat", "neue unterhaltung"},
	"suchfeld":          {"search", "suche", "suchfeld", "durchsuchen", "find"},
	"suche":             {"search", "suche", "suchfeld", "durchsuchen"},
	"adressleiste":      {"address and search bar", "address bar", "adress- und suchleiste", "adressleiste"},
	"chatbox":           {"message input", "ask anything", "chat input", "nachricht", "prompt"},
	"chat":              {"message input", "ask anything", "chat input", "nachricht", "prompt"},
	"textfeld":          {"message input", "edit", "text input", "eingabe"},
	"eingabefeld":       {"message input", "edit", "text input", "eingabe"},
}

// Negation / destructive modifier words that must NEVER silently match a positive target
// (e.g. "Don't Save" must NEVER match "Speichern", "Close account" must NEVER match "Schließen").
var dangerousLabelModifiers = []string{
	"don't", "dont", "do not", "nicht", "never", "niemals",
	"delete", "löschen", "remove", "entfernen", "account", "konto", "resend", "erneut senden",
}

// TryUIAMatch attempts a strict, fail-closed local match against cached Windows UI Automation controls (~58 ms, 0 tokens).
// Enforces explicit control-type requirements for edit targets, rejects negated/dangerous labels,
// and falls back to Clef-2 whenever 0 or multiple ambiguous candidates match.
func TryUIAMatch(target string, candidates []UIACandidate, latencyMs float64) (GroundResult, bool) {
	q := strings.ToLower(strings.TrimSpace(target))
	if q == "" || len(candidates) == 0 {
		return GroundResult{}, false
	}

	aliases := []string{q}
	if extra, ok := germanUIAlias[q]; ok {
		aliases = append(aliases, extra...)
	}

	// Explicit edit-field intents REQUIRE an actual keyboard-focusable Edit/ComboBox control
	// (so a Button named "New Chat" can NEVER match "Chatbox"!).
	requiresEdit := q == "chatbox" || q == "chat" || q == "textfeld" || q == "eingabefeld" ||
		q == "suchfeld" || q == "suche" || q == "adressleiste"

	// Action buttons require exact label match (no loose substring matching!).
	strictExactOnly := !requiresEdit

	type scored struct {
		cand  UIACandidate
		score int
	}
	var hits []scored

	for _, c := range candidates {
		if c.IsPassword || (c.Right-c.Left) < 8 || (c.Bottom-c.Top) < 8 {
			continue
		}
		if requiresEdit && !((c.ControlType == uiaTypeEdit || c.ControlType == uiaTypeComboBox) && c.KeyboardFocusable) {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(c.Name, "&", "")))
		aid := strings.ToLower(strings.TrimSpace(c.AutomationID))
		if name == "" && aid == "" {
			continue
		}
		if hasUnexpectedDangerModifier(name, q) {
			continue
		}

		best := 0
		for _, a := range aliases {
			if name == a {
				if best < 100 {
					best = 100
				}
			} else if !strictExactOnly && len(a) >= 4 && (strings.Contains(name, a) || strings.Contains(aid, a)) {
				if best < 80 {
					best = 80
				}
			}
		}
		if best == 0 {
			continue
		}
		hits = append(hits, scored{cand: c, score: best})
	}

	if len(hits) == 0 {
		return GroundResult{}, false
	}

	// Require a clear unique winner (strictly beats runner-up by >= 15 points).
	top := hits[0]
	secondScore := 0
	for i := 1; i < len(hits); i++ {
		if hits[i].score > top.score {
			secondScore = top.score
			top = hits[i]
		} else if hits[i].score > secondScore {
			secondScore = hits[i].score
		}
	}
	if top.score < 80 || (secondScore > 0 && top.score-secondScore < 15) {
		return GroundResult{}, false
	}

	cx := (top.cand.Left + top.cand.Right) / 2
	cy := (top.cand.Top + top.cand.Bottom) / 2
	return GroundResult{
		ScreenX:    cx,
		ScreenY:    cy,
		Source:     "uia_local",
		Confidence: 0.95,
		LatencyMs:  latencyMs,
		TargetHint: top.cand.Name,
	}, true
}

func hasUnexpectedDangerModifier(label, query string) bool {
	for _, mod := range dangerousLabelModifiers {
		if strings.Contains(label, mod) && !strings.Contains(query, mod) {
			return true
		}
	}
	return false
}

// FindUIASearchControl locates either (1) an already-visible focusable search input (Edit/ComboBox,
// e.g. Explorer "outputs durchsuchen") or (2) a search trigger button (e.g. Antigravity "Search Conversations"
// or "Suche öffnen" / "global-search-trigger") in the current window's UIA snapshot.
func FindUIASearchControl(candidates []UIACandidate, latencyMs float64) (GroundResult, bool, bool) {
	// Pass 1: Direct focusable search input box already visible
	for _, c := range candidates {
		if c.IsPassword || !c.KeyboardFocusable || (c.Right-c.Left) < 20 || (c.Bottom-c.Top) < 12 {
			continue
		}
		if c.ControlType != uiaTypeEdit && c.ControlType != uiaTypeComboBox {
			continue
		}
		low := strings.ToLower(strings.TrimSpace(c.Name + " " + c.AutomationID))
		if strings.Contains(low, "search") || strings.Contains(low, "such") ||
			strings.Contains(low, "durchsuchen") || strings.Contains(low, "filter") {
			// Skip browser address bar when searching inside an app page
			if strings.Contains(low, "address") || strings.Contains(low, "adress") {
				continue
			}
			return GroundResult{
				ScreenX:    (c.Left + c.Right) / 2,
				ScreenY:    (c.Top + c.Bottom) / 2,
				Source:     "uia_search_input",
				Confidence: 0.95,
				LatencyMs:  latencyMs,
				TargetHint: c.Name,
			}, true, true
		}
	}
	// Pass 2: Dedicated search trigger button (prefer "search conversations" / "global-search-trigger" / "suche öffnen")
	bestScore := 0
	var best UIACandidate
	for _, c := range candidates {
		if c.IsPassword || (c.Right-c.Left) < 12 || (c.Bottom-c.Top) < 12 {
			continue
		}
		if c.ControlType != uiaTypeButton {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(c.Name))
		aid := strings.ToLower(strings.TrimSpace(c.AutomationID))
		score := 0
		switch {
		case name == "search conversations" || name == "unterhaltungen durchsuchen":
			score = 100
		case aid == "global-search-trigger" || name == "suche öffnen" || name == "open search":
			score = 90
		case name == "search" || name == "suche" || name == "suchen":
			score = 80
		}
		if score > bestScore {
			bestScore = score
			best = c
		}
	}
	if bestScore > 0 {
		return GroundResult{
			ScreenX:    (best.Left + best.Right) / 2,
			ScreenY:    (best.Top + best.Bottom) / 2,
			Source:     "uia_search_button",
			Confidence: 0.92,
			LatencyMs:  latencyMs,
			TargetHint: best.Name,
		}, false, true
	}
	return GroundResult{}, false, false
}
