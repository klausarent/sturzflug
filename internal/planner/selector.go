package planner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/klausarent/sturzflug/internal/router"
)

// Semantic German enum labels match qwen2.5:3b token probabilities far better than opaque single letters.
var semanticChoiceOptions = []string{
	"neuer_tab",
	"seite_zurück",
	"seite_vorwärts",
	"neu_laden",
	"scroll_runter",
	"scroll_hoch",
	"adresszeile",
	"seitensuche",
	"tab_wiederherstellen",
	"nichts",
}

var semanticLabelToCode = map[string]string{
	"neuer_tab":            "A",
	"seite_zurück":         "B",
	"seite_vorwärts":       "C",
	"neu_laden":            "D",
	"scroll_runter":        "E",
	"scroll_hoch":          "F",
	"adresszeile":          "G",
	"seitensuche":          "H",
	"tab_wiederherstellen": "L",
	"nichts":               "X",
}

const localChoicePrompt = "Wähle die passendste Aktion für eine deutsche Bitte im Browser. " +
	"Antworte nur mit einem JSON-String aus der Liste. " +
	"Für Verlauf bedeutet seite_zurück die vorherige Webseite und seite_vorwärts die nächste Webseite. " +
	"Ein geschlossener Tab wird mit tab_wiederherstellen wieder geöffnet. " +
	"Die seitensuche findet Text im aktuellen Tab. " +
	"Die adresszeile ist für Webadressen. " +
	"Höfliche Bitten sind Befehle. " +
	"Bei Information, Verneinung, Unklarheit oder mehreren Aufträgen wähle nichts. " +
	"Aktionen: neuer_tab, seite_zurück, seite_vorwärts, neu_laden, scroll_runter, scroll_hoch, adresszeile, seitensuche, tab_wiederherstellen, nichts"

var (
	reEvWords = map[string]*regexp.Regexp{
		"A": regexp.MustCompile(`neu|frisch|weitere|leer|zusätzlich`),
		"B": regexp.MustCompile(`zurück|vorherig|vorig|davor`),
		"C": regexp.MustCompile(`vorwärts|nach vorn|seite vor\b|nächste`),
		"D": regexp.MustCompile(`aktualisier|refresh|(?:neu|noch ?mal|erneut).*(?:lad|laden)|(?:lad|laden).*(?:neu|noch ?mal|erneut)`),
		"E": regexp.MustCompile(`tiefer|unten|runter|abwärts|hinunter`),
		"F": regexp.MustCompile(`höher|oben|hoch|aufwärts|hinauf`),
		"G": regexp.MustCompile(`adressleiste|adresszeile|webadresse|url[- ]?(?:zeile|leiste)|url eingeben`),
		"H": regexp.MustCompile(`such|find`),
		"I": regexp.MustCompile(`\boutlook\b`),
		"J": regexp.MustCompile(`\bexcel\b`),
		"K": regexp.MustCompile(`\bchrome\b`),
		"L": regexp.MustCompile(`wiederherstell|wieder her|geschlossen|zurückholen|wieder auf`),
	}
	reTabWord     = regexp.MustCompile(`\b(?:tab|reiter|registerkarte)\b`)
	reLocWord     = regexp.MustCompile(`seite|browser|verlauf|webseite`)
	reFindWord    = regexp.MustCompile(`seite|text|im (?:aktuellen )?tab|dokument`)
	reAppSwitch   = regexp.MustCompile(`(?:^|[^a-zäöüß])(?:öffne|oeffne|wechsel[a-z]*|wechsle|geh|gehe|gehen|zeig|zeige|hol|hole|bring|bringe|starte|vorn|vorne|vordergrund|rüber|zurück|fenster|zu|zum)(?:$|[^a-zäöüß])`)
	reAppWord     = regexp.MustCompile(`\b(?:outlook|excel|chrome|firefox|edge|terminal|explorer|word|teams)\b`)
	reAppOther    = regexp.MustCompile(`(?:^|[^a-zäöüß])(?:tab|tabs|reiter|registerkarte|such[a-zäöüß]*|klick[a-zäöüß]*|schreib[a-zäöüß]*|tipp[a-zäöüß]*|schließ[a-zäöüß]*|senden|löschen|adress[a-zäöüß]*|verlauf|seite|scroll[a-zäöüß]*)(?:$|[^a-zäöüß])`)
	reGeneralStop = regexp.MustCompile(
		`^(?:bitte )?(?:was|wo|wer|wie|warum|wozu|weshalb|wann|woher|welch[a-zäöüß]*|ist|sind|war|gibt|habe|hat|hast|kann ich|kann man)\b` +
			`|(?:^|[^a-zäöüß])(?:nicht|kein(?:e[nmrs]?|en|em|er|es)?|nie|niemals|nein|abbrechen|stopp?|lass das|lass es|auf keinen fall|fertig|hilfe|sag mir|das war)(?:$|[^a-zäöüß])` +
			`|erklär`,
	)
	reOtherTask = regexp.MustCompile(`(?:^|[^a-zäöüß])(?:schließ|schließ[et]|sende|send|senden|abschicken|drucke|drucken|löschen|lösche|schreib|schreibe|diktier|tippe|erklär|erkläre|lies|sag|sage|vergleiche|speicher|speichere)(?:$|[^a-zäöüß])|\bund (?:dann|danach)\b`)
)

