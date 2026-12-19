package stt

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/klausarent/sturzflug/internal/speakergate"
)

// StreamEvent represents a live partial (IsFinal=false), finalized segment (IsFinal=true),
// utterance boundary (SpeechFinal=true), or reconnect reset (Reset=true) from WebSocket ASR.
type StreamEvent struct {
	Transcript  string
	IsFinal     bool
	SpeechFinal bool
	Reset       bool
	Confidence  float64
	ReceivedAt  time.Time
	// Gate/GateSet: Sprecher-Gate-Bewertung genau dieser Äußerung,
	// wenn sie lokal transkribiert wurde (Wake-Pfad). Stream-Events
	// aus der Cloud tragen keine Bewertung.
	Gate    speakergate.Assessment
	GateSet bool
}

// StreamClient maintains a persistent WebSocket to Cloudflare Workers AI @cf/deepgram/nova-3
// with interim_results=true so Sturzflug can act while the user is still speaking (Skydive-style).
type StreamClient struct {
	accountID string
	token     string
	language  string
	events    chan StreamEvent
}

// NewStreamClient creates a persistent live-streaming STT client.
func NewStreamClient(accountID, token, language string) *StreamClient {
	if strings.TrimSpace(language) == "" {
		language = "de"
	}
	return &StreamClient{
		accountID: strings.TrimSpace(accountID),
		token:     strings.TrimSpace(token),
		language:  strings.TrimSpace(language),
		events:    make(chan StreamEvent, 64),
	}
}

// Events returns the live channel of partial and final transcripts.
func (s *StreamClient) Events() <-chan StreamEvent {
	return s.events
}

// Run streams PCM16 16kHz mono chunks from pcmCh to Cloudflare Nova-3 over WebSocket
// and automatically reconnects if the connection drops, until ctx is cancelled.
func (s *StreamClient) Run(ctx context.Context, pcmCh <-chan []byte) {
	backoff := 500 * time.Millisecond
	for {
		if ctx.Err() != nil {
			return
		}
		startedAt := time.Now()
		err := s.runOnce(ctx, pcmCh)
		if ctx.Err() != nil {
			return
		}
		// Reset backoff if the previous connection stayed healthy.
		if time.Since(startedAt) > 5*time.Second {
			backoff = 500 * time.Millisecond
		}
		if err != nil {
			if strings.Contains(err.Error(), "429") {
				if backoff < 2500*time.Millisecond {
					backoff = 2500 * time.Millisecond
				}
				fmt.Printf("[STREAM] Cloudflare-Limit (429) — warte %.1fs vor Neuverbindung...\n", backoff.Seconds())
			} else {
				fmt.Printf("[STREAM] Verbindung getrennt (%v) — verbinde neu...\n", err)
			}
		}
		// Flush stale audio chunks and tell the engine to discard unfinished segment buffers on reconnect.
		drainPCM(pcmCh)
		s.pushEvent(ctx, StreamEvent{Reset: true, ReceivedAt: time.Now()})
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 10*time.Second {
			backoff *= 2
		}
	}
}

func (s *StreamClient) runOnce(ctx context.Context, pcmCh <-chan []byte) error {
	endpoint := fmt.Sprintf(
		"wss://api.cloudflare.com/client/v4/accounts/%s/ai/run/@cf/deepgram/nova-3?encoding=linear16&sample_rate=16000&channels=1&language=%s&interim_results=true&endpointing=250&smart_format=true",
		s.accountID, s.language,
	)

	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	conn, _, err := websocket.Dial(dialCtx, endpoint, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Authorization": []string{"Bearer " + s.token},
		},
	})
	cancel()
	if err != nil {
		return fmt.Errorf("WebSocket Dial fehlgeschlagen: %w", err)
	}
	conn.SetReadLimit(512 * 1024)
	defer conn.Close(websocket.StatusNormalClosure, "shutdown")

	fmt.Println("[STREAM] Live-WebSocket verbunden (Echtzeit-Erkennung aktiv — reagiert schon während des Sprechens)")

	subCtx, subCancel := context.WithCancel(ctx)
	defer subCancel()

	errCh := make(chan error, 2)

	// Writer goroutine: pumps 80ms PCM16 chunks into the live socket + periodic keepalive
	go func() {
		keepAlive := time.NewTicker(8 * time.Second)
		defer keepAlive.Stop()
		for {
			select {
			case <-subCtx.Done():
				return
			case chunk, ok := <-pcmCh:
				if !ok {
					errCh <- nil
					return
				}
				if len(chunk) == 0 {
					continue
				}
				wCtx, wCancel := context.WithTimeout(subCtx, 3*time.Second)
				err := conn.Write(wCtx, websocket.MessageBinary, chunk)
				wCancel()
				if err != nil {
					errCh <- err
					return
				}
			case <-keepAlive.C:
				wCtx, wCancel := context.WithTimeout(subCtx, 2*time.Second)
				err := conn.Write(wCtx, websocket.MessageText, []byte(`{"type":"KeepAlive"}`))
				wCancel()
				if err != nil {
					errCh <- err
					return
				}
			}
		}
	}()

	// Reader goroutine: parses live interim & final transcripts immediately
	go func() {
		for {
			_, data, err := conn.Read(subCtx)
			if err != nil {
				errCh <- err
				return
			}
			var msg struct {
				Type        string `json:"type"`
				IsFinal     bool   `json:"is_final"`
				SpeechFinal bool   `json:"speech_final"`
				Channel     struct {
					Alternatives []struct {
						Transcript string  `json:"transcript"`
						Confidence float64 `json:"confidence"`
					} `json:"alternatives"`
				} `json:"channel"`
			}
			if err := json.Unmarshal(data, &msg); err != nil {
				continue
			}
			if msg.Type != "Results" || len(msg.Channel.Alternatives) == 0 {
				continue
			}
			alt := msg.Channel.Alternatives[0]
			txt := strings.TrimSpace(alt.Transcript)
			if txt == "" && !msg.SpeechFinal {
				continue
			}
			ev := StreamEvent{
				Transcript:  txt,
				IsFinal:     msg.IsFinal,
				SpeechFinal: msg.SpeechFinal,
				Confidence:  alt.Confidence,
				ReceivedAt:  time.Now(),
			}
			s.pushEvent(subCtx, ev)
		}
	}()

	err = <-errCh
	subCancel()
	return err
}

// pushEvent guarantees final/speech_final/reset events are NEVER dropped in favor of interims.
func (s *StreamClient) pushEvent(ctx context.Context, ev StreamEvent) {
	if ev.IsFinal || ev.SpeechFinal || ev.Reset {
		select {
		case s.events <- ev:
		case <-ctx.Done():
		}
		return
	}
	// Interims are best-effort: never evict a queued final event!
	select {
	case s.events <- ev:
	default:
	}
}

func drainPCM(pcmCh <-chan []byte) {
	for {
		select {
		case _, ok := <-pcmCh:
			if !ok {
				return
			}
		default:
			return
		}
	}
}
