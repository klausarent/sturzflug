// Package voicepath is the local voice chain of Luno (M1):
//
//	Mikrofon-WAV → Sprecher-Gate (optional) → lokale STT
//	→ Eigennamen-Korrektur → Transkript + Metadaten
//
// It is the switchable alternative to the Gemini/Cloud path
// (config voice_stt_provider: "gemini" | "local", default "gemini").
// Gemini Live itself stays untouched as the comparison baseline; this
// chain feeds the classic pipeline (PTT and wake-word utterances)
// when "local" is selected.
//
// The package also owns the "Luno Pause" state: microphone access
// off until a human physically reactivates it (hotkey/tray). While
// paused, no utterance is processed at all.
package voicepath

import (
	"context"
	"strings"
	"sync/atomic"
	"time"

	"github.com/klausarent/sturzflug/internal/namefix"
	"github.com/klausarent/sturzflug/internal/speakergate"
	"github.com/klausarent/sturzflug/internal/stt"
)

// PauseState is the "Luno Pause" switch. Pausing is possible by voice
// (the command is still heard with the microphone on) and by hotkey.
// Resuming is ONLY possible physically (hotkey/tray): with the
// microphone off, no voice command can be heard — that is the point
// of the pause (meetings), so there is deliberately no voice resume.
//
// Pause is a hard stop, not a mute (Codex P0, 2026-12-19): while
// paused, capture and sending are both blocked, a held push-to-talk
// key must not stream, and the mute toggle must not clear the pause.
// The state therefore remembers the mode that was active before the
// pause (Mode) so resume restores exactly that mode, and a
// monotonically increasing Generation lets callers discard answers
// that were produced before a pause/resume transition.
type PauseState struct {
	paused  atomic.Bool
	since   atomic.Int64 // unix nano, 0 when not paused
	byVoice atomic.Bool
	mode    atomic.Value // string: mode active before the pause ("handsfree", "ptt", "wake", "stream", "muted")
	gen     atomic.Uint64
}

// Pause switches the microphone path off. byVoice records whether the
// pause came from the voice command (for the log line).
func (p *PauseState) Pause(byVoice bool) {
	p.PauseWithMode(byVoice, p.Mode())
}

// PauseWithMode switches the microphone path off and remembers the
// mode to restore on resume ("handsfree", "ptt", ...). Pausing twice
// keeps the mode captured by the first pause.
func (p *PauseState) PauseWithMode(byVoice bool, mode string) {
	if !p.paused.Load() && mode != "" {
		p.mode.Store(mode)
	}
	p.byVoice.Store(byVoice)
	p.since.Store(time.Now().UnixNano())
	if p.paused.CompareAndSwap(false, true) {
		p.gen.Add(1)
	}
}

// Mode returns the mode that was active before the pause ("" when
// never captured). Resume restores exactly this mode.
func (p *PauseState) Mode() string {
	if v := p.mode.Load(); v != nil {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// Generation counts pause/resume transitions. Audio produced or
// answers received under an older generation are stale and must be
// discarded by callers.
func (p *PauseState) Generation() uint64 { return p.gen.Load() }

// Resume reactivates the microphone path and returns the mode that
// was active before the pause. Callers: hotkey/tray only.
func (p *PauseState) Resume() string {
	prev := p.Mode()
	if p.paused.CompareAndSwap(true, false) {
		p.gen.Add(1)
	}
	p.since.Store(0)
	return prev
}

// Paused reports whether the microphone path is off.
func (p *PauseState) Paused() bool { return p.paused.Load() }

// Since returns when the pause began (zero when not paused).
func (p *PauseState) Since() time.Time {
	n := p.since.Load()
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n)
}

// IsPauseCommand recognises the pause command on an already
// transcribed utterance, with or without the wake word:
// "Luno Pause", "Pause", "Luno, mach Pause", "Mikrofon aus".
// Conservative: the whole utterance must be the command, so dictation
// containing "Pause" is never hijacked.
func IsPauseCommand(text, wakeWord string) bool {
	t := normalizeCommand(text)
	if t == "" {
		return false
	}
	w := strings.ToLower(strings.TrimSpace(wakeWord))
	variants := []string{
		"pause", "mach pause", "mache pause", "mikrofon aus",
		"mikrofon ausschalten", "sei still", "ruhe bitte",
	}
	if w != "" {
		variants = append(variants,
			w+" pause", w+" mach pause", w+" mache pause",
			w+" mikrofon aus", w+" sei still")
	}
	for _, v := range variants {
		if t == v {
			return true
		}
	}
	return false
}

func normalizeCommand(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(".!?,;:\"'„“", r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// Outcome is the result of processing one utterance through the
// chain. Dropped=true means the gate classified the voice as clearly
// foreign; the engine logs and discards it. Text is the corrected
// transcript, OriginalText the raw STT output (both logged).
type Outcome struct {
	Text         string
	OriginalText string
	Gate         speakergate.Assessment
	Changes      []namefix.Change
	Dropped      bool
	STTProvider  string
	STTLatencyMs float64
}

// Chain wires gate (optional), transcriber and name correction.
type Chain struct {
	STT       stt.Transcriber
	Gate      speakergate.Gate // nil = gate off (no enrollment)
	Corrector *namefix.Corrector
}

// Process runs one utterance through the chain. Order matters: the
// gate hears the raw voice before any transcription cost is spent,
// and a clearly foreign voice is dropped before the STT runs. Gate
// errors never lose a command: on error the utterance is treated as
// ZoneMark (pass + mark), mirroring the never-hard-delete rule.
func (c *Chain) Process(ctx context.Context, wav []byte) (Outcome, error) {
	var out Outcome
	out.Gate = speakergate.Assessment{Zone: speakergate.ZonePass, Enrolled: false}
	if c.Gate != nil {
		a, err := c.Gate.Assess(ctx, wav)
		if err != nil {
			// Degraded is explicit: the decision lane must be able to
			// tell "service said Mark" from "service failed, we
			// assumed Mark" — both pass through, neither is a Pass.
			out.Gate = speakergate.Assessment{Zone: speakergate.ZoneMark, Enrolled: true, Degraded: true}
		} else {
			out.Gate = a
		}
		if out.Gate.Zone == speakergate.ZoneDrop {
			out.Dropped = true
			return out, nil
		}
	}
	res, err := c.STT.Transcribe(ctx, wav)
	if err != nil {
		return out, err
	}
	out.OriginalText = res.Text
	out.STTProvider = res.Provider
	out.STTLatencyMs = res.LatencyMs
	text := res.Text
	if c.Corrector != nil {
		text, out.Changes = c.Corrector.Correct(text)
	}
	out.Text = text
	return out, nil
}
