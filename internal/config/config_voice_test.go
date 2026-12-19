package config

import (
	"os"
	"path/filepath"
	"testing"
)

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
