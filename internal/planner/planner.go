package planner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxPlanSteps = 5

// Step is one atomic planned desktop action.
type Step struct {
	Op      string   `json:"op"`                // open_app, open_url, click_target, type, hotkey, scroll, sleep
	App     string   `json:"app,omitempty"`
	URL     string   `json:"url,omitempty"`
	Target  string   `json:"target,omitempty"`  // concise English visual cue for Clef-2
	Button  string   `json:"button,omitempty"`  // left, double, right
	Text    string   `json:"text,omitempty"`
	Keys    []string `json:"keys,omitempty"`
	Notches int      `json:"notches,omitempty"`
	Ms      int      `json:"ms,omitempty"`
}

// Options configures the multi-step planner.
type Options struct {
	Mode                string // "auto", "ollama", "cf-llm", "off"
	OllamaURL           string
	OllamaModel         string
	CloudflareAccountID string
	CloudflareToken     string
	CFModel             string
	Timeout             time.Duration
	HTTPClient          *http.Client
}

// Planner turns complex German multi-step requests into 1..5 safe JSON steps.
type Planner struct {
	opts   Options
	client *http.Client
}

// New constructs a Planner with persistent HTTP keep-alive.
func New(opts Options) *Planner {
	if opts.Timeout <= 0 {
		opts.Timeout = 12 * time.Second
	}
	if strings.TrimSpace(opts.OllamaURL) == "" {
		opts.OllamaURL = "http://127.0.0.1:11434"
	}
	if strings.TrimSpace(opts.OllamaModel) == "" {
		opts.OllamaModel = "qwen2.5:3b"
	}
	if strings.TrimSpace(opts.CFModel) == "" {
		opts.CFModel = "@cf/meta/llama-3.3-70b-instruct-fp8-fast"
	}
	hc := opts.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: opts.Timeout}
	}
	return &Planner{opts: opts, client: hc}
}

const systemPrompt = `You are the fast Windows 11 desktop action planner for Sturzflug (German voice assistant, wake word Luno).
Return ONLY a valid JSON array of 0 to 5 steps. Return [] if the request is unclear, a pure question, or negated. No markdown, no explanations.
Allowed ops:
- {"op":"open_app","app":"chrome|outlook|explorer|terminal|antigravity|editor|rechner"}
- {"op":"open_url","url":"https://..."} (use direct website URLs or https://www.google.de/search?q=... / https://www.youtube.com/results?search_query=...)
- {"op":"click_target","target":"concise English visual UI description","button":"left|double|right"}
- {"op":"type","text":"exact German text to type"}
- {"op":"hotkey","keys":["ctrl","l"]}
- {"op":"scroll","notches":-5}
- {"op":"sleep","ms":600}

Rules:
1. Keep plans minimal (1 step whenever possible).
2. For "geh zu X" / "navigiere zu X" / "öffne Webseite X", emit ONLY 1 step: {"op":"open_url","url":"https://..."}. NEVER add click_target unless the user explicitly asked to click something.
3. Always write click_target "target" in crisp English visual terms (e.g. "first blue search result link", "chat input text box", "send arrow button"). Never click Google Lens/camera icons.
4. Only http:// or https:// URLs are allowed.
5. CRITICAL: When the active window is a desktop app (e.g. antigravity.exe, code.exe, explorer.exe, outlook.exe, excel.exe) OR the user says "in <App>" / "innerhalb von <App>" / "hier" / "im Chat", NEVER emit open_url(google.de) for a search! Instead use open_app (if another app was named) + hotkey (["ctrl","f"] or ["ctrl","e"]) or click_target ("search button") + sleep + type.

Examples:
User: "öffne Chrome und such nach Wetter Berlin"
[{"op":"open_url","url":"https://www.google.de/search?q=Wetter+Berlin"}]
User: "Navigiere zu Spiegel"
[{"op":"open_url","url":"https://www.spiegel.de"}]
User: "klick in die Chatbox und schreib Hallo zusammen"
[{"op":"click_target","target":"chat input text box"},{"op":"sleep","ms":150},{"op":"type","text":"Hallo zusammen"}]
User: "such nach Heise News und klick auf das erste Ergebnis"
[{"op":"open_url","url":"https://www.google.de/search?q=Heise+News"},{"op":"sleep","ms":1200},{"op":"click_target","target":"first blue organic search result link"}]`

// Plan produces validated steps using Cloudflare fast LLM (or local Ollama).
// recentContext may carry the last 1-3 conversation turns so follow-ups and corrections work cleanly.
func (p *Planner) Plan(ctx context.Context, utterance, activeWindow, recentContext string) ([]Step, string, error) {
	mode := strings.ToLower(strings.TrimSpace(p.opts.Mode))
	if mode == "off" {
		return nil, "off", errors.New("Planer deaktiviert")
	}
	userMsg := fmt.Sprintf("Aktives Fenster: %q\n", activeWindow)
	if strings.TrimSpace(recentContext) != "" {
		userMsg += fmt.Sprintf("Letzter Verlauf:\n%s\n", strings.TrimSpace(recentContext))
	}
	userMsg += fmt.Sprintf("Aktueller Sprachbefehl: %s", utterance)

	switch mode {
	case "ollama":
		raw, err := p.callOllama(ctx, userMsg)
		if err != nil {
			return nil, "ollama", err
		}
		steps, err := ParseAndValidatePlan(raw)
		return steps, "ollama", err
	case "cf-llm":
		raw, err := p.callCFLLM(ctx, userMsg)
		if err != nil {
			return nil, "cf-llm", err
		}
		steps, err := ParseAndValidatePlan(raw)
		return steps, "cf-llm", err
	default: // "auto": prefer fast Cloudflare LLM (~300 ms, 0 VRAM), fallback to local Ollama
		if p.opts.CloudflareAccountID != "" && p.opts.CloudflareToken != "" {
			raw, err := p.callCFLLM(ctx, userMsg)
			if err == nil {
				if steps, pErr := ParseAndValidatePlan(raw); pErr == nil {
					return steps, "cf-llm", nil
				}
			}
		}
		oCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		raw, err := p.callOllama(oCtx, userMsg)
		cancel()
		if err != nil {
			return nil, "ollama", err
		}
		steps, err := ParseAndValidatePlan(raw)
		return steps, "ollama", err
	}
}

