package planner

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPickOllamaModel(t *testing.T) {
	cases := []struct {
		names     []string
		preferred string
		want      string
	}{
		{[]string{"qwen3:14b"}, "qwen2.5:3b", "qwen3:14b"}, // measured on strategiert-1
		{[]string{"llama3:8b", "qwen2.5:3b"}, "qwen2.5:3b", "qwen2.5:3b"},
		{[]string{"llama3:8b"}, "qwen2.5:3b", "llama3:8b"},
		{nil, "qwen2.5:3b", ""},
	}
	for _, c := range cases {
		if got := pickOllamaModel(c.names, c.preferred); got != c.want {
			t.Errorf("pickOllamaModel(%v,%q)=%q want %q", c.names, c.preferred, got, c.want)
		}
	}
}

// Planner must survive a missing configured model: 404 on first
// /api/chat, discover installed model, retry once, succeed.
func TestPlannerOllamaModelDiscoveryRetry(t *testing.T) {
	var chatModels []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_, _ = w.Write([]byte(`{"models":[{"name":"qwen3:14b"}]}`))
		case "/api/chat":
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), `"model":"qwen3:14b"`) {
				chatModels = append(chatModels, "qwen3:14b")
				_, _ = w.Write([]byte(`{"message":{"content":"[{\"op\":\"hotkey\",\"keys\":[\"ctrl\",\"t\"]}]"}}`))
			} else {
				chatModels = append(chatModels, "other")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":"model not found"}`))
			}
		}
	}))
	defer srv.Close()
	p := New(Options{Mode: "ollama", OllamaURL: srv.URL, OllamaModel: "qwen2.5:3b"})
	steps, provider, err := p.PlanWithScreen(context.Background(), "neuer Tab", "Aktives Fenster: edge", "")
	if err != nil {
		t.Fatalf("PlanWithScreen: %v", err)
	}
	if provider != "ollama" || len(steps) != 1 || steps[0].Op != "hotkey" {
		t.Fatalf("steps=%v provider=%q", steps, provider)
	}
	if len(chatModels) != 2 || chatModels[1] != "qwen3:14b" {
		t.Fatalf("chatModels=%v, want retry with discovered model", chatModels)
	}
	// Second call must reuse the discovered model (no extra 404).
	chatModels = nil
	if _, _, err := p.PlanWithScreen(context.Background(), "neuer Tab", "Aktives Fenster: edge", ""); err != nil {
		t.Fatal(err)
	}
	if len(chatModels) != 1 || chatModels[0] != "qwen3:14b" {
		t.Fatalf("second call chatModels=%v, want cached discovered model", chatModels)
	}
}
