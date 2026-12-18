// Package liveguard holds the deterministic guardrails for the
// Gemini Live tool path, distilled from the Denebola field test
// (2026-12-18): property-search loop in Google Search Console,
// repeated clicks into an elevated installer window (UIPI), stale
// click_id guesses, Alt+F4 policy and open_app foreground checks.
//
// Pure logic, no GUI, no model call: the engine feeds observations
// (tool, target, coordinates, screen fingerprint) and gets typed
// verdicts back that it surfaces verbatim in the tool result, so the
// model cannot claim progress that did not happen.
package liveguard

import (
	"fmt"
	"strings"
	"sync"
)

// Action is one executed (or attempted) live tool action.
type Action struct {
	Tool   string // click_id, click_target, type_text, hotkey, scroll
	Target string // element name / visual target, may be empty
	X, Y   int    // click coordinates, 0/0 when unknown
	// Identity for the loop guard (Codex PR6): repetitions count
	// per task + window + role + stable element identity.
	// Coordinates are only a fallback — the GSC toggle (388,362)
	// and the real search field (384,362) must not share a counter.
	TaskID    string
	Window    string // hwnd/process/title identity
	Role      string // UIA role label (Button, Edit, ...)
	ElementID string // stable identity (AutomationID or name+role)
	// Fingerprint of the screen BEFORE the action and Changed tells
	// whether the post-action screen differs. ChangedKnown=false
	// means the engine could not compare (no pre-screen).
	Fingerprint  string
	Changed      bool
	ChangedKnown bool
}

// Verdict is the guard's judgment about the next identical action.
type Verdict int

const (
	// Allow: execute.
	Allow Verdict = iota
	// WarnStuck: execute is refused; the model gets a concrete
	// recovery instruction instead of another blind repetition.
	WarnStuck
)

func (v Verdict) String() string {
	if v == WarnStuck {
		return "stuck"
	}
	return "allow"
}

// Judgment carries verdict, stable reason code and the German
// instruction surfaced to the model / user.
type Judgment struct {
	Verdict Verdict
	Reason  string
	Message string
	Count   int // repetitions of this target incl. the refused one
}

// coordBucket rounds coordinates so the GSC toggle (388,362) and the
// search field (384,362) count as the same spot, while real targets
// further apart do not.
func coordBucket(x, y int) string {
	if x == 0 && y == 0 {
		return ""
	}
	return fmt.Sprintf("%d,%d", (x+8)/16, (y+8)/16)
}

func actionKey(a Action) string {
	// Visual targets: first content tokens, so "...dialog" and
	// "...window" count as the same repeated target.
	var toks []string
	for _, f := range strings.Fields(strings.ToLower(a.Target)) {
		f = strings.Trim(f, ".,;:!?\"'()")
		if f == "the" || f == "in" || f == "a" || f == "an" || f == "der" || f == "die" || f == "das" {
			continue
		}
		toks = append(toks, f)
		if len(toks) == 3 {
			break
		}
	}
	target := strings.Join(toks, " ")
	identity := a.ElementID
	if identity == "" && a.Role != "" {
		identity = a.Role + ":" + target
	}
	if identity != "" {
		// Role+identity dominate: toggle vs search field differ
		// even 4 px apart.
		return a.TaskID + "|" + a.Window + "|" + a.Tool + "|" + strings.ToLower(identity)
	}
	if b := coordBucket(a.X, a.Y); b != "" {
		// Coordinates only as fallback when no identity is known:
		// alternating labels on the same spot are one loop.
		return a.TaskID + "|" + a.Window + "|" + a.Tool + "@" + b
	}
	return a.TaskID + "|" + a.Window + "|" + a.Tool + ":" + target
}

// Guard tracks repetitions within one user utterance / task. A new
// utterance resets it, so legitimate repeated commands across turns
// ("schließ das" twice) are never blocked.
type Guard struct {
	mu        sync.Mutex
	taskID    string
	utterance string
	counts    map[string]int
	unchanged map[string]int
}

// New returns an empty guard.
func New() *Guard {
	return &Guard{counts: map[string]int{}, unchanged: map[string]int{}}
}

// BeginUtterance resets the guard when the user says something new.
func (g *Guard) BeginUtterance(u string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	u = strings.TrimSpace(u)
	if u != "" && u != g.utterance {
		g.utterance = u
		g.counts = map[string]int{}
		g.unchanged = map[string]int{}
	}
}