func (p *Planner) callOllama(ctx context.Context, userMsg string) (string, error) {
	payload := map[string]any{
		"model":  p.opts.OllamaModel,
		"stream": false,
		"options": map[string]any{
			"temperature": 0.0,
			"num_predict": 240,
		},
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userMsg},
		},
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.opts.OllamaURL, "/")+"/api/chat", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Ollama HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	return parsed.Message.Content, nil
}

func (p *Planner) callCFLLM(ctx context.Context, userMsg string) (string, error) {
	if p.opts.CloudflareAccountID == "" || p.opts.CloudflareToken == "" {
		return "", errors.New("Cloudflare-Token fehlt für Cloud-Planer")
	}
	payload := map[string]any{
		"max_tokens":  260,
		"temperature": 0.0,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userMsg},
		},
	}
	raw, _ := json.Marshal(payload)
	endpoint := fmt.Sprintf(
		"https://api.cloudflare.com/client/v4/accounts/%s/ai/run/%s",
		p.opts.CloudflareAccountID, p.opts.CFModel,
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+p.opts.CloudflareToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("CF-Planner HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return extractCFResponseText(body)
}

// extractCFResponseText handles Cloudflare Workers AI returning result.response either as a JSON
// string OR directly as a parsed JSON array/object (common with Llama-3.3-70B-FP8-Fast).
func extractCFResponseText(body []byte) (string, error) {
	var parsed struct {
		Result struct {
			Response json.RawMessage `json:"response"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	raw := bytes.TrimSpace(parsed.Result.Response)
	if len(raw) == 0 {
		return "", errors.New("CF-Planner lieferte leere Antwort")
	}
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", err
		}
		return s, nil
	}
	return string(raw), nil
}

// ParseAndValidatePlan extracts the JSON array from an LLM response and enforces strict op/URL rules.
func ParseAndValidatePlan(raw string) ([]Step, error) {
	s := strings.TrimSpace(raw)
	start := strings.IndexByte(s, '[')
	end := strings.LastIndexByte(s, ']')
	if start < 0 || end <= start {
		return nil, errors.New("Planer lieferte kein gültiges JSON-Array")
	}
	var steps []Step
	if err := json.Unmarshal([]byte(s[start:end+1]), &steps); err != nil {
		return nil, fmt.Errorf("Plan-JSON ungültig: %w", err)
	}
	if len(steps) == 0 {
		// Empty plan means the model explicitly abstained (unclear / no action).
		return nil, nil
	}
	if len(steps) > maxPlanSteps {
		return nil, fmt.Errorf("Plan überschreitet Maximum von %d Schritten (%d)", maxPlanSteps, len(steps))
	}

	valid := make([]Step, 0, len(steps))
	for i, st := range steps {
		st.Op = strings.ToLower(strings.TrimSpace(st.Op))
		switch st.Op {
		case "open_app":
			if strings.TrimSpace(st.App) == "" {
				return nil, fmt.Errorf("Schritt %d: leeres app-Feld", i+1)
			}
			valid = append(valid, st)
		case "open_url":
			u, err := url.Parse(strings.TrimSpace(st.URL))
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return nil, fmt.Errorf("Schritt %d: unsichere oder ungültige URL %q", i+1, st.URL)
			}
			st.URL = u.String()
			valid = append(valid, st)
		case "click_target":
			if strings.TrimSpace(st.Target) == "" {
				return nil, fmt.Errorf("Schritt %d: leeres click_target", i+1)
			}
			if st.Button == "" {
				st.Button = "left"
			}
			valid = append(valid, st)
		case "type":
			if st.Text == "" {
				return nil, fmt.Errorf("Schritt %d: leerer type-Text", i+1)
			}
			valid = append(valid, st)
		case "hotkey":
			if len(st.Keys) == 0 || len(st.Keys) > 4 {
				return nil, fmt.Errorf("Schritt %d: ungültige Hotkey-Anzahl", i+1)
			}
			if isBlockedPlannerHotkey(st.Keys) {
				return nil, fmt.Errorf("Schritt %d: riskanter Planer-Hotkey %v blockiert", i+1, st.Keys)
			}
			valid = append(valid, st)
		case "scroll":
			if st.Notches == 0 {
				return nil, fmt.Errorf("Schritt %d: scroll notches == 0", i+1)
			}
			if st.Notches > 20 {
				st.Notches = 20
			} else if st.Notches < -20 {
				st.Notches = -20
			}
			valid = append(valid, st)
		case "sleep":
			if st.Ms < 50 {
				st.Ms = 50
			} else if st.Ms > 3000 {
				st.Ms = 3000
			}
			valid = append(valid, st)
		default:
			return nil, fmt.Errorf("Schritt %d: unbekannte Operation %q", i+1, st.Op)
		}
	}
	return valid, nil
}

func isBlockedPlannerHotkey(keys []string) bool {
	low := make([]string, len(keys))
	for i, k := range keys {
		low[i] = strings.ToLower(strings.TrimSpace(k))
	}
	joined := strings.Join(low, "+")
	switch joined {
	case "alt+f4", "win+r", "ctrl+alt+del", "ctrl+alt+delete":
		return true
	}
	return false
}
