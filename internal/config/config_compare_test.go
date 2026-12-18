package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCompareDefaultsOff(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CompareMode {
		t.Error("Vergleichsmodus muss standardmäßig AUS sein")
	}
	if cfg.CompareBaseURL != "http://127.0.0.1:18470/v1" {
		t.Errorf("Basis-URL: %q", cfg.CompareBaseURL)
	}
	if cfg.CompareTimeout() != 5*time.Second {
		t.Errorf("Timeout: %v", cfg.CompareTimeout())
	}
	if len(cfg.CompareApps()) != 3 {
		t.Errorf("Apps: %v", cfg.CompareApps())
	}
}

func TestDeciderPlannerSplitFallback(t *testing.T) {
	cfg := Default()
	u, m := cfg.DeciderOllama()
	if u != cfg.OllamaURL || m != cfg.OllamaModel {
		t.Fatalf("Fallback Entscheider: %s %s", u, m)
	}
	cfg.DeciderOllamaModel = "qwen3.5:4b"
	cfg.PlannerOllamaURL = "http://127.0.0.1:11435"
	_, m = cfg.DeciderOllama()
	if m != "qwen3.5:4b" {
		t.Fatalf("Entscheider-Modell: %s", m)
	}
	pu, pm := cfg.PlannerOllama()
	if pu != "http://127.0.0.1:11435" || pm != cfg.OllamaModel {
		t.Fatalf("Planer: %s %s", pu, pm)
	}
}

func TestCompareConfigFromFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	raw := []byte(`{"compare_mode":true,"compare_base_url":"http://127.0.0.1:18471/v1/","compare_model":"server-modell","compare_timeout_seconds":9,"compare_allowed_apps":"Chrome, Excel"}`)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.CompareMode || cfg.CompareModel != "server-modell" {
		t.Fatalf("cfg: %+v", cfg)
	}
	if cfg.CompareBaseURL != "http://127.0.0.1:18471/v1" {
		t.Errorf("Trailing Slash muss weg: %q", cfg.CompareBaseURL)
	}
	if cfg.CompareTimeout() != 9*time.Second {
		t.Errorf("Timeout: %v", cfg.CompareTimeout())
	}
	if apps := cfg.CompareApps(); len(apps) != 2 || apps[1] != "Excel" {
		t.Errorf("Apps: %v", apps)
	}
}
