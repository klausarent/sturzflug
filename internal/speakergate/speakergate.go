// Package speakergate is the optional speaker-isolation stage of the
// local voice path: an ECAPA speaker embedding decides, per utterance,
// whether the voice is the enrolled user (Klaus), clearly someone
// else, or uncertain.
//
// Measured behaviour (2026-12-19, strategiert-1, ECAPA): foreign
// voices are filtered 93–100 % when people speak one after another;
// simultaneous speech breaks the gate by design (that needs target
// speaker extraction, deliberately not part of M1). Therefore the
// gate NEVER hard-deletes on its own judgement alone: it returns one
// of three zones and the voice path decides — Drop only for clearly
// foreign voices, Mark passes the utterance through with a flag so a
// command is never silently lost.
//
// No ML code lives in Go: the embedding model runs as an external
// local service (Loopback HTTP), exactly like the STT service.
package speakergate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Zone is the three-zone verdict of the gate.
type Zone int

const (
	// ZonePass: sicher der angemeldete Nutzer.
	ZonePass Zone = iota
	// ZoneMark: unsicher — durchlassen und markieren.
	ZoneMark
	// ZoneDrop: sicher eine fremde Stimme — verwerfen.
	ZoneDrop
)

func (z Zone) String() string {
	switch z {
	case ZonePass:
		return "pass"
	case ZoneMark:
		return "mark"
	case ZoneDrop:
		return "drop"
	default:
		return "unknown"
	}
}

// Assessment is the gate result for one utterance. It travels as
// metadata into the decision lane: a risky action with Zone != Pass
// needs confirmation even when the utterance itself passed through.
type Assessment struct {
	Zone     Zone
	Score    float64 // cosine similarity to the enrollment embedding
	Enrolled bool    // false = no enrollment exists, gate is a no-op
	// Degraded marks an assessment that was NOT produced by the gate
	// service (service error, malformed answer): the voice path fell
	// back to ZoneMark so no command is lost, but the decision lane
	// must never treat it as evidence about the speaker.
	Degraded bool
}

// NeedsConfirmation reports the decision-lane policy: risky actions
// require confirmation unless the voice is surely the user's. A
// non-enrolled gate (Enrolled=false) never adds friction on its own —
// enrollment is optional by Klaus' decision.
func NeedsConfirmation(a Assessment, risky bool) bool {
	if !risky || !a.Enrolled {
		return false
	}
	return a.Zone != ZonePass
}

// Gate assesses one utterance. Implementations must be safe to call
// with the raw WAV of a single utterance.
type Gate interface {
	Assess(ctx context.Context, wav []byte) (Assessment, error)
}

// Thresholds maps a similarity score to a zone. Defaults come from
// the ECAPA measurement: user windows ~0.43–0.52, foreign ~0.03.
type Thresholds struct {
	Pass float64 // score >= Pass → ZonePass (default 0.35)
	Drop float64 // score < Drop → ZoneDrop (default 0.15)
}

func (t Thresholds) withDefaults() Thresholds {
	if t.Pass <= 0 {
		t.Pass = 0.35
	}
	if t.Drop <= 0 || t.Drop >= t.Pass {
		t.Drop = 0.15
	}
	return t
}

// ZoneFor applies thresholds to a score.
func ZoneFor(score float64, t Thresholds) Zone {
	t = t.withDefaults()
	switch {
	case score >= t.Pass:
		return ZonePass
	case score < t.Drop:
		return ZoneDrop
	default:
		return ZoneMark
	}
}

// DisabledGate is used when no enrollment exists or the gate is off:
// every utterance passes, Enrolled=false, no friction added.
type DisabledGate struct{}

func (DisabledGate) Assess(context.Context, []byte) (Assessment, error) {
	return Assessment{Zone: ZonePass, Enrolled: false}, nil
}

// HTTPGate calls the external ECAPA service: POST /assess with the
// raw WAV body, answer {"score": 0.87, "enrolled": true}.
type HTTPGate struct {
	base       string
	thresholds Thresholds
	client     *http.Client
}

var _ Gate = (*HTTPGate)(nil)

// HTTPOptions configures the gate service client.
type HTTPOptions struct {
	BaseURL    string // e.g. http://127.0.0.1:18491
	Thresholds Thresholds
	Timeout    time.Duration
	HTTPClient *http.Client
}

func NewHTTPGate(opts HTTPOptions) *HTTPGate {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = "http://127.0.0.1:18491"
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	hc := opts.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: timeout}
	}
	return &HTTPGate{base: base, thresholds: opts.Thresholds.withDefaults(), client: hc}
}

func (g *HTTPGate) Assess(ctx context.Context, wav []byte) (Assessment, error) {
	if len(wav) < 44 {
		return Assessment{}, errors.New("ungültiges WAV-Audio")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.base+"/assess", bytes.NewReader(wav))
	if err != nil {
		return Assessment{}, err
	}
	req.Header.Set("Content-Type", "audio/wav")
	resp, err := g.client.Do(req)
	if err != nil {
		return Assessment{}, fmt.Errorf("Sprecher-Gate nicht erreichbar: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode != http.StatusOK {
		return Assessment{}, fmt.Errorf("Sprecher-Gate HTTP %d", resp.StatusCode)
	}
	// Pflichtfelder strikt validieren (Codex P0, 2026-12-19): ein
	// fehlendes "enrolled" darf nicht still zu false werden (sonst
	// liefe eine fremde Stimme ohne jede Reibung durch), und bei
	// enrolled=true ist "score" Pflicht — ein impliziter Null-Score
	// würde sonst als Drop fehlgedeutet. Pointer zeigen, ob das Feld
	// in der Antwort überhaupt vorhanden war.
	var parsed struct {
		Score    *float64 `json:"score"`
		Enrolled *bool    `json:"enrolled"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return Assessment{}, fmt.Errorf("Sprecher-Gate JSON-Fehler: %w", err)
	}
	if parsed.Enrolled == nil {
		return Assessment{}, errors.New("Sprecher-Gate Antwort ohne Pflichtfeld \"enrolled\" — als Fehler behandelt")
	}
	if !*parsed.Enrolled {
		// Service without enrollment behaves like the disabled gate.
		return Assessment{Zone: ZonePass, Enrolled: false}, nil
	}
	if parsed.Score == nil {
		return Assessment{}, errors.New("Sprecher-Gate Antwort ohne Pflichtfeld \"score\" trotz Enrollment — als Fehler behandelt")
	}
	score := *parsed.Score
	if score < -1 || score > 1 {
		return Assessment{}, fmt.Errorf("Sprecher-Gate Score %.3f außerhalb [-1, 1] — als Fehler behandelt", score)
	}
	return Assessment{
		Zone:     ZoneFor(score, g.thresholds),
		Score:    score,
		Enrolled: true,
	}, nil
}
