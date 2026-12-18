package stt

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

// Options configures the speech-to-text client.
type Options struct {
	Provider            string // "cf-nova3", "cf-whisper", "openai-compat"
	CloudflareAccountID string
	CloudflareToken     string
	BaseURL             string // for openai-compat (e.g. http://127.0.0.1:8080/v1)
	Model               string
	APIKey              string
	Language            string
	Timeout             time.Duration
	HTTPClient          *http.Client
}

// Result holds transcribed text and timing telemetry.
type Result struct {
	Text      string
	Provider  string
	LatencyMs float64
}

// Client transcribes 16 kHz mono WAV audio via persistent HTTP/2 connections.
type Client struct {
	opts   Options
	client *http.Client
}

// New creates a persistent HTTP/2 STT client.
func New(opts Options) *Client {
	if opts.Timeout <= 0 {
		opts.Timeout = 15 * time.Second
	}
	if strings.TrimSpace(opts.Language) == "" {
		opts.Language = "de"
	}
	if strings.TrimSpace(opts.Provider) == "" {
		opts.Provider = "cf-nova3"
	}
	hc := opts.HTTPClient
	if hc == nil {
		tr := &http.Transport{
			MaxIdleConns:        16,
			MaxIdleConnsPerHost: 8,
			IdleConnTimeout:     90 * time.Second,
			ForceAttemptHTTP2:   true,
		}
		hc = &http.Client{Transport: tr, Timeout: opts.Timeout}
	}
	return &Client{opts: opts, client: hc}
}

// Transcribe converts 16 kHz mono WAV bytes to text.
func (c *Client) Transcribe(ctx context.Context, wav []byte) (Result, error) {
	if len(wav) < 44 {
		return Result{}, errors.New("ungültiges WAV-Audio")
	}
	switch strings.ToLower(strings.TrimSpace(c.opts.Provider)) {
	case "openai-compat", "local", "whisper-server":
		return c.transcribeOpenAICompat(ctx, wav)
	case "cf-whisper":
		return c.transcribeCFWhisper(ctx, wav)
	default:
		res, err := c.transcribeCFNova3(ctx, wav)
		if err != nil {
			// Automatic fallback to Cloudflare Whisper Turbo if Nova-3 fails transiently.
			if fb, fbErr := c.transcribeCFWhisper(ctx, wav); fbErr == nil {
				return fb, nil
			}
		}
		return res, err
	}
}

func (c *Client) transcribeCFNova3(ctx context.Context, wav []byte) (Result, error) {
	if c.opts.CloudflareAccountID == "" || c.opts.CloudflareToken == "" {
		return Result{}, errors.New("Cloudflare Account-ID oder Token fehlt für STT")
	}
	t0 := time.Now()
	endpoint := fmt.Sprintf(
		"https://api.cloudflare.com/client/v4/accounts/%s/ai/run/@cf/deepgram/nova-3?language=%s&smart_format=true",
		c.opts.CloudflareAccountID, c.opts.Language,
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(wav))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.opts.CloudflareToken)
	req.Header.Set("Content-Type", "audio/wav")

	resp, err := c.client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("Nova-3 Request fehlgeschlagen: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if resp.StatusCode != http.StatusOK {
		return Result{}, fmt.Errorf("Nova-3 HTTP %d: %s", resp.StatusCode, compactBody(body))
	}

	var parsed struct {
		Success bool `json:"success"`
		Result  struct {
			Results struct {
				Channels []struct {
					Alternatives []struct {
						Transcript string `json:"transcript"`
					} `json:"alternatives"`
				} `json:"channels"`
			} `json:"results"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return Result{}, fmt.Errorf("Nova-3 JSON-Fehler: %w", err)
	}
	text := ""
	if len(parsed.Result.Results.Channels) > 0 && len(parsed.Result.Results.Channels[0].Alternatives) > 0 {
		text = strings.TrimSpace(parsed.Result.Results.Channels[0].Alternatives[0].Transcript)
	}
	return Result{
		Text:      text,
		Provider:  "cf-nova3",
		LatencyMs: float64(time.Since(t0).Microseconds()) / 1000.0,
	}, nil
}

func (c *Client) transcribeCFWhisper(ctx context.Context, wav []byte) (Result, error) {
	if c.opts.CloudflareAccountID == "" || c.opts.CloudflareToken == "" {
		return Result{}, errors.New("Cloudflare Account-ID oder Token fehlt für STT")
	}
	t0 := time.Now()
	payload := map[string]any{
		"audio":                      base64.StdEncoding.EncodeToString(wav),
		"language":                   c.opts.Language,
		"task":                       "transcribe",
		"beam_size":                  1,
		"vad_filter":                 false,
		"condition_on_previous_text": false,
		"initial_prompt":             "Luno, öffne Chrome. Luno, öffne Antigravity. Luno, öffne Outlook. Luno, wechsle zu Chrome. Luno, geh auf heise punkt de. Luno, such auf YouTube nach. Luno, klick auf die Chatbox. Luno, schreib. Luno, scroll runter. Luno, rückgängig. Luno, abbrechen.",
	}
	raw, _ := json.Marshal(payload)
	endpoint := fmt.Sprintf(
		"https://api.cloudflare.com/client/v4/accounts/%s/ai/run/@cf/openai/whisper-large-v3-turbo",
		c.opts.CloudflareAccountID,
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.opts.CloudflareToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("CF-Whisper Request fehlgeschlagen: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if resp.StatusCode != http.StatusOK {
		return Result{}, fmt.Errorf("CF-Whisper HTTP %d: %s", resp.StatusCode, compactBody(body))
	}

	var parsed struct {
		Result struct {
			Text string `json:"text"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return Result{}, fmt.Errorf("CF-Whisper JSON-Fehler: %w", err)
	}
	return Result{
		Text:      strings.TrimSpace(parsed.Result.Text),
		Provider:  "cf-whisper",
		LatencyMs: float64(time.Since(t0).Microseconds()) / 1000.0,
	}, nil
}

func (c *Client) transcribeOpenAICompat(ctx context.Context, wav []byte) (Result, error) {
	base := strings.TrimRight(strings.TrimSpace(c.opts.BaseURL), "/")
	if base == "" {
		base = "http://127.0.0.1:8080/v1"
	}
	endpoint := base + "/audio/transcriptions"
	if strings.HasSuffix(base, "/audio/transcriptions") {
		endpoint = base
	}
	t0 := time.Now()

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "speech.wav")
	if err != nil {
		return Result{}, err
	}
	_, _ = fw.Write(wav)
	model := strings.TrimSpace(c.opts.Model)
	if model == "" {
		model = "whisper-1"
	}
	_ = mw.WriteField("model", model)
	_ = mw.WriteField("language", c.opts.Language)
	_ = mw.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if k := strings.TrimSpace(c.opts.APIKey); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("Lokaler STT-Server nicht erreichbar: %w", err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if resp.StatusCode != http.StatusOK {
		return Result{}, fmt.Errorf("STT HTTP %d: %s", resp.StatusCode, compactBody(raw))
	}

	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return Result{}, fmt.Errorf("STT JSON-Fehler: %w", err)
	}
	return Result{
		Text:      strings.TrimSpace(parsed.Text),
		Provider:  "openai-compat",
		LatencyMs: float64(time.Since(t0).Microseconds()) / 1000.0,
	}, nil
}

func compactBody(b []byte) string {
	s := strings.TrimSpace(strings.ReplaceAll(string(b), "\n", " "))
	if len(s) > 220 {
		return s[:220] + "..."
	}
	return s
}
