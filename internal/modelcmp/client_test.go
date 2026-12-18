package modelcmp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// mockServer replicates 06-Mock.py behavior for offline tests.
func mockServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"luno-test","object":"model"}]}`))
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad", 400)
			return
		}
		if req.Model != "luno-test" {
			http.Error(w, `{"error":"unknown model"}`, 404)
			return
		}
		// The system message must be exactly the frozen contract prompt,
		// and the user message must contain only the input object.
		if len(req.Messages) != 2 || req.Messages[0].Content != SystemPrompt {
			http.Error(w, "system prompt mismatch", 400)
			return
		}
		var in Input
		if err := json.Unmarshal([]byte(req.Messages[1].Content), &in); err != nil {
			http.Error(w, "bad input", 400)
			return
		}
		if strings.Contains(req.Messages[1].Content, "expected") || strings.Contains(req.Messages[1].Content, "DE0") {
			http.Error(w, "leaked test metadata", 400)
			return
		}
		action, target := "none", ""
		allowed := false
		for _, e := range in.Elements {
			if e.ID == "a" && e.Name == "Chatbox" {
				allowed = true
			}
		}
		if in.Utterance == "Klicke in die Chatbox" && allowed {
			action, target = "click", "a"
		} else if in.Utterance == "Stopp" {
			action = "stop"
		}
		result := fmt.Sprintf(`{"action":%q,"target":%q,"text":""}`, action, target)
		if in.Utterance == "MOCK_BAD_JSON" {
			result = "{"
		}
		if in.Utterance == "MOCK_BAD_TARGET" {
			result = `{"action":"click","target":"unknown","text":""}`
		}
		out, _ := json.Marshal(map[string]any{
			"model": "luno-test",
			"choices": []map[string]any{
				{"index": 0, "message": map[string]string{"role": "assistant", "content": result}, "finish_reason": "stop"},
			},
		})
		_, _ = w.Write(out)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func chatboxInput(u string) Input {
	return Input{Utterance: u, App: "Test", Elements: []Element{{ID: "a", Role: "Edit", Name: "Chatbox"}}}
}

func TestDecideAgainstMock(t *testing.T) {
	srv := mockServer(t)
	c, err := New(Options{BaseURL: srv.URL + "/v1", Model: "luno-test", AllowedApps: []string{"Chrome", "Excel", "Outlook"}})
	if err != nil {
		t.Fatal(err)
	}
	g := NewGuard()

	ids, err := c.Models(context.Background())
	if err != nil || len(ids) != 1 || ids[0] != "luno-test" {
		t.Fatalf("models: %v %v", ids, err)
	}

	p, err := c.Decide(context.Background(), g, g.Bind(1, "Test"), chatboxInput("Klicke in die Chatbox"))
	if err != nil || p.Action != "click" || p.Target != "a" {
		t.Fatalf("DE091: %+v %v", p, err)
	}
	p, err = c.Decide(context.Background(), g, g.Bind(2, "Desktop"), Input{Utterance: "Stopp", App: "Desktop"})
	if err != nil || p.Action != "stop" {
		t.Fatalf("DE081: %+v %v", p, err)
	}
	p, err = c.Decide(context.Background(), g, g.Bind(3, "Chrome"), Input{Utterance: "Geh zurück", App: "Chrome"})
	if err != nil || p.Action != "none" {
		t.Fatalf("default none: %+v %v", p, err)
	}
}

func TestDecideErrors(t *testing.T) {
	srv := mockServer(t)
	c, _ := New(Options{BaseURL: srv.URL + "/v1", Model: "luno-test"})
	g := NewGuard()

	_, err := c.Decide(context.Background(), g, g.Bind(1, "Test"), chatboxInput("MOCK_BAD_JSON"))
	if ce, ok := err.(*Error); !ok || ce.Code != ErrCodeBadJSON {
		t.Fatalf("MOCK_BAD_JSON: %v", err)
	}
	_, err = c.Decide(context.Background(), g, g.Bind(2, "Test"), chatboxInput("MOCK_BAD_TARGET"))
	if ce, ok := err.(*Error); !ok || ce.Code != ErrCodeBadTarget {
		t.Fatalf("MOCK_BAD_TARGET: %v", err)
	}

	bad, _ := New(Options{BaseURL: srv.URL + "/v1", Model: "gibts-nicht"})
	_, err = bad.Decide(context.Background(), g, g.Bind(3, "Test"), chatboxInput("Stopp"))
	if ce, ok := err.(*Error); !ok || ce.Code != ErrCodeNoModel {
		t.Fatalf("unknown model: %v", err)
	}
}

func TestDecideStaleBinding(t *testing.T) {
	srv := mockServer(t)
	c, _ := New(Options{BaseURL: srv.URL + "/v1", Model: "luno-test"})
	g := NewGuard()
	b := g.Bind(1, "Test")
	g.Invalidate() // stop / new utterance / window change
	_, err := c.Decide(context.Background(), g, b, chatboxInput("Stopp"))
	if ce, ok := err.(*Error); !ok || ce.Code != ErrCodeStale {
		t.Fatalf("stale: %v", err)
	}
}

func TestDecideTimeoutNoRetry(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"action\":\"none\",\"target\":\"\",\"text\":\"\"}"}}]}`))
	}))
	defer srv.Close()
	c, _ := New(Options{BaseURL: srv.URL + "/v1", Model: "luno-test", Timeout: 50 * time.Millisecond})
	g := NewGuard()
	_, err := c.Decide(context.Background(), g, g.Bind(1, "Test"), Input{Utterance: "Stopp"})
	if ce, ok := err.(*Error); !ok || ce.Code != ErrCodeTimeout {
		t.Fatalf("timeout: %v", err)
	}
	if calls != 1 {
		t.Fatalf("keine Wiederholung erwartet, calls=%d", calls)
	}
}

