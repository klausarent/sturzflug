package planner

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// pickOllamaModel chooses an installed model when the configured one
// is missing (Ollama HTTP 404). Measured 2026-12-18 on strategiert-1:
// only qwen3:14b installed, config asked for qwen2.5:3b, so every
// planner fallback failed with 404. Prefer a qwen model (the prompts
// are tuned for it), else the first installed model.
func pickOllamaModel(names []string, preferred string) string {
	for _, n := range names {
		if n == preferred {
			return n
		}
	}
	for _, n := range names {
		if strings.HasPrefix(strings.ToLower(n), "qwen") {
			return n
		}
	}
	if len(names) > 0 {
		return names[0]
	}
	return ""
}

// discoverOllamaModel lists installed models via /api/tags and picks
// a usable one. Only model names are read, never any other data.
func discoverOllamaModel(ctx context.Context, client *http.Client, baseURL, preferred string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		strings.TrimRight(baseURL, "/")+"/api/tags", nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Ollama /api/tags HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	names := make([]string, 0, len(parsed.Models))
	for _, m := range parsed.Models {
		names = append(names, m.Name)
	}
	picked := pickOllamaModel(names, preferred)
	if picked == "" {
		return "", fmt.Errorf("kein Ollama-Modell installiert (gesucht: %s)", preferred)
	}
	return picked, nil
}