// BeginTask resets the guard for a new speech order. A new order
// resets the counters even when worded identically to the last one
// (Codex PR6: same wording kept the old counter and blocked the
// correct field).
func (g *Guard) BeginTask(taskID, utterance string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if taskID != "" && taskID != g.taskID {
		g.taskID = taskID
		g.utterance = strings.TrimSpace(utterance)
		g.counts = map[string]int{}
		g.unchanged = map[string]int{}
	}
}

// CheckBefore decides whether this action may run. The third
// repetition of the same target without an intervening screen
// change is refused with a recovery instruction; two ineffective
// (screen-unchanged) repetitions are refused as likely UIPI /
// dead window. Progress (screen changed) resets the unchanged
// counter but not the repetition counter, because the GSC loop
// toggled the list open/closed — the screen changed every time
// without the goal advancing.
func (g *Guard) CheckBefore(a Action) Judgment {
	g.mu.Lock()
	defer g.mu.Unlock()
	key := actionKey(a)
	if g.unchanged[key] >= 2 {
		return Judgment{
			Verdict: WarnStuck, Reason: "ineffective_repeat", Count: g.counts[key] + 1,
			Message: "Stopp: Zwei Aktionen auf dasselbe Ziel haben den Bildschirm nicht verändert. Das Fenster ist vermutlich erhöht (UIPI/Installer) oder reagiert nicht. Nicht weiterklicken. Melde dem Nutzer ehrlich, dass Eingaben hier blockiert werden, und bitte ihn, das Fenster selbst zu bedienen oder Sturzflug erhöht zu starten.",
		}
	}
	if g.counts[key] >= 2 {
		return Judgment{
			Verdict: WarnStuck, Reason: "repeated_target", Count: g.counts[key] + 1,
			Message: "Stopp: Dasselbe Ziel wurde schon zweimal angeklickt, ohne dass das Ziel erreicht wurde. Nicht denselben Klick wiederholen. Beobachte neu (observe_screen). Wenn du suchen willst: klicke das Eingabefeld (Edit, nicht den Button/Toggle daneben), leere es mit type_text replace_all=true, tippe den Suchbegriff, warte auf die Ergebnisliste und klicke den Ergebnistext. Wenn das nicht geht, frage den Nutzer statt zu raten.",
		}
	}
	return Judgment{Verdict: Allow, Reason: "clear", Count: g.counts[key] + 1}
}

// RecordAfter stores the outcome of an executed action.
func (g *Guard) RecordAfter(a Action) {
	g.mu.Lock()
	defer g.mu.Unlock()
	key := actionKey(a)
	g.counts[key]++
	if a.ChangedKnown {
		if a.Changed {
			g.unchanged[key] = 0
		} else {
			g.unchanged[key]++
		}
	}
}

// ZeroElementsWarning explains a foreground window without any UIA
// elements (installer / elevated / canvas). Empty when elements exist.
func ZeroElementsWarning(elementCount int, hasForeground bool) string {
	if elementCount > 0 || !hasForeground {
		return ""
	}
	return "Warnung: Das Vordergrundfenster liefert 0 UIA-Elemente. Es ist vermutlich erhöht (UIPI, z. B. Installer/Setup), ein Canvas oder eine geschützte Fläche. Maus- und Tastatureingaben von Sturzflug werden dort wahrscheinlich blockiert. Höchstens ein vorsichtiger Versuch; wenn sich der Bildschirm nicht verändert, ehrlich melden statt weiterzuklicken oder Fortschritt zu behaupten."
}

// HotkeyPolicy is the typed judgment for a live hotkey.
type HotkeyPolicy struct {
	Allowed         bool
	ConfirmRequired bool
	Reason          string
	Message         string
}

var explicitCloseHints = []string{
	"schließ", "schliesse", "schließen", "schliessen", "mach zu", "zumachen",
	"beende", "beenden", "fenster zu", "close",
}

// ExplicitCloseIntent reports whether the user expressly asked to
// close something in this utterance.
func ExplicitCloseIntent(utterance string) bool {
	u := strings.ToLower(utterance)
	for _, h := range explicitCloseHints {
		if strings.Contains(u, h) {
			return true
		}
	}
	return false
}