// SelectorResult holds the raw local Qwen enum choice, the post-veto verified choice, and latency.
type SelectorResult struct {
	RawChoice   string
	AfterVeto   string
	Decision    router.Decision
	HasDecision bool
	LatencyMs   float64
}

// LocalSelector runs a fast (~70-100 ms on RTX 5070) constrained-enum decision classifier via local Ollama
// followed by a deterministic word-evidence veto so hallucinated model guesses can NEVER trigger input.
type LocalSelector struct {
	ollamaURL string
	model     string
	client    *http.Client
	// discovered guards the one-time model discovery after a 404
	// (configured model not installed), see ollama.go.
	discovered bool
}

// NewLocalSelector constructs a local Ollama constrained-enum selector.
func NewLocalSelector(ollamaURL, model string) *LocalSelector {
	if strings.TrimSpace(ollamaURL) == "" {
		ollamaURL = "http://127.0.0.1:11434"
	}
	if strings.TrimSpace(model) == "" {
		model = "qwen2.5:3b"
	}
	return &LocalSelector{
		ollamaURL: strings.TrimRight(strings.TrimSpace(ollamaURL), "/"),
		model:     strings.TrimSpace(model),
		client:    &http.Client{Timeout: 2500 * time.Millisecond},
	}
}

// Warmup loads the model into VRAM asynchronously without mutating shared client state.
func (s *LocalSelector) Warmup(ctx context.Context) error {
	wCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	warmClient := &http.Client{Timeout: 25 * time.Second}
	_, err := s.classifyWithClient(wCtx, warmClient, "Öffne einen leeren Tab", true)
	return err
}

// Classify resolves unambiguous local app-switch phrasings in 0 ms and delegates remaining
// browser/navigation requests to local Ollama with semantic German enum labels + CheckEvidence veto.
func (s *LocalSelector) Classify(ctx context.Context, utterance string, isBrowserFocused bool) (SelectorResult, error) {
	return s.classifyWithClient(ctx, s.client, utterance, isBrowserFocused)
}

func (s *LocalSelector) classifyWithClient(ctx context.Context, client *http.Client, utterance string, isBrowserFocused bool) (SelectorResult, error) {
	t0 := time.Now()
	low := strings.ToLower(strings.TrimSpace(utterance))

	// Fast deterministic guard for explicit negations/questions/other-task commands (0 ms).
	if reGeneralStop.MatchString(low) || reOtherTask.MatchString(low) {
		return SelectorResult{
			RawChoice:   "X",
			AfterVeto:   "X",
			HasDecision: false,
			LatencyMs:   float64(time.Since(t0).Microseconds()) / 1000.0,
		}, nil
	}

	// Fast deterministic path for unambiguous polite app-switch phrasings (0 ms, prevents model app mix-ups).
	if apps := reAppWord.FindAllString(low, -1); len(apps) == 1 && reAppSwitch.MatchString(low) && !reAppOther.MatchString(low) {
		var code string
		switch apps[0] {
		case "outlook":
			code = "I"
		case "excel":
			code = "J"
		case "chrome":
			code = "K"
		}
		if code != "" {
			verified := CheckEvidence(utterance, code, isBrowserFocused)
			dec, hasDec := choiceToDecision(verified)
			return SelectorResult{
				RawChoice:   code,
				AfterVeto:   verified,
				Decision:    dec,
				HasDecision: hasDec,
				LatencyMs:   float64(time.Since(t0).Microseconds()) / 1000.0,
			}, nil
		}
	}

	payload := map[string]any{
		"model":      s.model,
		"stream":     false,
		"keep_alive": "10m",
		"options":    map[string]any{"temperature": 0, "num_predict": 16},
		"format":     map[string]any{"type": "string", "enum": semanticChoiceOptions},
		"messages": []map[string]string{
			{"role": "system", "content": localChoicePrompt},
			{"role": "user", "content": utterance},
		},
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.ollamaURL+"/api/chat", bytes.NewReader(raw))
	if err != nil {
		return SelectorResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return SelectorResult{}, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode == http.StatusNotFound && !s.discovered {
		s.discovered = true
		if found, derr := discoverOllamaModel(ctx, client, s.ollamaURL, s.model); derr == nil && found != s.model {
			s.model = found
			return s.classifyWithClient(ctx, client, utterance, isBrowserFocused)
		}
	}
	if resp.StatusCode != http.StatusOK {
		return SelectorResult{}, fmt.Errorf("Ollama selector HTTP %d", resp.StatusCode)
	}
	var out struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Error != "" {
		return SelectorResult{}, fmt.Errorf("Ollama selector error: %v %s", err, out.Error)
	}
	var rawLabel string
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.Message.Content)), &rawLabel); err != nil {
		rawLabel = "nichts"
	}
	choice, ok := semanticLabelToCode[strings.ToLower(strings.TrimSpace(rawLabel))]
	if !ok {
		choice = "X"
	}
	verified := CheckEvidence(utterance, choice, isBrowserFocused)
	dec, hasDec := choiceToDecision(verified)

	return SelectorResult{
		RawChoice:   choice,
		AfterVeto:   verified,
		Decision:    dec,
		HasDecision: hasDec,
		LatencyMs:   float64(time.Since(t0).Microseconds()) / 1000.0,
	}, nil
}

