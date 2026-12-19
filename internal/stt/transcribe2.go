package stt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Transcriber is the narrow STT interface the local voice path uses.
// The existing Client (Cloudflare/OpenAI-compat) and the Transcribe 2
// adapters below all satisfy it, so the engine can switch providers
// by configuration without touching the audio pipeline.
type Transcriber interface {
	Transcribe(ctx context.Context, wav []byte) (Result, error)
}

// Compile-time proof that the classic client fits the interface.
var _ Transcriber = (*Client)(nil)

// Transcribe2Options configures the local Cohere Transcribe 2 service
// (tools/stt-server, Loopback). No cloud endpoint is ever contacted.
type Transcribe2Options struct {
	BaseURL    string // e.g. http://127.0.0.1:18490 (no trailing slash)
	Model      string // informational, sent for logging on the server
	Timeout    time.Duration
	HTTPClient *http.Client
}

// Transcribe2Client talks HTTP to the local Transcribe 2 service:
// POST /transcribe with the raw WAV body, answer {"text": "..."}.
type Transcribe2Client struct {
	base   string
	model  string
	client *http.Client
}

var _ Transcriber = (*Transcribe2Client)(nil)

func NewTranscribe2Client(opts Transcribe2Options) *Transcribe2Client {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = "http://127.0.0.1:18490"
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	hc := opts.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: timeout}
	}
	return &Transcribe2Client{base: base, model: opts.Model, client: hc}
}

// Health reports whether the local service answers on /health.
func (c *Transcribe2Client) Health(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/health", nil)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("lokaler STT-Dienst nicht erreichbar: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("lokaler STT-Dienst meldet HTTP %d", resp.StatusCode)
	}
	return nil
}

// Transcribe sends one WAV utterance (16 kHz mono) to the service.
func (c *Transcribe2Client) Transcribe(ctx context.Context, wav []byte) (Result, error) {
	if len(wav) < 44 {
		return Result{}, errors.New("ungültiges WAV-Audio")
	}
	t0 := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/transcribe", bytes.NewReader(wav))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", "audio/wav")
	if c.model != "" {
		req.Header.Set("X-Luno-Model", c.model)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("lokaler STT-Dienst nicht erreichbar: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if resp.StatusCode != http.StatusOK {
		return Result{}, fmt.Errorf("Transcribe 2 HTTP %d: %s", resp.StatusCode, compactBody(raw))
	}
	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return Result{}, fmt.Errorf("Transcribe 2 JSON-Fehler: %w", err)
	}
	return Result{
		Text:      strings.TrimSpace(parsed.Text),
		Provider:  "transcribe2-local",
		LatencyMs: float64(time.Since(t0).Microseconds()) / 1000.0,
	}, nil
}

// CommandTranscriber is the process adapter: it runs a local command
// (e.g. a python script wrapping the model in-process), feeds the WAV
// on stdin and reads one JSON object {"text": "..."} from stdout.
// Use it when no HTTP service should run. The command is local only;
// nothing here resolves or downloads anything.
type CommandTranscriber struct {
	Command string
	Args    []string
	Env     []string // optional extra environment for the command
	Timeout time.Duration
}

var _ Transcriber = (*CommandTranscriber)(nil)

func (c *CommandTranscriber) Transcribe(ctx context.Context, wav []byte) (Result, error) {
	if strings.TrimSpace(c.Command) == "" {
		return Result{}, errors.New("kein STT-Kommando konfiguriert")
	}
	if len(wav) < 44 {
		return Result{}, errors.New("ungültiges WAV-Audio")
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	t0 := time.Now()
	cmd := exec.CommandContext(cctx, c.Command, c.Args...)
	if len(c.Env) > 0 {
		cmd.Env = append(os.Environ(), c.Env...)
	}
	cmd.Stdin = bytes.NewReader(wav)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return Result{}, fmt.Errorf("STT-Kommando fehlgeschlagen: %w (%s)", err, compactBody(errBuf.Bytes()))
	}
	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
		return Result{}, fmt.Errorf("STT-Kommando JSON-Fehler: %w", err)
	}
	return Result{
		Text:      strings.TrimSpace(parsed.Text),
		Provider:  "transcribe2-process",
		LatencyMs: float64(time.Since(t0).Microseconds()) / 1000.0,
	}, nil
}