// JudgeHotkey: Alt+F4 closes a window and can discard work, so it
// needs an explicit close request in the current utterance;
// without one it is confirm-required, never silent. Win+R and
// Ctrl+Alt+Del stay hard-blocked.
func JudgeHotkey(keys []string, utterance string) HotkeyPolicy {
	joined := strings.ToLower(strings.Join(keys, "+"))
	switch joined {
	case "win+r", "ctrl+alt+del", "ctrl+alt+delete":
		return HotkeyPolicy{Reason: "hotkey_blocked",
			Message: "Dieser Hotkey ist blockiert. Nutze sichtbare UI-Elemente per click_id."}
	case "enter", "return":
		// Separate Enter hotkey = send effect, same judgment as
		// type_text press_enter and clicking "Absenden".
		j := JudgeEffect(EffectSend, utterance)
		return HotkeyPolicy{Allowed: j.Allowed, ConfirmRequired: !j.Allowed, Reason: j.Reason, Message: j.Message}
	case "delete", "del", "entf":
		j := JudgeEffect(EffectDelete, utterance)
		if ParseIntent(utterance).Forbidden[EffectDelete] {
			return HotkeyPolicy{ConfirmRequired: true, Reason: j.Reason, Message: j.Message}
		}
		return HotkeyPolicy{Allowed: true, Reason: "clear"}
	case "alt+f4":
		if ParseIntent(utterance).Forbidden[EffectClose] {
			return HotkeyPolicy{ConfirmRequired: true, Reason: "user_forbade_close",
				Message: "Nicht ausgeführt: Der Nutzer hat Schließen in dieser Äußerung ausdrücklich ausgeschlossen."}
		}
		if ExplicitCloseIntent(utterance) {
			return HotkeyPolicy{Allowed: true, Reason: "explicit_close",
				Message: "Alt+F4 erlaubt: Nutzer hat Schließen ausdrücklich verlangt. Vorgang wird protokolliert."}
		}
		return HotkeyPolicy{ConfirmRequired: true, Reason: "alt_f4_needs_explicit_close",
			Message: "Alt+F4 schließt ein Fenster und kann ungesicherte Arbeit verwerfen. Der Nutzer hat Schließen in dieser Äußerung nicht ausdrücklich verlangt. Frage erst kurz nach oder klicke den sichtbaren Schließen-Button nur nach Bestätigung."}
	}
	return HotkeyPolicy{Allowed: true, Reason: "clear"}
}

// AppForegroundMatch reports whether the foreground window plausibly
// is the requested app. Process first (Codex PR6): a Chrome tab
// titled "Excel-Vorlagen" is not Excel. For known apps the process
// must match; the title only counts when no process is known.
// Unknown apps fall back to process substring, then title.
func AppForegroundMatch(app, procName, title string) bool {
	app = strings.ToLower(strings.TrimSpace(app))
	proc := strings.ToLower(strings.TrimSpace(procName))
	t := strings.ToLower(strings.TrimSpace(title))
	if app == "" {
		return false
	}
	known := map[string][]string{
		"notepad": {"notepad.exe"}, "editor": {"notepad.exe"},
		"chrome": {"chrome.exe"}, "browser": {"chrome.exe", "msedge.exe", "firefox.exe"},
		"edge": {"msedge.exe"}, "firefox": {"firefox.exe"},
		"excel": {"excel.exe"}, "word": {"winword.exe"},
		"outlook":  {"olk.exe", "outlook.exe"},
		"explorer": {"explorer.exe"}, "vscode": {"code.exe"},
		"code": {"code.exe"}, "terminal": {"windowsterminal.exe", "pwsh.exe", "cmd.exe"},
		"rechner": {"calculatorapp.exe", "calc.exe"}, "teams": {"ms-teams.exe", "teams.exe"},
	}
	if procs, ok := known[app]; ok {
		if proc != "" {
			for _, p := range procs {
				if proc == p {
					return true
				}
			}
			return false // contradicting process: title never wins
		}
		return strings.Contains(t, app)
	}
	if proc != "" {
		return strings.Contains(proc, app)
	}
	return strings.Contains(t, app)
}

// EditableControlType reports whether a UIA control type accepts
// typed text (Edit, ComboBox, Document). Typing into a Button /
// Link / Tab focus is how the GSC search text vanished into a
// closed list.
func EditableControlType(controlType int32) bool {
	switch controlType {
	case 50004, 50003, 50030: // Edit, ComboBox, Document
		return true
	}
	return false
}

// CandidatesFor returns element names matching the typed search
// text (token overlap), for the post-type tool result.
func CandidatesFor(typed string, names []string, limit int) []string {
	if limit <= 0 {
		limit = 8
	}
	tokens := strings.Fields(strings.ToLower(typed))
	var out []string
	for _, n := range names {
		ln := strings.ToLower(n)
		for _, tok := range tokens {
			if len([]rune(tok)) >= 3 && strings.Contains(ln, tok) {
				out = append(out, n)
				break
			}
		}
		if len(out) >= limit {
			break
		}
	}
	return out
}