// CheckEvidence is a deterministic second-stage veto that can ONLY drop ungrounded model suggestions to "X".
// It never invents or changes an action target.
func CheckEvidence(utterance, choice string, isBrowserFocused bool) string {
	s := strings.ToLower(strings.TrimSpace(utterance))
	if choice == "" || choice == "X" || reEvWords[choice] == nil {
		return "X"
	}
	if !reEvWords[choice].MatchString(s) || reOtherTask.MatchString(s) || reGeneralStop.MatchString(s) {
		return "X"
	}
	// Browser-only actions require an active browser window.
	switch choice {
	case "A", "B", "C", "D", "G", "H", "L":
		if !isBrowserFocused {
			return "X"
		}
	}
	switch choice {
	case "A", "L":
		if !reTabWord.MatchString(s) || (choice == "A" && reEvWords["L"].MatchString(s)) {
			return "X"
		}
	case "B", "C":
		if !reLocWord.MatchString(s) {
			return "X"
		}
	case "H":
		if !reFindWord.MatchString(s) {
			return "X"
		}
	case "I", "J", "K":
		if !reAppSwitch.MatchString(s) || len(reAppWord.FindAllString(s, -1)) != 1 || reAppOther.MatchString(s) {
			return "X"
		}
	}
	return choice
}

func choiceToDecision(c string) (router.Decision, bool) {
	switch c {
	case "A":
		return router.Decision{Kind: router.ActionHotkey, Keys: []string{"ctrl", "t"}, Reason: "Lokaler Entscheider -> Neuer Tab"}, true
	case "B":
		return router.Decision{Kind: router.ActionHotkey, Keys: []string{"alt", "left"}, Reason: "Lokaler Entscheider -> Seite zurück"}, true
	case "C":
		return router.Decision{Kind: router.ActionHotkey, Keys: []string{"alt", "right"}, Reason: "Lokaler Entscheider -> Seite vorwärts"}, true
	case "D":
		return router.Decision{Kind: router.ActionHotkey, Keys: []string{"f5"}, Reason: "Lokaler Entscheider -> Seite neu laden"}, true
	case "E":
		return router.Decision{Kind: router.ActionScroll, ScrollNotches: -5, Reason: "Lokaler Entscheider -> Runterscrollen"}, true
	case "F":
		return router.Decision{Kind: router.ActionScroll, ScrollNotches: 5, Reason: "Lokaler Entscheider -> Hochscrollen"}, true
	case "G":
		return router.Decision{Kind: router.ActionHotkey, Keys: []string{"ctrl", "l"}, Reason: "Lokaler Entscheider -> Adressleiste"}, true
	case "H":
		return router.Decision{Kind: router.ActionHotkey, Keys: []string{"ctrl", "f"}, Reason: "Lokaler Entscheider -> Seitensuche"}, true
	case "I":
		return router.Decision{Kind: router.ActionOpenApp, AppName: "outlook", Reason: "Lokaler Entscheider -> Outlook"}, true
	case "J":
		return router.Decision{Kind: router.ActionOpenApp, AppName: "excel", Reason: "Lokaler Entscheider -> Excel"}, true
	case "K":
		return router.Decision{Kind: router.ActionOpenApp, AppName: "chrome", Reason: "Lokaler Entscheider -> Chrome"}, true
	case "L":
		return router.Decision{Kind: router.ActionHotkey, Keys: []string{"ctrl", "shift", "t"}, Reason: "Lokaler Entscheider -> Geschlossenen Tab öffnen"}, true
	default:
		return router.Decision{Kind: router.ActionNone}, false
	}
}

// IsBrowserProcess reports whether procName is a supported Windows web browser.
func IsBrowserProcess(procName string) bool {
	switch strings.ToLower(strings.TrimSpace(procName)) {
	case "chrome.exe", "msedge.exe", "firefox.exe", "brave.exe", "opera.exe", "vivaldi.exe":
		return true
	}
	return false
}
