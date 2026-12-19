package config

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds runtime settings for Sturzflug. Secrets are never logged or printed.
type Config struct {
	CloudflareAccountID string `json:"cloudflare_account_id"`
	CloudflareToken     string `json:"cloudflare_token"`

	// Gemini Live native multimodal mode ("auto" = use Gemini Live if GEMINI_API_KEY is present, "gemini", or "off")
	LiveMode        string `json:"live_mode"`
	GeminiAPIKey    string `json:"gemini_api_key,omitempty"`
	GeminiLiveModel string `json:"gemini_live_model,omitempty"`

	// STTProvider: "cf-nova3" (default), "cf-whisper", or "openai-compat" (local whisper server)
	STTProvider string `json:"stt_provider"`
	STTBaseURL  string `json:"stt_base_url,omitempty"`
	STTModel    string `json:"stt_model,omitempty"`
	STTAPIKey   string `json:"stt_api_key,omitempty"`
	Language    string `json:"language"`

	// Grounder: Cloudflare Clef-2 2-stage coarse-to-fine grid
	ClefModel       string `json:"clef_model"`
	GrounderMaxW    int    `json:"grounder_max_w"`
	GrounderMaxH    int    `json:"grounder_max_h"`
	GrounderQuality int    `json:"grounder_jpeg_quality"`

	// Planner: "auto" (Cloudflare LLM, fallback Ollama), "ollama", "cf-llm", or "off"
	PlannerMode       string `json:"planner_mode"`
	LocalSelectorMode string `json:"local_selector_mode"` // "shadow" (default comparison), "active", or "off"
	OllamaURL         string `json:"ollama_url"`
	OllamaModel       string `json:"ollama_model"`
	CFPlannerModel    string `json:"cf_planner_model"`

	// Decider (fast action selection) and Planner (task planning) may use
	// separate Ollama endpoints/models. Empty fields fall back to the
	// shared OllamaURL/OllamaModel above, so existing configs keep working.
	DeciderOllamaURL   string `json:"decider_ollama_url,omitempty"`
	DeciderOllamaModel string `json:"decider_ollama_model,omitempty"`
	PlannerOllamaURL   string `json:"planner_ollama_url,omitempty"`
	PlannerOllamaModel string `json:"planner_ollama_model,omitempty"`

	// Model comparison mode (03-Vertrag.md). Default OFF. When on, an
	// OpenAI-compatible decision endpoint proposes actions that are only
	// logged — every Windows input is locked. Gemini Live stays the
	// untouched baseline whenever CompareMode is false.
	CompareMode           bool   `json:"compare_mode"`
	CompareBaseURL        string `json:"compare_base_url"` // no trailing slash; mock default, tunnel: http://127.0.0.1:18471/v1
	CompareModel          string `json:"compare_model"`
	CompareTimeoutSeconds int    `json:"compare_timeout_seconds"` // default 5, no retries
	CompareToken          string `json:"compare_token,omitempty"` // bearer token from protected config, never logged
	CompareSTTProvider    string `json:"compare_stt_provider,omitempty"`
	CompareDeciderModel   string `json:"compare_decider_model,omitempty"`
	ComparePlannerModel   string `json:"compare_planner_model,omitempty"`
	CompareAllowedApps    string `json:"compare_allowed_apps,omitempty"` // comma-separated app whitelist for app proposals

	// Local voice path (M1, docs/luno-produktplan.md). VoiceSTTProvider
	// switches the PTT/wake input between the Gemini/Cloud chain
	// ("gemini", default) and the local chain ("local": speaker gate →
	// Transcribe 2 Nano → name correction). Gemini Live is unaffected
	// and stays the comparison baseline.
	VoiceSTTProvider string `json:"voice_stt_provider"`          // "gemini" (default) or "local"
	LocalSTTBaseURL  string `json:"local_stt_base_url"`          // default http://127.0.0.1:18490
	LocalSTTModel    string `json:"local_stt_model"`             // default cohere-transcribe-2-nano
	LocalSTTCommand  string `json:"local_stt_command,omitempty"` // process adapter instead of HTTP when set
	LocalSTTArgs     string `json:"local_stt_args,omitempty"`    // space-separated args for the command

	// Speaker gate (ECAPA service, optional, only with enrollment).
	SpeakerGateEnabled       bool    `json:"speaker_gate_enabled"`        // default false
	SpeakerGateURL           string  `json:"speaker_gate_url"`            // default http://127.0.0.1:18491
	SpeakerGatePassThreshold float64 `json:"speaker_gate_pass_threshold"` // default 0.35
	SpeakerGateDropThreshold float64 `json:"speaker_gate_drop_threshold"` // default 0.15

	// KnownTerms: extra proper names for the transcript name
	// correction, on top of namefix.DefaultTerms and known app names.
	KnownTerms []string `json:"known_terms,omitempty"`

	// PurchaseThresholdEUR: ab diesem Betrag braucht ein Kauf immer
	// eine ausdrückliche Bestätigung (einstellbar, Onboarding-
	// Entscheidung; das Gate-Verhalten folgt in M3).
	PurchaseThresholdEUR float64 `json:"purchase_threshold_eur"` // default 50

	// NightFlowsEnabled schaltet die Engine-Anbindung von
	// Chrome-Profil-Wechsel (chromeprofile) und Screenshot-Einfügen
	// (clipshot) frei. Standard AUS (Codex P0, 2026-12-19): beide
	// Integrationen sind noch nicht auf echter Windows-Hardware
	// verifiziert (Clipboard CF_DIB, Profilstart); erst nach dem
	// Runtime-Nachweis mit Klaus (3×-Regel) ausdrücklich aktivieren.
	NightFlowsEnabled bool `json:"night_flows_enabled"`

	// FeedbackMode: "overlay", "tts" or "both" (default: overlay
	// always, tone for questions/confirmations/errors).
	FeedbackMode string `json:"feedback_mode,omitempty"`
	// EnrollmentKeepAudio: keep enrollment reference audio locally
	// (default true, deletable any time; Klaus: egal, Standard an).
	EnrollmentKeepAudio bool `json:"enrollment_keep_audio"`

	// Execution & UX
	WakeMode        bool   `json:"wake_mode"` // true = hands-free wake word ("Luno"), false = F9 PTT only
	WakeWord        string `json:"wake_word"` // default "luno"
	DryRun          bool   `json:"dry_run"`
	ShowOverlay     bool   `json:"show_overlay"`
	PrivacyGuard    bool   `json:"privacy_guard"`
	SaveLastClick   bool   `json:"save_last_click"`
	LastClickPath   string `json:"last_click_path,omitempty"`
	AudioDeviceID   int    `json:"audio_device_id"` // -1 = WAVE_MAPPER (Windows default)
	PTTPostRollMs   int    `json:"ptt_post_roll_ms"`
	TakeoverPxDelta int    `json:"takeover_px_delta"`

	// Conversation memory: local chat/goal history so follow-ups resolve
	// against context. Stored next to config.json, never synced.
	ConversationMemory            bool   `json:"conversation_memory"`
	ConversationPath              string `json:"conversation_path,omitempty"`
	ConversationBudgetChars       int    `json:"conversation_budget_chars"`        // hard prompt cap
	ConversationScope             string `json:"conversation_scope"`               // "private" default; keeps work/private apart
	ConversationClarifyTTLSeconds int    `json:"conversation_clarify_ttl_seconds"` // pending clarifying question lifetime
}

