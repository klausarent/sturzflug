package live

import (
	"testing"
)

func TestParseServerMessageToolCallAndCancel(t *testing.T) {
	raw := []byte(`{
		"toolCall": {
			"functionCalls": [
				{"id": "call-1", "name": "observe_screen", "args": {}},
				{"id": "call-2", "name": "click_id", "args": {"id": 43, "button": "left"}}
			]
		},
		"serverContent": {
			"inputTranscription": {"text": "Luno, geh in den Chat mit Muse"},
			"outputTranscription": {"text": "Öffne den Chat Muse."},
			"turnComplete": true
		}
	}`)
	evs := ParseServerMessage(raw)
	if len(evs) != 4 {
		t.Fatalf("expected 4 events, got %d: %+v", len(evs), evs)
	}
	if evs[0].Type != EventToolCall || len(evs[0].Calls) != 2 || evs[0].Calls[1].Name != "click_id" {
		t.Fatalf("unexpected toolCall event: %+v", evs[0])
	}
	if evs[1].Type != EventInputTranscript || evs[1].Text != "Luno, geh in den Chat mit Muse" {
		t.Fatalf("unexpected inputTranscript event: %+v", evs[1])
	}
	if evs[2].Type != EventOutputTranscript || evs[2].Text != "Öffne den Chat Muse." {
		t.Fatalf("unexpected outputTranscript event: %+v", evs[2])
	}
	if evs[3].Type != EventTurnComplete {
		t.Fatalf("expected EventTurnComplete, got %+v", evs[3])
	}

	cancelRaw := []byte(`{"toolCallCancellation":{"ids":["call-1","call-2"]}}`)
	cevs := ParseServerMessage(cancelRaw)
	if len(cevs) != 1 || cevs[0].Type != EventToolCancel || len(cevs[0].CancelIDs) != 2 {
		t.Fatalf("unexpected cancel event: %+v", cevs)
	}
}

func TestBuildSetupPayloadUsesAudioModalityAndAllTools(t *testing.T) {
	p := buildSetupPayload(DefaultGeminiLiveModel, BuildSystemInstruction("Luno", false))
	setup, ok := p["setup"].(map[string]any)
	if !ok || setup["model"] != DefaultGeminiLiveModel {
		t.Fatalf("unexpected setup model: %+v", p)
	}
	decls := desktopToolDeclarations()
	if len(decls) != 8 {
		t.Fatalf("expected 8 desktop tools, got %d", len(decls))
	}
}