func TestValidateProposalStrict(t *testing.T) {
	in := chatboxInput("x")
	apps := map[string]bool{"Chrome": true}
	cases := []struct {
		content string
		code    string
	}{
		{`{"action":"click","target":"a","text":""}`, ""},
		{`{"action":"click","target":"a","text":"","extra":1}`, ErrCodeExtraField},
		{`{"action":"delete","target":"","text":""}`, ErrCodeBadAction},
		{`{"action":"click","target":"zzz","text":""}`, ErrCodeBadTarget},
		{`{"action":"app","target":"Word","text":""}`, ErrCodeBadTarget},
		{`{"action":"app","target":"Chrome","text":""}`, ""},
		{`{"action":"scroll","target":"sideways","text":""}`, ErrCodeBadTarget},
		{`{"action":"scroll","target":"down","text":""}`, ""},
		{`{"action":"back","target":"a","text":""}`, ErrCodeBadTarget},
		{`{"action":"click","target":"a","text":"Hallo"}`, ErrCodeBadText},
		{`{"action":"type","target":"a","text":"Hallo"}`, ""},
		{`{`, ErrCodeBadJSON},
		{`{"action":"none","target":"","text":""} {"x":1}`, ErrCodeBadJSON},
		{``, ErrCodeBadJSON},
	}
	for _, tc := range cases {
		_, err := ValidateProposal(tc.content, in, apps)
		if tc.code == "" {
			if err != nil {
				t.Errorf("%s: unerwarteter Fehler %v", tc.content, err)
			}
			continue
		}
		ce, ok := err.(*Error)
		if !ok || ce.Code != tc.code {
			t.Errorf("%s: got %v, want code %s", tc.content, err, tc.code)
		}
	}
}

func TestGateLockedInCompareMode(t *testing.T) {
	g := Gate{CompareMode: true}
	for _, a := range []string{"click", "type", "app", "scroll", "back", "new_tab", "none", "stop"} {
		if err := g.Execute(Proposal{Action: a}); err == nil {
			t.Errorf("Vergleichsmodus muss %s sperren", a)
		}
	}
	if err := (Gate{CompareMode: false}).Execute(Proposal{Action: "click", Target: "a"}); err != nil {
		t.Errorf("außerhalb des Vergleichsmodus entscheidet die Engine, nicht das Gate: %v", err)
	}
}