// Default returns sensible German-first defaults for Windows 11.
func Default() Config {
	return Config{
		LiveMode:                 "auto",
		GeminiLiveModel:          "models/gemini-4-live",
		STTProvider:              "cf-whisper",
		STTModel:                 "@cf/openai/whisper-large-v3-turbo",
		Language:                 "de",
		ClefModel:                "@cf/cloudflare/clef-2",
		GrounderMaxW:             960,
		GrounderMaxH:             600,
		GrounderQuality:          75,
		PlannerMode:              "auto",
		LocalSelectorMode:        "active",
		OllamaURL:                "http://127.0.0.1:11434",
		OllamaModel:              "qwen2.5:3b",
		CFPlannerModel:           "@cf/meta/llama-3.3-70b-instruct-fp8-fast",
		CompareMode:              false,
		CompareBaseURL:           "http://127.0.0.1:18470/v1",
		CompareModel:             "luno-test",
		CompareTimeoutSeconds:    5,
		VoiceSTTProvider:         "gemini",
		LocalSTTBaseURL:          "http://127.0.0.1:18490",
		LocalSTTModel:            "cohere-transcribe-2-nano",
		SpeakerGateEnabled:       false,
		SpeakerGateURL:           "http://127.0.0.1:18491",
		SpeakerGatePassThreshold: 0.35,
		SpeakerGateDropThreshold: 0.15,
		PurchaseThresholdEUR:     50,
		FeedbackMode:             "both",
		EnrollmentKeepAudio:      true,
		WakeMode:                 true,
		WakeWord:                 "luno",
		DryRun:                   false,
		ShowOverlay:              true,
		PrivacyGuard:             true,
		SaveLastClick:            true,
		AudioDeviceID:            -1,
		PTTPostRollMs:            250,
		TakeoverPxDelta:          22,

		ConversationMemory:            true,
		ConversationBudgetChars:       1200,
		ConversationScope:             "private",
		ConversationClarifyTTLSeconds: 120,
	}
}

