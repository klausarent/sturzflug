package config

import (
	"os"
	"path/filepath"
	"testing"
)

// Codex P0: Die lokale STT-Auswahl ist verbindlich. Matrix über
// Auswahl × Cloud-Zugang: lokal gewinnt immer oder der Start wird
// als Konflikt abgelehnt; kein Pfad darf still in die Cloud wechseln.
func TestAudioRouteBinding(t *testing.T) {
	const cfAccount = "0123456789abcdef0123456789abcdef"
	cases := []struct {
		name    string
		cfg     Config
		want    AudioRoute
		wantErr bool
	}{
		{"lokal ohne Cloud", Config{VoiceSTTProvider: "local", LiveMode: "off"}, RouteLocal, false},
		{"lokal mit Gemini-Key aber live off", Config{VoiceSTTProvider: "local", LiveMode: "off", GeminiAPIKey: "k"}, RouteLocal, false},
		{"lokal + auto + Gemini-Key = Konflikt", Config{VoiceSTTProvider: "local", LiveMode: "auto", GeminiAPIKey: "k"}, RouteClassic, true},
		{"lokal + live gemini = Konflikt", Config{VoiceSTTProvider: "local", LiveMode: "gemini", GeminiAPIKey: "k"}, RouteClassic, true},
		{"gemini auto mit Key", Config{VoiceSTTProvider: "gemini", LiveMode: "auto", GeminiAPIKey: "k"}, RouteGeminiLive, false},
		{"gemini Auswahl ohne Key = klassisch", Config{VoiceSTTProvider: "gemini", LiveMode: "auto"}, RouteClassic, false},
		{"klassisch cf", Config{VoiceSTTProvider: "gemini", LiveMode: "off", STTProvider: "cf-nova3", CloudflareAccountID: cfAccount, CloudflareToken: "t"}, RouteClassic, false},
	}
	for _, c := range cases {
		got, err := c.cfg.AudioRoute()
		if c.wantErr {
			if err == nil {
				t.Errorf("%s: Konflikt muss als Fehler gemeldet werden, got Route %s", c.name, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s: Route = %s, %v; want %s", c.name, got, err, c.want)
		}
	}
}

// Der cf-nova3-Echtzeit-Stream darf die lokale Auswahl nie ersetzen.
func TestClassicRealtimeStreamNeverLocal(t *testing.T) {
	const cfAccount = "0123456789abcdef0123456789abcdef"
	base := Config{WakeMode: true, STTProvider: "cf-nova3", CloudflareAccountID: cfAccount, CloudflareToken: "t"}
	if !base.ClassicRealtimeStream() {
		t.Fatal("cf-nova3 + Cloudflare + Freihand muss den Stream erlauben (klassische Route)")
	}
	local := base
	local.VoiceSTTProvider = "local"
	if local.ClassicRealtimeStream() {
		t.Fatal("bei lokaler Auswahl muss der Cloud-Stream aus sein (null Cloud-Audio)")
	}
	ptt := base
	ptt.WakeMode = false
	if ptt.ClassicRealtimeStream() {
		t.Fatal("ohne Freihand kein Echtzeit-Stream")
	}
}

// Codex P0: Chrome-Profil-/Clipboard-Integration bleibt ohne
// Runtime-Nachweis standardmäßig deaktiviert.
func TestNightFlowsDefaultOff(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "gibtsnicht.json"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.NightFlowsEnabled {
		t.Fatal("NightFlowsEnabled muss per Default aus sein")
	}
	if (Config{}).NightFlowsEnabled {
		t.Fatal("Zero-Config darf NightFlows nicht aktivieren")
	}
}

func TestVoicePathDefaults(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "gibtsnicht.json"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.VoiceSTTProvider != "gemini" || cfg.UseLocalVoicePath() {
		t.Fatalf("Default muss gemini sein: %q", cfg.VoiceSTTProvider)
	}
	if cfg.LocalSTTBaseURL != "http://127.0.0.1:18490" || cfg.LocalSTTModel != "cohere-transcribe-2-nano" {
		t.Fatalf("Lokale STT-Defaults falsch: %q %q", cfg.LocalSTTBaseURL, cfg.LocalSTTModel)
	}
	if cfg.SpeakerGateEnabled || cfg.SpeakerGateURL != "http://127.0.0.1:18491" {
		t.Fatalf("Gate-Defaults falsch: %v %q", cfg.SpeakerGateEnabled, cfg.SpeakerGateURL)
	}
	if cfg.SpeakerGatePassThreshold != 0.35 || cfg.SpeakerGateDropThreshold != 0.15 {
		t.Fatalf("Gate-Schwellen falsch: %v %v", cfg.SpeakerGatePassThreshold, cfg.SpeakerGateDropThreshold)
	}
	if cfg.PurchaseThresholdEUR != 50 {
		t.Fatalf("Kaufschwelle Default 50 erwartet: %v", cfg.PurchaseThresholdEUR)
	}
}

func TestVoicePathEnvAndFileSwitch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"voice_stt_provider":"local","speaker_gate_enabled":true,"known_terms":["Paperclip"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.UseLocalVoicePath() || !cfg.SpeakerGateEnabled || len(cfg.KnownTerms) != 1 {
		t.Fatalf("Datei-Umschaltung falsch: %+v", cfg)
	}

	t.Setenv("STURZFLUG_VOICE_STT_PROVIDER", "gemini")
	cfg2, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg2.UseLocalVoicePath() {
		t.Fatal("Env muss die Datei überschreiben")
	}

	t.Setenv("STURZFLUG_VOICE_STT_PROVIDER", "quatsch")
	cfg3, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg3.VoiceSTTProvider != "gemini" {
		t.Fatalf("unbekannter Wert muss auf gemini normalisiert werden: %q", cfg3.VoiceSTTProvider)
	}
}
