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

const localChoicePrompt = `Du ordnest einen deutschen Sprachbefehl in einem Windows-Browser oder auf dem Desktop genau einer Aktion zu. Wähle nur einen Buchstaben als JSON-String:
A = neuer leerer Tab;
B = vorherige Webseite (Verlauf zurück);
C = im Verlauf vorwärts;
D = Seite neu laden;
E = nach unten scrollen, tiefer;
F = nach oben scrollen, höher;
G = Adressleiste fokussieren;
H = Text auf dieser Seite suchen;
I = wechsle zur App Outlook;
J = wechsle zur App Excel;
K = wechsle zu Chrome;
L = geschlossenen Tab wieder öffnen;
X = keine Aktion (verneint, Frage nach Information, unklar, mehrere oder nicht aufgeführte Aktionen).
Höfliche Bitten sind Befehle. Bei Unsicherheit immer X.`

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
	reAppSwitch   = regexp.MustCompile(`(?:^|[^a-zäöüß])(?:öffne|oeffne|wechsel|wechsle|geh|gehe|zeig|hol|bring|starte|zurück zu|zu)(?:$|[^a-zäöüß])`)
	reAppWord     = regexp.MustCompile(`\b(?:outlook|excel|chrome|firefox|edge|terminal|explorer|word|teams)\b`)
	reGeneralStop = regexp.MustCompile(`^(?:was|wo|wer|wie|warum|wozu|welch[a-z]*)\b|\b(?:nicht|kein(?:e|en|er|em|es)?|niemals|auf keinen fall|fertig|hilfe|sag mir|das war)\b|erklär`)
	reOtherTask   = regexp.MustCompile(`(?:^|[^a-zäöüß])(?:schließ|schließ[et]|sende|send|senden|abschicken|drucke|drucken|löschen|lösche|schreib|schreibe|diktier|tippe|erklär|erkläre|lies|sag|sage|vergleiche|speicher|speichere)(?:$|[^a-zäöüß])|\bund (?:dann|danach)\b`)
)

// SelectorResult holds the raw local Qwen enum choice, the post-veto verified choice, and latency.
type SelectorResult struct {
	RawChoice   string
	AfterVeto   string
	Decision    router.Decision
	HasDecision bool
	LatencyMs   float64
}

// LocalSelector runs a fast (~100 ms on RTX 5070) constrained-enum decision classifier via local Ollama
// followed by a deterministic word-evidence veto so hallucinated model guesses can NEVER trigger input.
type LocalSelector struct {
	ollamaURL string
	model     string
	client    *http.Client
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

// Warmup loads the model into VRAM asynchronously so subsequent decisions run in ~100 ms.
func (s *LocalSelector) Warmup(ctx context.Context) error {
	wCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	warmClient := &http.Client{Timeout: 25 * time.Second}
	old := s.client
	s.client = warmClient
	_, err := s.Classify(wCtx, "Öffne einen leeren Tab", true)
	s.client = old
	return err
}

// Classify asks local Ollama for a single constrained enum choice ("A".."L" or "X"), then applies CheckEvidence.
// isBrowserFocused restricts browser-only choices (A..H, L) to active browser windows.
func (s *LocalSelector) Classify(ctx context.Context, utterance string, isBrowserFocused bool) (SelectorResult, error) {
	t0 := time.Now()
	payload := map[string]any{
		"model":      s.model,
		"stream":     false,
		"keep_alive": "10m",
		"options":    map[string]any{"temperature": 0, "num_predict": 8},
		"format":     map[string]any{"type": "string", "enum": strings.Split("ABCDEFGHIJKLX", "")},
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
	resp, err := s.client.Do(req)
	if err != nil {
		return SelectorResult{}, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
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
	var choice string
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.Message.Content)), &choice); err != nil {
		choice = "X"
	}
	choice = strings.ToUpper(strings.TrimSpace(choice))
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
		if !reAppSwitch.MatchString(s) || len(reAppWord.FindAllString(s, -1)) != 1 {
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