// DefaultConfigPath returns %APPDATA%\Sturzflug\config.json.
func DefaultConfigPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return "sturzflug.config.json"
	}
	return filepath.Join(dir, "Sturzflug", "config.json")
}

// ConversationFilePath returns the local conversation-memory file:
// the configured path, or conversation.json next to config.json.
func (c Config) ConversationFilePath() string {
	if strings.TrimSpace(c.ConversationPath) != "" {
		return c.ConversationPath
	}
	return filepath.Join(filepath.Dir(DefaultConfigPath()), "conversation.json")
}

// Load merges Defaults -> config.json -> .env fallback -> process environment variables.
func Load(customPath string) (Config, error) {
	cfg := Default()

	cfgPath := customPath
	if strings.TrimSpace(cfgPath) == "" {
		cfgPath = DefaultConfigPath()
	}
	if data, err := os.ReadFile(cfgPath); err == nil {
		if jErr := json.Unmarshal(data, &cfg); jErr != nil {
			return cfg, jErr
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return cfg, err
	}

	// Read optional .env files (cwd first, then user home) only for missing values.
	envMap := map[string]string{}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		mergeDotEnv(envMap, filepath.Join(home, ".env"))
	}
	mergeDotEnv(envMap, ".env")

	lookup := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(os.Getenv(k)); v != "" {
				return v
			}
		}
		for _, k := range keys {
			if v := strings.TrimSpace(envMap[k]); v != "" {
				return v
			}
		}
		return ""
	}

	if v := lookup("STURZFLUG_CF_ACCOUNT_ID", "CLOUDFLARE_WINDIVE_ACCOUNT_ID", "CLOUDFLARE_ACCOUNT_ID"); v != "" {
		cfg.CloudflareAccountID = v
	}
	if v := lookup("STURZFLUG_CF_TOKEN", "CLOUDFLARE_WINDIVE_AI_TOKEN", "CLOUDFLARE_API_TOKEN"); v != "" {
		cfg.CloudflareToken = v
	}
	if v := lookup("STURZFLUG_LIVE_MODE"); v != "" {
		cfg.LiveMode = v
	}
	if v := lookup("STURZFLUG_GEMINI_API_KEY", "GEMINI_API_KEY"); v != "" {
		cfg.GeminiAPIKey = v
	}
	if v := lookup("STURZFLUG_GEMINI_LIVE_MODEL"); v != "" {
		cfg.GeminiLiveModel = v
	}
	if v := lookup("STURZFLUG_STT_PROVIDER"); v != "" {
		cfg.STTProvider = v
	}
	if v := lookup("STURZFLUG_STT_BASE_URL"); v != "" {
		cfg.STTBaseURL = v
	}
	if v := lookup("STURZFLUG_STT_API_KEY"); v != "" {
		cfg.STTAPIKey = v
	}
	if v := lookup("STURZFLUG_PLANNER_MODE"); v != "" {
		cfg.PlannerMode = v
	}
	if v := lookup("STURZFLUG_OLLAMA_MODEL"); v != "" {
		cfg.OllamaModel = v
	}
	if v := lookup("STURZFLUG_DECIDER_OLLAMA_URL"); v != "" {
		cfg.DeciderOllamaURL = v
	}
	if v := lookup("STURZFLUG_DECIDER_OLLAMA_MODEL"); v != "" {
		cfg.DeciderOllamaModel = v
	}
	if v := lookup("STURZFLUG_PLANNER_OLLAMA_URL"); v != "" {
		cfg.PlannerOllamaURL = v
	}
	if v := lookup("STURZFLUG_PLANNER_OLLAMA_MODEL"); v != "" {
		cfg.PlannerOllamaModel = v
	}
	if v := lookup("STURZFLUG_COMPARE_MODE"); v != "" {
		switch strings.ToLower(v) {
		case "on", "true", "1", "ja":
			cfg.CompareMode = true
		case "off", "false", "0", "nein":
			cfg.CompareMode = false
		}
	}
	if v := lookup("STURZFLUG_COMPARE_BASE_URL"); v != "" {
		cfg.CompareBaseURL = v
	}
	if v := lookup("STURZFLUG_COMPARE_MODEL"); v != "" {
		cfg.CompareModel = v
	}
	if v := lookup("STURZFLUG_COMPARE_TIMEOUT_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.CompareTimeoutSeconds = n
		}
	}
	if v := lookup("STURZFLUG_COMPARE_TOKEN"); v != "" {
		cfg.CompareToken = v
	}
	if v := lookup("STURZFLUG_VOICE_STT_PROVIDER"); v != "" {
		cfg.VoiceSTTProvider = v
	}
	if v := lookup("STURZFLUG_LOCAL_STT_BASE_URL"); v != "" {
		cfg.LocalSTTBaseURL = v
	}
	if v := lookup("STURZFLUG_LOCAL_STT_MODEL"); v != "" {
		cfg.LocalSTTModel = v
	}
	if v := lookup("STURZFLUG_SPEAKER_GATE_ENABLED"); v != "" {
		switch strings.ToLower(v) {
		case "on", "true", "1", "ja":
			cfg.SpeakerGateEnabled = true
		case "off", "false", "0", "nein":
			cfg.SpeakerGateEnabled = false
		}
	}
	if v := lookup("STURZFLUG_SPEAKER_GATE_URL"); v != "" {
		cfg.SpeakerGateURL = v
	}
	if v := lookup("STURZFLUG_CLEF_MODEL"); v != "" {
		cfg.ClefModel = v
	}
	if v := lookup("STURZFLUG_CONVERSATION_MEMORY"); v != "" {
		switch strings.ToLower(v) {
		case "off", "false", "0", "nein":
			cfg.ConversationMemory = false
		case "on", "true", "1", "ja":
			cfg.ConversationMemory = true
		}
	}
	if v := lookup("STURZFLUG_CONVERSATION_SCOPE"); v != "" {
		cfg.ConversationScope = v
	}
	if v := lookup("STURZFLUG_CONVERSATION_CLARIFY_TTL_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.ConversationClarifyTTLSeconds = n
		}
	}

	// Normalize empty fields back to defaults.
	def := Default()
	if strings.TrimSpace(cfg.LiveMode) == "" {
		cfg.LiveMode = def.LiveMode
	}
	if strings.TrimSpace(cfg.GeminiLiveModel) == "" {
		cfg.GeminiLiveModel = def.GeminiLiveModel
	}
	if strings.TrimSpace(cfg.STTProvider) == "" {
		cfg.STTProvider = def.STTProvider
	}
	if strings.TrimSpace(cfg.Language) == "" {
		cfg.Language = def.Language
	}
	if strings.TrimSpace(cfg.ClefModel) == "" {
		cfg.ClefModel = def.ClefModel
	}
	if cfg.GrounderMaxW <= 0 {
		cfg.GrounderMaxW = def.GrounderMaxW
	}
	if cfg.GrounderMaxH <= 0 {
		cfg.GrounderMaxH = def.GrounderMaxH
	}
	if cfg.GrounderQuality < 40 || cfg.GrounderQuality > 95 {
		cfg.GrounderQuality = def.GrounderQuality
	}
	if strings.TrimSpace(cfg.LocalSelectorMode) == "" {
		cfg.LocalSelectorMode = def.LocalSelectorMode
	}
	if strings.TrimSpace(cfg.OllamaURL) == "" {
		cfg.OllamaURL = def.OllamaURL
	}
	if strings.TrimSpace(cfg.OllamaModel) == "" {
		cfg.OllamaModel = def.OllamaModel
	}
	if strings.TrimSpace(cfg.CFPlannerModel) == "" {
		cfg.CFPlannerModel = def.CFPlannerModel
	}
	if strings.TrimSpace(cfg.WakeWord) == "" {
		cfg.WakeWord = def.WakeWord
	}
	if cfg.PTTPostRollMs <= 0 {
		cfg.PTTPostRollMs = def.PTTPostRollMs
	}
	if cfg.TakeoverPxDelta <= 0 {
		cfg.TakeoverPxDelta = def.TakeoverPxDelta
	}
	if cfg.ConversationBudgetChars <= 0 {
		cfg.ConversationBudgetChars = def.ConversationBudgetChars
	}
	if strings.TrimSpace(cfg.ConversationScope) == "" {
		cfg.ConversationScope = def.ConversationScope
	}
	if cfg.ConversationClarifyTTLSeconds <= 0 {
		cfg.ConversationClarifyTTLSeconds = def.ConversationClarifyTTLSeconds
	}
	if strings.TrimSpace(cfg.CompareBaseURL) == "" {
		cfg.CompareBaseURL = def.CompareBaseURL
	}
	cfg.CompareBaseURL = strings.TrimRight(strings.TrimSpace(cfg.CompareBaseURL), "/")
	if strings.TrimSpace(cfg.CompareModel) == "" {
		cfg.CompareModel = def.CompareModel
	}
	if cfg.CompareTimeoutSeconds <= 0 {
		cfg.CompareTimeoutSeconds = def.CompareTimeoutSeconds
	}
	if v := strings.ToLower(strings.TrimSpace(cfg.VoiceSTTProvider)); v != "local" {
		cfg.VoiceSTTProvider = "gemini"
	} else {
		cfg.VoiceSTTProvider = "local"
	}
	if strings.TrimSpace(cfg.LocalSTTBaseURL) == "" {
		cfg.LocalSTTBaseURL = def.LocalSTTBaseURL
	}
	cfg.LocalSTTBaseURL = strings.TrimRight(strings.TrimSpace(cfg.LocalSTTBaseURL), "/")
	if strings.TrimSpace(cfg.LocalSTTModel) == "" {
		cfg.LocalSTTModel = def.LocalSTTModel
	}
	if strings.TrimSpace(cfg.SpeakerGateURL) == "" {
		cfg.SpeakerGateURL = def.SpeakerGateURL
	}
	cfg.SpeakerGateURL = strings.TrimRight(strings.TrimSpace(cfg.SpeakerGateURL), "/")
	if cfg.SpeakerGatePassThreshold <= 0 {
		cfg.SpeakerGatePassThreshold = def.SpeakerGatePassThreshold
	}
	if cfg.SpeakerGateDropThreshold <= 0 || cfg.SpeakerGateDropThreshold >= cfg.SpeakerGatePassThreshold {
		cfg.SpeakerGateDropThreshold = def.SpeakerGateDropThreshold
	}
	if cfg.PurchaseThresholdEUR <= 0 {
		cfg.PurchaseThresholdEUR = def.PurchaseThresholdEUR
	}
	switch strings.ToLower(strings.TrimSpace(cfg.FeedbackMode)) {
	case "overlay", "tts", "both":
		cfg.FeedbackMode = strings.ToLower(strings.TrimSpace(cfg.FeedbackMode))
	default:
		cfg.FeedbackMode = def.FeedbackMode
	}

	return cfg, nil
}

// UseLocalVoicePath reports whether PTT/wake utterances run through
// the local chain (gate → Transcribe 2 → name correction).
func (c Config) UseLocalVoicePath() bool {
	return strings.EqualFold(strings.TrimSpace(c.VoiceSTTProvider), "local")
}

// AudioRoute ist der EINE wirksame Eingabepfad einer Sitzung. Er wird
// vor jeder Aufnahme bestimmt und für Startprüfung, Anzeige, PTT und
// Freihand gleichermaßen verwendet (Codex P0, 2026-12-19: die lokale
// Auswahl konnte übergangen werden — auto + Gemini-Key landete trotz
// voice_stt_provider=local bei Gemini Live, cf-nova3 konnte die
// lokale Auswahl im Freihandmodus ersetzen).
type AudioRoute int

const (
	// RouteClassic: klassische Pipeline mit cfg.STTProvider.
	RouteClassic AudioRoute = iota
	// RouteGeminiLive: natives Gemini Live (Audio geht an Google).
	RouteGeminiLive
	// RouteLocal: lokale Kette (Gate → Transcribe 2 → Namenskorrektur).
	// Kein Audio verlässt den Rechner; ein Cloud-Fallback existiert
	// auf dieser Route nicht — bei STT-Ausfall bricht die Erkennung
	// ab statt auszuweichen.
	RouteLocal
)

func (r AudioRoute) String() string {
	switch r {
	case RouteGeminiLive:
		return "gemini-live"
	case RouteLocal:
		return "lokal"
	default:
		return "klassisch"
	}
}

// AudioRoute bestimmt den wirksamen Eingabepfad und meldet
// widersprüchliche Auswahl als Fehler, statt still einen anderen
// Pfad zu nehmen: Lokale Auswahl + Gemini Live ist ein Konflikt
// (Live-Modus auf "off"/"classic" setzen), kein Fallback.
func (c Config) AudioRoute() (AudioRoute, error) {
	if c.UseLocalVoicePath() {
		if c.UseGeminiLive() {
			return RouteClassic, errors.New("widersprüchliche Audio-Auswahl: voice_stt_provider=local, aber Gemini Live ist aktiv (live_mode/GEMINI_API_KEY) — live_mode auf \"off\" oder \"classic\" setzen, damit kein Audio in die Cloud geht")
		}
		return RouteLocal, nil
	}
	if c.UseGeminiLive() {
		return RouteGeminiLive, nil
	}
	return RouteClassic, nil
}

// ClassicRealtimeStream meldet, ob der klassische Freihandmodus den
// Cloudflare-Echtzeit-Stream (cf-nova3) nutzen darf. Bei lokaler
// Auswahl ist der Stream IMMER aus: Transkripte kämen sonst direkt
// aus der Cloud und würden die lokale Kette umgehen.
func (c Config) ClassicRealtimeStream() bool {
	return c.WakeMode && c.STTProvider == "cf-nova3" && c.HasCloudflare() && !c.UseLocalVoicePath()
}

// LocalSTTCommandArgs splits the configured process-adapter args.
func (c Config) LocalSTTCommandArgs() []string {
	if strings.TrimSpace(c.LocalSTTCommand) == "" {
		return nil
	}
	return strings.Fields(c.LocalSTTArgs)
}

// DeciderOllama returns the endpoint/model for the fast action selector,
// falling back to the shared Ollama settings.
func (c Config) DeciderOllama() (url, model string) {
	url, model = c.OllamaURL, c.OllamaModel
	if strings.TrimSpace(c.DeciderOllamaURL) != "" {
		url = c.DeciderOllamaURL
	}
	if strings.TrimSpace(c.DeciderOllamaModel) != "" {
		model = c.DeciderOllamaModel
	}
	return url, model
}

// PlannerOllama returns the endpoint/model for the task planner,
// falling back to the shared Ollama settings.
func (c Config) PlannerOllama() (url, model string) {
	url, model = c.OllamaURL, c.OllamaModel
	if strings.TrimSpace(c.PlannerOllamaURL) != "" {
		url = c.PlannerOllamaURL
	}
	if strings.TrimSpace(c.PlannerOllamaModel) != "" {
		model = c.PlannerOllamaModel
	}
	return url, model
}

// CompareTimeout is the per-request timeout for the comparison adapter.
func (c Config) CompareTimeout() time.Duration {
	if c.CompareTimeoutSeconds <= 0 {
		return 5 * time.Second
	}
	return time.Duration(c.CompareTimeoutSeconds) * time.Second
}

// CompareApps parses the comparison app whitelist.
func (c Config) CompareApps() []string {
	var out []string
	for _, p := range strings.Split(c.CompareAllowedApps, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return []string{"Chrome", "Excel", "Outlook"}
	}
	return out
}

// Save writes the configuration to disk with restrictive user permissions.
func Save(cfg Config, customPath string) (string, error) {
	cfgPath := customPath
	if strings.TrimSpace(cfgPath) == "" {
		cfgPath = DefaultConfigPath()
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		return "", err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		return "", err
	}
	return cfgPath, nil
}

// HasCloudflare returns true when both AccountID (32 hex chars) and Token are configured.
func (c Config) HasCloudflare() bool {
	return IsValidAccountID(c.CloudflareAccountID) && strings.TrimSpace(c.CloudflareToken) != ""
}

// HasGemini returns true when a Gemini API key is configured for native Gemini Live mode.
func (c Config) HasGemini() bool {
	return strings.TrimSpace(c.GeminiAPIKey) != ""
}

// UseGeminiLive reports whether Sturzflug should start in native multimodal Gemini Live mode.
func (c Config) UseGeminiLive() bool {
	switch strings.ToLower(strings.TrimSpace(c.LiveMode)) {
	case "gemini", "live", "on":
		return c.HasGemini()
	case "off", "cloudflare", "classic":
		return false
	default: // "auto": prefer native Gemini Live whenever GEMINI_API_KEY is available
		return c.HasGemini()
	}
}

// IsValidAccountID validates a 32-character hexadecimal Cloudflare account ID.
func IsValidAccountID(id string) bool {
	id = strings.TrimSpace(id)
	if len(id) != 32 {
		return false
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')) {
			return false
		}
	}
	return true
}

func mergeDotEnv(dst map[string]string, path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:eq])
		v := strings.TrimSpace(line[eq+1:])
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		if k != "" && v != "" {
			dst[k] = v
		}
	}
}
