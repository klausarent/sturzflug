//go:build windows

package engine

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/klausarent/sturzflug/internal/chromeprofile"
	"github.com/klausarent/sturzflug/internal/clipshot"
	"github.com/klausarent/sturzflug/internal/config"
	"github.com/klausarent/sturzflug/internal/conversation"
	"github.com/klausarent/sturzflug/internal/decision"
	"github.com/klausarent/sturzflug/internal/dictation"
	"github.com/klausarent/sturzflug/internal/goalcheck"
	"github.com/klausarent/sturzflug/internal/grounding"
	"github.com/klausarent/sturzflug/internal/intention"
	"github.com/klausarent/sturzflug/internal/journal"
	"github.com/klausarent/sturzflug/internal/liveguard"
	"github.com/klausarent/sturzflug/internal/loopguard"
	"github.com/klausarent/sturzflug/internal/modelcmp"
	"github.com/klausarent/sturzflug/internal/namefix"
	"github.com/klausarent/sturzflug/internal/planner"
	"github.com/klausarent/sturzflug/internal/privacy"
	"github.com/klausarent/sturzflug/internal/purchasegate"
	"github.com/klausarent/sturzflug/internal/router"
	"github.com/klausarent/sturzflug/internal/speakergate"
	"github.com/klausarent/sturzflug/internal/stt"
	"github.com/klausarent/sturzflug/internal/voicepath"
	"github.com/klausarent/sturzflug/internal/win32"
)

type pendingConfirm struct {
	decision  router.Decision
	utterance string
	hwnd      uintptr
	expiresAt time.Time
	// speakerCritical: die Bestätigung wurde verlangt, weil die
	// Stimme der auslösenden Äußerung nicht sicher Klaus war
	// (Enrollment aktiv, Zone != Pass). Dann darf das folgende
	// Sprach-„ja“ nur zählen, wenn SEINE Äußerung sicher Klaus ist
	// (Zone Pass) — sonst braucht es eine physische Bestätigung
	// (Codex P0, 2026-12-19).
	speakerCritical bool
}

var (
	reLiteralDictate = regexp.MustCompile(`(?i)^(?:schreib(?:e|en)?|diktier(?:e|en)?|gib\s+ein)\s+(?:bitte\s+)?(.+)$`)
	reBarePrepStart  = regexp.MustCompile(`(?i)^(?:auf|bei|in)\b`)
)

// Engine orchestrates real-time German voice desktop control on Windows 11.
type Engine struct {
	cfg       config.Config
	capturer  *win32.Capturer
	audio     *win32.AudioRecorder
	hooks     *win32.HookManager
	overlay   *win32.Overlay
	stt       *stt.Client
	stream    *stt.StreamClient
	grounder  *grounding.Clef2Grounder
	planner   *planner.Planner
	selector  *planner.LocalSelector
	journal   *journal.Journal
	convo     *conversation.Store
	liveGuard *liveguard.Guard

	// Model comparison mode (03-Vertrag.md): adapter client + binding
	// guard. Non-nil only when cfg.CompareMode is on; every proposal is
	// logged, never executed (cmpGate is locked).
	cmpClient *modelcmp.Client
	cmpGuard  *modelcmp.Guard
	cmpGate   modelcmp.Gate

	// Local voice path (M1): pause state always present; chain only
	// when cfg.UseLocalVoicePath(). turnGates carries the speaker-gate
	// assessment PER UTTERANCE (keyed by turn ID) into the decision
	// lane — a global "last gate" could attribute one speaker's
	// assessment to another utterance (Codex P0, 2026-12-19).
	pause *voicepath.PauseState
	chain *voicepath.Chain

	gateMu    sync.Mutex
	turnGates map[uint64]speakergate.Assessment

	// Klassischer Pfad: Audio-Lebenszyklus für die Pause (Gerät wird
	// wirklich geschlossen) und der Modus vor der Pause.
	audioStarted  atomic.Bool
	classicStream bool
	classicMuted  atomic.Bool

	// Diktat-Modus (dictation.Session): solange aktiv, geht jede
	// Äußerung in die Sitzung statt in die Befehls-Lane.
	dictMu  sync.Mutex
	dictSes *dictation.Session

	// Nacht-Flüsse (nightflows.go): Chrome-Profile + Screenshot-Ledger,
	// lazy geladen/erzeugt.
	nightMu        sync.Mutex
	chromeProfiles *chromeprofile.Store
	clipShots      *clipshot.Ledger
	intentions     *intention.Store

	epoch     atomic.Uint64
	pttSessID atomic.Uint64
	dryRun    atomic.Bool

	turnMu     sync.Mutex
	turnCancel context.CancelFunc

	wakeMu          sync.Mutex
	wakeActiveUntil time.Time
	streamParts     []string

	ctxMu       sync.Mutex
	lastCtx     router.LastActionContext
	lastCtxAt   time.Time
	recentTurns []string

	confirmMu sync.Mutex
	pending   *pendingConfirm

	// Optional test hooks for deterministic offline dialog & focus regression testing (nil in production).
	stepHook        func(ctx context.Context, turnID uint64, utterance string, dec router.Decision) error
	verifyFocusHook func(target string) bool
}

// New initializes all Sturzflug runtime subsystems.
func New(cfg config.Config) *Engine {
	e := &Engine{
		cfg:      cfg,
		capturer: win32.NewCapturer(),
		audio:    win32.NewAudioRecorder(cfg.AudioDeviceID),
		hooks:    win32.NewHookManager(cfg.TakeoverPxDelta),
		overlay:  win32.NewOverlay(cfg.ShowOverlay),
		stt: stt.New(stt.Options{
			Provider:            sttProviderFor(cfg),
			CloudflareAccountID: cfg.CloudflareAccountID,
			CloudflareToken:     cfg.CloudflareToken,
			BaseURL:             cfg.STTBaseURL,
			Model:               cfg.STTModel,
			APIKey:              cfg.STTAPIKey,
			Language:            cfg.Language,
		}),
		grounder: grounding.NewClef2Grounder(grounding.Clef2Options{
			AccountID:   cfg.CloudflareAccountID,
			Token:       cfg.CloudflareToken,
			Model:       cfg.ClefModel,
			MaxW:        cfg.GrounderMaxW,
			MaxH:        cfg.GrounderMaxH,
			JPEGQuality: cfg.GrounderQuality,
		}),
		planner: planner.New(planner.Options{
			Mode:                cfg.PlannerMode,
			OllamaURL:           plannerOllamaURL(cfg),
			OllamaModel:         plannerOllamaModel(cfg),
			CloudflareAccountID: cfg.CloudflareAccountID,
			CloudflareToken:     cfg.CloudflareToken,
			CFModel:             cfg.CFPlannerModel,
		}),
		selector:  planner.NewLocalSelector(deciderOllama(cfg)),
		journal:   journal.New(32),
		liveGuard: liveguard.New(),
	}
	// Local conversation memory (chat/goal history). Failure to load must
	// never block startup: fall back to a memory-only store.
	convo, err := conversation.New(conversation.Options{
		Path:       cfg.ConversationFilePath(),
		Enabled:    cfg.ConversationMemory,
		ClarifyTTL: time.Duration(cfg.ConversationClarifyTTLSeconds) * time.Second,
	})
	if err != nil {
		fmt.Printf("[KONTEXT] Gesprächsgedächtnis nicht geladen (%v) — nur Sitzung\n", err)
		convo, _ = conversation.New(conversation.Options{
			Enabled:    cfg.ConversationMemory,
			ClarifyTTL: time.Duration(cfg.ConversationClarifyTTLSeconds) * time.Second,
		})
	}
	e.convo = convo
	e.dryRun.Store(cfg.DryRun)
	e.pause = &voicepath.PauseState{}

	// Local voice path (M1): build the chain only when selected.
	// Gemini/Cloud stays the default and is not touched.
	if cfg.UseLocalVoicePath() {
		var tr stt.Transcriber
		if strings.TrimSpace(cfg.LocalSTTCommand) != "" {
			tr = &stt.CommandTranscriber{
				Command: cfg.LocalSTTCommand,
				Args:    cfg.LocalSTTCommandArgs(),
			}
			fmt.Printf("[LOKAL] Sprachpfad aktiv: Transcribe 2 per Prozess (%s)\n", cfg.LocalSTTCommand)
		} else {
			tr = stt.NewTranscribe2Client(stt.Transcribe2Options{
				BaseURL: cfg.LocalSTTBaseURL,
				Model:   cfg.LocalSTTModel,
			})
			fmt.Printf("[LOKAL] Sprachpfad aktiv: Transcribe 2 unter %s (%s)\n", cfg.LocalSTTBaseURL, cfg.LocalSTTModel)
		}
		chain := &voicepath.Chain{
			STT:       tr,
			Corrector: namefix.New(cfg.KnownTerms),
		}
		if cfg.SpeakerGateEnabled {
			chain.Gate = speakergate.NewHTTPGate(speakergate.HTTPOptions{
				BaseURL: cfg.SpeakerGateURL,
				Thresholds: speakergate.Thresholds{
					Pass: cfg.SpeakerGatePassThreshold,
					Drop: cfg.SpeakerGateDropThreshold,
				},
			})
			fmt.Printf("[LOKAL] Sprecher-Gate aktiv: %s\n", cfg.SpeakerGateURL)
		}
		e.chain = chain
	}

	// Comparison mode: build the contract adapter. Proposals are only
	// logged; the gate is locked and dry-run is forced on top, so no
	// Windows input can leave this process in comparison mode.
	if cfg.CompareMode {
		client, err := modelcmp.New(modelcmp.Options{
			BaseURL:     cfg.CompareBaseURL,
			Model:       cfg.CompareModel,
			Token:       cfg.CompareToken,
			Timeout:     cfg.CompareTimeout(),
			AllowedApps: cfg.CompareApps(),
		})
		if err != nil {
			fmt.Printf("[VERGLEICH] Adapter nicht verfügbar: %v — Vergleichsmodus ohne Modell, Eingaben bleiben gesperrt.\n", err)
		} else {
			e.cmpClient = client
		}
		e.cmpGuard = modelcmp.NewGuard()
		e.cmpGate = modelcmp.Gate{CompareMode: true}
		e.dryRun.Store(true)
	}
	return e
}

// sttProviderFor applies the comparison setup's own STT provider when
// comparison mode is on; otherwise the normal provider is used.
func sttProviderFor(cfg config.Config) string {
	if cfg.CompareMode && strings.TrimSpace(cfg.CompareSTTProvider) != "" {
		return cfg.CompareSTTProvider
	}
	return cfg.STTProvider
}

// transcribeWAV runs one utterance through the selected voice path.
// Local path: speaker gate → Transcribe 2 → name correction; the
// returned outcome carries gate metadata and the raw transcript.
// Classic path: the existing STT client, outcome mirrors its result.
func (e *Engine) transcribeWAV(ctx context.Context, wav []byte) (voicepath.Outcome, error) {
	if e.chain != nil {
		out, err := e.chain.Process(ctx, wav)
		if err == nil {
			if len(out.Changes) > 0 {
				fmt.Printf("[NAMEN] %q → %q (Original bleibt im Log)\n", out.OriginalText, out.Text)
			}
			if out.Gate.Enrolled {
				fmt.Printf("[GATE] Zone %s (Score %.2f)\n", out.Gate.Zone, out.Gate.Score)
			}
		}
		return out, err
	}
	res, err := e.stt.Transcribe(ctx, wav)
	if err != nil {
		return voicepath.Outcome{}, err
	}
	return voicepath.Outcome{
		Text:         res.Text,
		OriginalText: res.Text,
		STTProvider:  res.Provider,
		STTLatencyMs: res.LatencyMs,
	}, nil
}

// setTurnGate binds a gate assessment to exactly one utterance
// (turn). Callers that transcribe (PTT, wake, WAV test) register the
// outcome of THEIR utterance; the decision lane reads only that.
func (e *Engine) setTurnGate(turnID uint64, a speakergate.Assessment) {
	e.gateMu.Lock()
	if e.turnGates == nil {
		e.turnGates = map[uint64]speakergate.Assessment{}
	}
	e.turnGates[turnID] = a
	e.gateMu.Unlock()
}

// gateForTurn returns the assessment bound to this turn, if any.
// No entry = this utterance never went through the gate (classic
// cloud path, stream events) → zero assessment, no gate friction.
func (e *Engine) gateForTurn(turnID uint64) speakergate.Assessment {
	e.gateMu.Lock()
	a := e.turnGates[turnID]
	e.gateMu.Unlock()
	return a
}

func (e *Engine) clearTurnGate(turnID uint64) {
	e.gateMu.Lock()
	delete(e.turnGates, turnID)
	e.gateMu.Unlock()
}

// speakerNeedsConfirm applies the gate policy for one decision of
// one specific utterance: a risky action whose utterance was not
// surely the user's needs confirmation. Without enrollment this
// never adds friction.
func (e *Engine) speakerNeedsConfirm(dec router.Decision, gate speakergate.Assessment) bool {
	risky := dec.Destructive || decision.RiskyLabel(dec.VisualTarget)
	return speakergate.NeedsConfirmation(gate, risky)
}

// purchaseBlocked is the purchase gate at the last common execution
// point of the classic path (applyClick): add-to-cart passes,
// checkout clicks never execute without the confirmation flow.
// The classic path has no cart/order context here, so Judge treats
// an unreadable amount as confirmation-required (fail-safe).
func (e *Engine) purchaseBlocked(label string) (bool, string) {
	v := purchasegate.Judge(label, "", e.cfg.PurchaseThresholdEUR)
	if v.Allowed {
		return false, ""
	}
	return true, v.Reason
}

// activatePause switches the microphone path off ("Luno Pause") and
// seals it (Codex P0): the capture device is really closed, buffers
// are discarded, the running turn and any pending confirmation are
// cancelled. Reactivation is physical only (hotkey/tray).
func (e *Engine) activatePause(byVoice bool) {
	if e.pause == nil {
		e.pause = &voicepath.PauseState{}
	}
	mode := "wake"
	switch {
	case !e.cfg.WakeMode:
		mode = "ptt"
	case e.classicStream:
		mode = "stream"
	case e.classicMuted.Load():
		mode = "muted"
	}
	e.pause.PauseWithMode(byVoice, mode)
	e.cancelActiveTurn()
	e.clearPendingConfirm()
	if e.audioStarted.Load() {
		e.audio.DiscardBuffers()
		e.audio.Stop()
	}
	fmt.Println("[PAUSE] Mikrofonzugriff aus (Aufnahmegerät geschlossen). Reaktivierung nur per [Strg+Umschalt+P] oder Tray.")
	e.overlay.SetStatus(win32.StatePrivacyPaused, "PAUSE")
}

// resumeFromPause reactivates the microphone path (hotkey/tray only)
// and restores the mode that was active before the pause.
func (e *Engine) resumeFromPause() {
	prev := e.pause.Resume()
	if e.audioStarted.Load() {
		if err := e.audio.Start(); err != nil {
			fmt.Printf("[PAUSE] Mikrofon-Neustart fehlgeschlagen: %v\n", err)
			e.overlay.SetStatus(win32.StateError, "MIKRO FEHLER")
			return
		}
		switch prev {
		case "stream":
			e.audio.SetStreamEnabled(true)
		case "wake":
			e.audio.SetWakeVAD(true)
		default: // "ptt" / "muted": Aufnahme läuft, aber weder VAD noch Stream
		}
	}
	fmt.Printf("[PAUSE] Mikrofon wieder aktiv (Modus: %s).\n", prev)
	e.refreshIdleHUD()
}

func deciderOllama(cfg config.Config) (string, string) { return cfg.DeciderOllama() }

func plannerOllamaURL(cfg config.Config) string   { u, _ := cfg.PlannerOllama(); return u }
func plannerOllamaModel(cfg config.Config) string { _, m := cfg.PlannerOllama(); return m }

// Run starts audio, hooks, Gemini Live (or Cloudflare fallback), background frame cache, and Luno avatar overlay until ctx is cancelled.
func (e *Engine) Run(ctx context.Context) error {
	// Der EINE wirksame Eingabepfad wird vor jeder Aufnahme bestimmt
	// (Codex P0): lokale Auswahl + Gemini Live ist ein Konflikt und
	// wird abgelehnt, statt still in die Cloud auszuweichen.
	route, routeErr := e.cfg.AudioRoute()
	if routeErr != nil {
		return routeErr
	}
	if e.cfg.CompareMode {
		// Comparison mode never starts Gemini Live and never executes:
		// utterances are answered by the contract adapter and logged.
		fmt.Println()
		fmt.Println("############################################################")
		fmt.Println("##  VERGLEICHSMODUS AKTIV — KEINE WINDOWS-EINGABEN        ##")
		fmt.Println("##  Modellvorschläge werden nur protokolliert.            ##")
		fmt.Printf("##  Adapter: %-46s ##\n", e.cfg.CompareBaseURL)
		fmt.Printf("##  Modell:  %-46s ##\n", e.cfg.CompareModel)
		fmt.Println("############################################################")
		e.overlay.SetStatus(win32.StateDryRun, "VERGLEICH – KEINE EINGABEN")
	} else if route == config.RouteGeminiLive {
		return e.runGeminiLive(ctx)
	}
	if route == config.RouteLocal {
		fmt.Println("[START] Eingabepfad: LOKAL (Sprecher-Gate → Transcribe 2 → Namenskorrektur) — kein Cloud-Audio, kein Cloud-Fallback.")
	}
	win32.EnablePerMonitorDPIV2()
	defer e.capturer.Close()

	if err := e.audio.Start(); err != nil {
		return fmt.Errorf("Mikrofon-Start fehlgeschlagen: %w", err)
	}
	e.audioStarted.Store(true)
	defer e.audio.Stop()

	// Continuous HWND-bound screen frame cache so grounding has ~0 ms capture delay.
	e.capturer.StartBackgroundLoop(ctx, 350*time.Millisecond)

	// Optional async warmup of local Qwen selector (~104 ms warm decisions) if enabled.
	if selMode := strings.ToLower(strings.TrimSpace(e.cfg.LocalSelectorMode)); selMode == "shadow" || selMode == "active" {
		go func() {
			if err := e.selector.Warmup(ctx); err == nil {
				fmt.Printf("[OK] Lokaler Entscheider (%s) vorgewärmt (Modus: %s)\n", e.cfg.OllamaModel, selMode)
			}
		}()
	}

	// Verbindlich über die Config: bei lokaler Auswahl ist der
	// Cloud-Echtzeit-Stream immer aus (Transkripte würden sonst an
	// der lokalen Kette vorbei direkt aus der Cloud kommen).
	useRealtimeStream := e.cfg.ClassicRealtimeStream()
	e.classicStream = useRealtimeStream
	var streamEvents <-chan stt.StreamEvent
	if useRealtimeStream {
		e.audio.SetWakeVAD(false)
		e.audio.SetStreamEnabled(true)
		e.stream = stt.NewStreamClient(e.cfg.CloudflareAccountID, e.cfg.CloudflareToken, e.cfg.Language)
		streamEvents = e.stream.Events()
		go e.stream.Run(ctx, e.audio.StreamPCM())
	} else {
		e.audio.SetStreamEnabled(false)
		e.audio.SetWakeVAD(e.cfg.WakeMode)
	}

	if err := e.hooks.Start(); err != nil {
		return fmt.Errorf("Globale Hotkeys fehlgeschlagen: %w", err)
	}
	defer e.hooks.Stop()

	_ = e.overlay.Start()
	defer e.overlay.Stop()

	e.refreshIdleHUD()

	modeStr := "LIVE"
	if e.dryRun.Load() {
		modeStr = "DRY-RUN (Simulation)"
	}
	wakeLabel := strings.ToUpper(e.cfg.WakeWord[:1]) + e.cfg.WakeWord[1:]
	fmt.Printf("\n=== STURZFLUG + LUNO bereit (%s) ===\n", modeStr)
	fmt.Printf("  Mikrofon:  %d Hz, %d Kanal/Kanäle\n", e.audio.SampleRate(), e.audio.Channels())
	if useRealtimeStream {
		fmt.Println("  Modus:     Live-WebSocket-Stream (sammelt Segmente sauber, bereitet lokal vor, führt seriell aus)")
	} else if route == config.RouteLocal {
		fmt.Printf("  Modus:     Startwort \"%s\" via lokale STT (Transcribe 2, %s)\n", wakeLabel, e.cfg.LocalSTTModel)
	} else if e.cfg.WakeMode {
		fmt.Printf("  Modus:     Startwort \"%s\" via %s\n", wakeLabel, e.cfg.STTProvider)
	} else {
		fmt.Println("  Modus:     Push-to-Talk ([F9 halten] zum Sprechen)")
	}
	fmt.Printf("  Grounding: Win32 (<1 ms) -> UI-Automation (~60 ms) -> Cloudflare %s\n", e.cfg.ClefModel)
	fmt.Printf("  Planer:    %s | Lokaler Entscheider: %s (%s)\n", e.cfg.PlannerMode, e.cfg.LocalSelectorMode, e.cfg.OllamaModel)
	if e.cfg.WakeMode {
		fmt.Printf("  Startwort: \"%s\" (z. B. \"%s, öffne Chrome\" oder \"%s, klick auf die Chatbox\") | [F9] geht optional\n", wakeLabel, wakeLabel, wakeLabel)
	}
	fmt.Println("  Hotkeys:   [Strg+Umschalt+M] Stumm/Freihand | [Strg+Umschalt+P] Luno Pause an/aus | [Strg+Umschalt+F9] Live/Dry-Run | [Pause/Esc] Stopp | [Strg+C] Beenden")
	fmt.Println()

	classicMuted := false
	for {
		select {
		case <-ctx.Done():
			e.cancelActiveTurn()
			return nil
		case sev := <-streamEvents:
			if classicMuted || e.pause.Paused() {
				continue
			}
			e.handleStreamEvent(ctx, sev)
		case utt := <-e.audio.Utterances():
			if !e.cfg.WakeMode || useRealtimeStream || classicMuted || e.pause.Paused() {
				continue
			}
			go e.handleWakeUtterance(ctx, utt)
		case ev := <-e.hooks.Events():
			switch ev {
			case win32.EventToggleMute:
				if e.pause.Paused() {
					// Codex P0: Die Stummtaste darf eine aktive Pause
					// weder verändern noch aufheben.
					fmt.Println("[PAUSE] Stumm-Taste ignoriert — Pause bleibt aktiv, Mikrofon bleibt aus.")
					continue
				}
				classicMuted = !classicMuted
				e.classicMuted.Store(classicMuted)
				if classicMuted {
					e.audio.SetWakeVAD(false)
					e.audio.SetStreamEnabled(false)
					fmt.Println("[MIKROFON] STUMM (nur [F9 halten] aktiv — 0 Hintergrund-Audio).")
					e.overlay.SetStatus(win32.StatePrivacyPaused, "STUMM")
				} else {
					if useRealtimeStream {
						e.audio.SetStreamEnabled(true)
					} else {
						e.audio.SetWakeVAD(e.cfg.WakeMode)
					}
					fmt.Println("[MIKROFON] FREIHAND aktiv.")
					e.refreshIdleHUD()
				}
			case win32.EventTogglePause:
				if e.pause.Paused() {
					e.resumeFromPause()
				} else {
					e.activatePause(false)
				}
			case win32.EventPTTDown:
				if e.pause.Paused() {
					continue
				}
				e.cancelActiveTurn()
				e.hooks.SetPlanActive(false)
				sid := e.audio.BeginPTT()
				e.pttSessID.Store(sid)
				fmt.Println("[HÖRE ZU...] (F9 halten, zum Ausführen loslassen)")
				e.overlay.SetStatus(win32.StateListening, "LUNO")

			case win32.EventPTTUp:
				turnID, turnCtx := e.beginTurn(ctx)
				sid := e.pttSessID.Load()
				go e.handlePTTUtterance(turnCtx, turnID, sid)

			case win32.EventPanicStop:
				e.abortAll("[STOPP] Laufende Aktion sofort abgebrochen.")

			case win32.EventUserTakeover:
				e.cancelActiveTurn()
				e.hooks.SetPlanActive(false)
				fmt.Println("[ÜBERNAHME] Eigene Maus-/Tastatureingabe erkannt — Plan abgebrochen.")
				e.refreshIdleHUD()

			case win32.EventToggleDryRun:
				next := !e.dryRun.Load()
				e.dryRun.Store(next)
				if next {
					fmt.Println("[MODUS] Dry-Run aktiviert (nur Anzeige, keine Klicks).")
				} else {
					fmt.Println("[MODUS] Live-Modus aktiviert (führt Klicks & Befehle aus).")
				}
				e.refreshIdleHUD()
			}
		}
	}
}

func (e *Engine) beginTurn(parent context.Context) (uint64, context.Context) {
	e.turnMu.Lock()
	defer e.turnMu.Unlock()
	id := e.epoch.Add(1)
	if e.turnCancel != nil {
		e.turnCancel()
	}
	tCtx, cancel := context.WithCancel(parent)
	e.turnCancel = cancel
	return id, tCtx
}

func (e *Engine) cancelActiveTurn() {
	// Local stop also invalidates any in-flight comparison request:
	// its response becomes stale and inert.
	if e.cmpGuard != nil {
		e.cmpGuard.Invalidate()
	}
	e.turnMu.Lock()
	defer e.turnMu.Unlock()
	e.epoch.Add(1)
	if e.turnCancel != nil {
		e.turnCancel()
		e.turnCancel = nil
	}
}

func (e *Engine) abortAll(msg string) {
	e.cancelActiveTurn()
	e.hooks.SetPlanActive(false)
	e.clearPendingConfirm()
	e.closeWakeWindow()
	e.wakeMu.Lock()
	e.streamParts = nil
	e.wakeMu.Unlock()
	e.clearRecentContext()
	if msg != "" {
		fmt.Println(msg)
	}
	e.overlay.SetStatus(win32.StateError, "GESTOPPT")
	time.AfterFunc(800*time.Millisecond, e.refreshIdleHUD)
}

func (e *Engine) refreshIdleHUD() {
	if e.isWakeWindowOpen() {
		e.overlay.SetStatus(win32.StateListening, "LUNO")
		return
	}
	if e.cfg.CompareMode {
		e.overlay.SetStatus(win32.StateDryRun, "VERGLEICH – KEINE EINGABEN")
	} else if e.dryRun.Load() {
		e.overlay.SetStatus(win32.StateDryRun, "DRY-RUN")
	} else {
		e.overlay.SetStatus(win32.StateIdle, "LUNO")
	}
}

func (e *Engine) openWakeWindow(d time.Duration) {
	e.wakeMu.Lock()
	e.wakeActiveUntil = time.Now().Add(d)
	e.wakeMu.Unlock()
	e.overlay.SetStatus(win32.StateListening, "LUNO")
	time.AfterFunc(d+100*time.Millisecond, func() {
		if !e.isWakeWindowOpen() {
			e.refreshIdleHUD()
		}
	})
}

func (e *Engine) closeWakeWindow() {
	e.wakeMu.Lock()
	e.wakeActiveUntil = time.Time{}
	e.wakeMu.Unlock()
}

func (e *Engine) isWakeWindowOpen() bool {
	e.wakeMu.Lock()
	ok := time.Now().Before(e.wakeActiveUntil)
	e.wakeMu.Unlock()
	return ok
}

func (e *Engine) isStale(ep uint64) bool {
	return e.epoch.Load() != ep
}

// handleStreamEvent implements clean Deepgram segment accumulation:
// 1. Interim hypotheses prepare local state / light up Luno without mutating desktop prematurely.
// 2. Final segments (IsFinal=true) accumulate until SpeechFinal=true (handles multi-segment sentences & empty end events).
// 3. Stopp/Abbrechen aborts immediately even mid-sentence.
// 4. Finalized sentences run SERIALLY under one Turn ID with focus verification between steps.
func (e *Engine) handleStreamEvent(ctx context.Context, ev stt.StreamEvent) {
	if ev.Reset {
		e.wakeMu.Lock()
		e.streamParts = nil
		e.wakeMu.Unlock()
		e.refreshIdleHUD()
		return
	}

	raw := strings.TrimSpace(ev.Transcript)

	// Immediate Stop/Cancel works even on interim hypotheses and with or without "Luno" prefix.
	stopCandidate := raw
	if w := router.ExtractWakeCommand(raw, e.cfg.WakeWord); w.Triggered {
		stopCandidate = w.Command
	}
	switch strings.ToLower(strings.Trim(stopCandidate, ".?!, ")) {
	case "halt", "stop", "stopp", "abbrechen":
		e.abortAll(fmt.Sprintf("[STREAM STOPP] %q", raw))
		return
	}

	// Accumulate finalized segments across multi-part utterances ("+Luno, such nach roten" + "Schuhen").
	if ev.IsFinal && raw != "" {
		e.wakeMu.Lock()
		e.streamParts = append(e.streamParts, raw)
		e.wakeMu.Unlock()
	}

	// Interim events: light up Luno and perform read-only local prep only — NEVER fire premature input!
	if !ev.SpeechFinal {
		e.wakeMu.Lock()
		previewParts := make([]string, 0, len(e.streamParts)+1)
		previewParts = append(previewParts, e.streamParts...)
		e.wakeMu.Unlock()
		if !ev.IsFinal && raw != "" {
			previewParts = append(previewParts, raw)
		}
		preview := strings.TrimSpace(strings.Join(previewParts, " "))
		if preview != "" {
			if router.ExtractWakeCommand(preview, e.cfg.WakeWord).Triggered || e.isWakeWindowOpen() {
				e.overlay.SetStatus(win32.StateListening, "LUNO")
			}
		}
		return
	}

	// SpeechFinal == true: finalize the complete utterance (even if this closing event carries empty text).
	e.wakeMu.Lock()
	if !ev.IsFinal && raw != "" {
		e.streamParts = append(e.streamParts, raw)
	}
	sentence := strings.TrimSpace(strings.Join(e.streamParts, " "))
	e.streamParts = nil
	e.wakeMu.Unlock()

	if sentence == "" {
		return
	}

	// Check wake word, active wake window, or immediate natural correction within 25s.
	wake := router.ExtractWakeCommand(sentence, e.cfg.WakeWord)
	cmdText := ""
	if wake.Triggered {
		if wake.Command == "" {
			fmt.Println("[LUNO] Hört zu — sprich direkt weiter!")
			e.openWakeWindow(6 * time.Second)
			return
		}
		cmdText = wake.Command
	} else if e.isWakeWindowOpen() {
		cmdText = sentence
	} else if e.hasRecentContext(25*time.Second) && !reBarePrepStart.MatchString(sentence) && router.ParseCorrectionDE(sentence).IsCorrection {
		cmdText = sentence
	} else {
		return
	}
	e.closeWakeWindow()

	turnID, turnCtx := e.beginTurn(ctx)
	if ev.GateSet {
		e.setTurnGate(turnID, ev.Gate)
	}
	tStart := ev.ReceivedAt
	if tStart.IsZero() {
		tStart = time.Now()
	}

	if e.stepHook != nil {
		// Deterministic synchronous execution in offline synctest regression tests.
		e.executeUtteranceTurn(turnCtx, turnID, cmdText, tStart)
		return
	}
	go e.executeUtteranceTurn(turnCtx, turnID, cmdText, tStart)
}

// executeUtteranceTurn executes all clauses of ONE utterance SERIALLY under one shared Turn ID.
// A later clause NEVER cancels an earlier clause of the same turn, and stops immediately if focus/step fails.
func (e *Engine) executeUtteranceTurn(ctx context.Context, turnID uint64, sentence string, tStart time.Time) {
	if e.isStale(turnID) || ctx.Err() != nil {
		return
	}
	defer e.clearTurnGate(turnID)

	// "Luno Pause": microphone access off. Checked before everything
	// else; while paused no utterance reaches this point at all, and
	// reactivation is physical only (hotkey/tray).
	if voicepath.IsPauseCommand(sentence, e.cfg.WakeWord) {
		e.activatePause(true)
		return
	}
	if e.pause != nil && e.pause.Paused() {
		return
	}

	// Comparison mode: the contract adapter answers, the proposal is
	// logged, and nothing is executed — no click, type, hotkey, URL,
	// app start or delete can leave this path.
	if e.cfg.CompareMode {
		e.compareHandle(ctx, turnID, sentence)
		e.refreshIdleHUD()
		return
	}

	// Diktat-Modus: aktive Sitzung schluckt jede Äußerung als Text
	// oder Steuerphrase der Sitzung; ein Start („Diktat an Claude“)
	// beginnt sie. „Luno Pause“ wurde weiter oben schon behandelt.
	if e.handleDictationTurn(ctx, turnID, sentence, tStart) {
		e.refreshIdleHUD()
		return
	}

	// Chrome-Profil- und Screenshot-Flüsse (deterministisch gegatet,
	// nightflows.go). Vor dem Literal-Diktat, weil „schreib dazu:“
	// Teil des Screenshot-Auftrags ist (K-03).
	if e.handleNightFlowTurn(ctx, turnID, sentence) {
		e.refreshIdleHUD()
		return
	}

	// Gedanken/Aufgaben ohne Auftrag (Block 4): merken/rückfragen,
	// nie Sofortaktion. Imperative erkennt Assess als None.
	if e.handleIntentionTurn(sentence) {
		e.refreshIdleHUD()
		return
	}

	// Preserve literal dictation verbatim (including "und dann" and negative phrases).
	if reLiteralDictate.MatchString(sentence) {
		dec := e.routeWithContext(sentence)
		if dec.Kind != router.ActionNone {
			_ = e.runSingleStep(ctx, turnID, sentence, dec, tStart)
		}
		e.refreshIdleHUD()
		return
	}

	clauses := router.SplitClausesDE(sentence)
	for i, clause := range clauses {
		if e.isStale(turnID) || ctx.Err() != nil {
			return
		}
		dec := e.routeWithContext(clause)

		// Optional local 104 ms Qwen selector (shadow comparison runs async with 0 ms overhead;
		// active mode is NEVER consulted for explicitly rejected questions, negations, or bad corrections).
		explicitlyRejected := dec.Kind == router.ActionNone &&
			(strings.Contains(dec.Reason, "Frage oder Verneinung") || strings.Contains(dec.Reason, "Korrektur"))
		if !explicitlyRejected && (dec.Kind == router.ActionNone || dec.Kind == router.ActionNeedsPlan) {
			if selDec, ok := e.consultLocalSelector(ctx, clause); ok {
				dec = selDec
			}
		}

		if dec.Kind == router.ActionNone {
			if dec.Reason != "" && dec.Reason != "leer" {
				fmt.Printf("[LUNO] %q -> %s\n", clause, dec.Reason)
			}
			break
		}

		fgBeforeClick, _ := win32.ForegroundSnapshot()
		if err := e.runSingleStep(ctx, turnID, clause, dec, tStart); err != nil {
			fmt.Printf("[FEHLER] %v\n", err)
			e.overlay.SetStatus(win32.StateError, "FEHLER")
			time.AfterFunc(1200*time.Millisecond, e.refreshIdleHUD)
			return
		}
		// Production & test focus gate between a click and any following clause (e.g. "klick in die Chatbox und schreib ..."):
		if dec.Kind == router.ActionClickTarget && i+1 < len(clauses) {
			nextDec := e.routeWithContext(clauses[i+1])
			if e.verifyFocusHook != nil {
				if !e.verifyFocusHook(dec.VisualTarget) {
					fmt.Printf("[FOKUS] Ziel %q nach Klick nicht bestätigt — Folgeschritte abgebrochen.\n", dec.VisualTarget)
					break
				}
			} else if !e.dryRun.Load() {
				time.Sleep(70 * time.Millisecond)
				if e.isStale(turnID) || ctx.Err() != nil {
					break
				}
				fgAfterClick, _ := win32.ForegroundSnapshot()
				if fgBeforeClick.HWND != 0 && fgAfterClick.HWND != fgBeforeClick.HWND {
					fmt.Printf("[FOKUS] Fenster wechselte nach Klick auf %q — Folgetippen abgebrochen.\n", dec.VisualTarget)
					break
				}
				foc, err := win32.DefaultUIA().FocusedElement(ctx, 120*time.Millisecond)
				if !isSafePostClickFocus(foc, err, dec.VisualTarget, nextDec.Kind) {
					fmt.Printf("[FOKUS/SCHUTZ] Fokus nach Klick auf %q nicht sicher bestätigt (type=%d, name=%q, pwd=%v, err=%v) — Folgeschritte abgebrochen.\n",
						dec.VisualTarget, foc.ControlType, foc.Name, foc.IsPassword, err)
					break
				}
			}
		}
		// Never run extra clauses after deferring to Planner or cancelling/confirming.
		if dec.Kind == router.ActionNeedsPlan || dec.Kind == router.ActionCancel || dec.Kind == router.ActionConfirm || dec.Kind == router.ActionClarify || dec.Destructive {
			break
		}
	}
	e.refreshIdleHUD()
}

// compareHandle answers one utterance in comparison mode: it sends the
// sanitized element list (IDs, roles, names — no screen text, no history)
// to the contract adapter, binds the request to turn/window/generation,
// and only logs the validated proposal. The locked gate is asserted on
// every proposal; execution is impossible in this path.
func (e *Engine) compareHandle(ctx context.Context, turnID uint64, sentence string) {
	if e.cmpClient == nil {
		fmt.Printf("[VERGLEICH] %q -> kein Adapter konfiguriert, keine Aktion.\n", sentence)
		return
	}
	state := e.capturePlannerScreenContext(ctx)
	elems := make([]modelcmp.Element, 0, len(state.idMap))
	ids := make([]int, 0, len(state.idMap))
	for id := range state.idMap {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for _, id := range ids {
		el := state.idMap[id]
		if el.IsPassword {
			continue // password fields never leave the machine, even as metadata
		}
		elems = append(elems, modelcmp.Element{
			ID:   fmt.Sprintf("%d", id),
			Role: uiaTypeLabel(el.ControlType),
			Name: strings.TrimSpace(el.Name),
		})
	}
	binding := e.cmpGuard.Bind(turnID, state.procName)
	start := time.Now()
	prop, err := e.cmpClient.Decide(ctx, e.cmpGuard, binding, modelcmp.Input{
		Utterance: sentence,
		App:       state.procName,
		Elements:  elems,
	})
	dur := time.Since(start)
	if err != nil {
		fmt.Printf("[VERGLEICH] %q -> Fehler nach %d ms: %v (keine Aktion)\n", sentence, dur.Milliseconds(), err)
		return
	}
	if gerr := e.cmpGate.Execute(prop); gerr == nil {
		// Must never happen in comparison mode; treat as a hard fault.
		fmt.Printf("[VERGLEICH] INTERNE WARNUNG: Gate offen für %q — Vorschlag verworfen.\n", prop.Action)
		return
	}
	fmt.Printf("[VERGLEICH] %q -> Vorschlag action=%q target=%q text=%q in %d ms (nur protokolliert, NICHT ausgeführt)\n",
		sentence, prop.Action, prop.Target, prop.Text, dur.Milliseconds())
}

// isSafePostClickFocus enforces fail-closed UIA focus verification between a click and follow-up clauses.
// When typing follows (or an edit target like "Chatbox" was clicked), focus MUST land on an editable UIA control
// (Edit=50004, ComboBox=50003, Document=50030) and never on a MenuItem, Button, Window, Pane, or password field.
func isSafePostClickFocus(foc win32.FocusedUIA, err error, clickedTarget string, nextKind router.ActionKind) bool {
	if err != nil || !foc.Found || foc.IsPassword {
		return false
	}
	q := strings.ToLower(strings.TrimSpace(clickedTarget))
	requiresEditable := nextKind == router.ActionTypeText ||
		q == "chatbox" || q == "chat" || q == "textfeld" || q == "eingabefeld" ||
		q == "suchfeld" || q == "suche" || q == "adressleiste"
	if requiresEditable {
		switch foc.ControlType {
		case 50004, 50003, 50030: // Edit, ComboBox (e.g. Antigravity Message input), Document (rich text)
			return true
		default:
			return false
		}
	}
	return true
}

func (e *Engine) consultLocalSelector(ctx context.Context, utterance string) (router.Decision, bool) {
	mode := strings.ToLower(strings.TrimSpace(e.cfg.LocalSelectorMode))
	if e.selector == nil || (mode != "shadow" && mode != "active") || e.stepHook != nil {
		return router.Decision{}, false
	}
	fg, _ := win32.ForegroundSnapshot()
	isBrowser := planner.IsBrowserProcess(fg.ProcessName)

	// In shadow (comparison) mode, run strictly asynchronously so it adds ZERO latency to the command path!
	// Only log when the local selector actually produces a verified action (avoid terminal spam on X).
	if mode == "shadow" {
		go func(u string, browser bool) {
			sCtx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			defer cancel()
			if res, err := e.selector.Classify(sCtx, u, browser); err == nil && res.AfterVeto != "X" {
				fmt.Printf("[VERGLEICH local-selector] %q -> %s (%.0f ms, browser=%v)\n",
					u, res.AfterVeto, res.LatencyMs, browser)
			}
		}(utterance, isBrowser)
		return router.Decision{}, false
	}

	sCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	res, err := e.selector.Classify(sCtx, utterance, isBrowser)
	if err != nil {
		return router.Decision{}, false
	}
	fmt.Printf("[LOCAL-SELECTOR] %q -> raw=%s afterVeto=%s (%.0f ms, browser=%v)\n",
		utterance, res.RawChoice, res.AfterVeto, res.LatencyMs, isBrowser)

	// Verify active foreground window did not switch while classifying!
	curFg, _ := win32.ForegroundSnapshot()
	if fg.HWND != 0 && curFg.HWND != fg.HWND {
		return router.Decision{}, false
	}
	if res.HasDecision {
		return res.Decision, true
	}
	return router.Decision{}, false
}

func (e *Engine) routeWithContext(utterance string) router.Decision {
	// 1. Literal dictation always wins before corrections/negations.
	if reLiteralDictate.MatchString(utterance) {
		return router.RouteGerman(utterance, win32.MatchKnownApp)
	}

	// 2. Check natural German self-correction against confirmed recent context ("Nee JEV drive", "Lieber auf YouTube").
	if prev, ok := e.getRecentContext(25 * time.Second); ok {
		if corr := router.ParseCorrectionDE(utterance); corr.IsCorrection {
			if dec, resolved := router.ResolveCorrection(corr, prev, win32.MatchKnownApp); resolved {
				return dec
			}
			// Explicit correction word that couldn't be resolved -> abstain safely instead of falling through.
			return router.Decision{Kind: router.ActionNone, Reason: "Korrektur ohne klares Ziel"}
		}
	}

	// 2a. Pending-Clarification: Eine offene Rückfrage wird vor allem
	// anderen beantwortet, damit „Excel“ die ursprüngliche Absicht
	// („schließ das“) ausführt statt als frischer Befehl die App zu
	// öffnen. Deterministisch, kein Modellaufruf. Abbruch und
	// Nicht-Treffer führen nichts aus; eine neue vollständige
	// Äußerung oder eine abgelaufene Frage fällt normal durch.
	if e.convo != nil {
		ans := e.convo.AnswerPending(utterance, e.cfg.ConversationScope)
		switch ans.Kind {
		case conversation.AnswerResolved:
			dec := decision.ClarifiedDecision(ans)
			fmt.Printf("[RÜCKFRAGE] %q + %q -> %q\n", ans.Pending.Utterance, utterance, ans.ResolvedUtterance)
			return dec
		case conversation.AnswerCancelled:
			return router.Decision{Kind: router.ActionNone, Reason: "Rückfrage abgebrochen"}
		case conversation.AnswerUnmatched:
			return router.Decision{
				Kind:   router.ActionClarify,
				Text:   ans.Pending.Question,
				Reason: "Antwort ohne Treffer, Rückfrage wiederholt",
			}
		}
		// AnswerNone/AnswerReplaced/AnswerExpired: normal weiterrouten.
	}

	// 2b. Decision-Lane / Clarification-Gate: kurze Folge-Äußerungen gegen
	// das Gesprächsgedächtnis auflösen, ohne Modellaufruf. Mehrdeutig heißt
	// Rückfrage statt Raten/Abbrechen; „nochmal“ wiederholt die letzte
	// Aktion direkt. Eindeutige Einzelziele und alles ohne Treffer laufen
	// unverändert weiter in den Tier-0-Router (dort bleibt z. B. Strg+Y
	// für „nochmal“ ohne Verlauf erhalten). Die 2-Minuten-Grenze hält
	// alte Aktionen aus fremden Kontexten heraus.
	if e.convo != nil && e.convo.Enabled() && decision.LooksLikeReference(utterance) {
		res := e.convo.ResolveReference(utterance, e.cfg.ConversationScope, 2*time.Minute)
		if j := decision.Judge(decision.Signals{Resolution: res}); j.Verdict == decision.Clarify {
			// Absicht + Kandidaten merken, damit die Antwort
			// („Excel“) mit dieser Äußerung verbunden wird.
			e.convo.SetPending(conversation.PendingClarification{
				Utterance:  utterance,
				Question:   j.Question,
				Candidates: res.Candidates,
				Scope:      e.cfg.ConversationScope,
			})
			return router.Decision{
				Kind:   router.ActionClarify,
				Text:   j.Question,
				Reason: "Rückfrage statt Raten (" + j.Reason + ")",
			}
		}
		if dec, ok := decision.RepeatDecision(res); ok {
			return dec
		}
	}

	d := router.RouteGerman(utterance, win32.MatchKnownApp)

	// 3. Apply active platform search scope ("Geh zu Amazon" -> "Such mal nach Kopfhörern" stays on Amazon for 15s).
	if prev, ok := e.getRecentContext(15 * time.Second); ok {
		d = router.ApplySearchScope(utterance, d, prev)
	}

	// 4. Context-aware Screen-Aware routing: when an explicit In-App Search OR an unqualified search
	// ("such nach ...") happens inside a desktop app OR an interactive browser web app (WhatsApp, Gmail,
	// Shopify, Notion, Slack, etc. — anything other than a blank/Google search tab), hand it to the
	// Screen-Aware UIA-DOM Planner so it inspects the live UI before deciding between in-app search vs Google!
	if e.stepHook == nil {
		plannerEnabled := strings.ToLower(strings.TrimSpace(e.cfg.PlannerMode)) != "off"
		if d.Kind == router.ActionInAppSearch && plannerEnabled {
			d = router.Decision{
				Kind:   router.ActionNeedsPlan,
				Text:   utterance,
				Reason: "Screen-Aware Planer (App-Kontext)",
			}
		} else if d.Kind == router.ActionOpenURL && d.SearchQuery != "" && d.SearchEngine == "" {
			fg, _ := win32.ForegroundSnapshot()
			if isDesktopAppForInAppSearch(fg.ProcessName, fg.Title) || (plannerEnabled && isInteractiveBrowserWebApp(fg.ProcessName, fg.Title)) {
				if plannerEnabled {
					d = router.Decision{
						Kind:   router.ActionNeedsPlan,
						Text:   utterance,
						Reason: fmt.Sprintf("Screen-Aware Planer (%s)", fg.ProcessName),
					}
				} else {
					d = router.Decision{
						Kind:        router.ActionInAppSearch,
						SearchQuery: d.SearchQuery,
						Reason:      fmt.Sprintf("Kontext-App-Suche (%s)", fg.ProcessName),
					}
				}
			}
		}
	}
	return d
}

// isInteractiveBrowserWebApp returns true when a browser is showing an active page/web app
// (e.g. WhatsApp Web, Gmail, Shopify, Notion, ChatGPT) rather than a blank New Tab or Google search page.
func isInteractiveBrowserWebApp(procName, title string) bool {
	if !planner.IsBrowserProcess(procName) {
		return false
	}
	t := strings.ToLower(strings.TrimSpace(title))
	if t == "" {
		return false
	}
	// Strip trailing browser suffix (" - google chrome", " - microsoft edge", etc.)
	for _, suf := range []string{" - google chrome", " - microsoft edge", " - mozilla firefox", " - brave", " - opera", " - vivaldi"} {
		t = strings.TrimSuffix(t, suf)
	}
	t = strings.TrimSpace(t)
	if t == "" || t == "neuer tab" || t == "new tab" || t == "google" ||
		strings.HasSuffix(t, " - google suche") || strings.HasSuffix(t, " - google search") {
		return false
	}
	return true
}

// isDesktopAppForInAppSearch reports whether procName is a desktop application where an unqualified
// "such nach ..." should search inside the app rather than opening Google in a browser.
func isDesktopAppForInAppSearch(procName, title string) bool {
	proc := strings.ToLower(strings.TrimSpace(procName))
	if proc == "" || planner.IsBrowserProcess(proc) {
		return false
	}
	switch proc {
	case "windowsterminal.exe", "powershell.exe", "pwsh.exe", "cmd.exe", "conhost.exe":
		return false
	case "explorer.exe":
		// Desktop/taskbar has empty title; real Explorer folder windows have a title and search bar.
		return strings.TrimSpace(title) != "" && !strings.EqualFold(strings.TrimSpace(title), "program manager")
	default:
		return true
	}
}

func (e *Engine) runSingleStep(ctx context.Context, turnID uint64, utterance string, dec router.Decision, tStart time.Time) error {
	if e.isStale(turnID) || ctx.Err() != nil {
		return nil
	}
	if e.stepHook != nil {
		if err := e.stepHook(ctx, turnID, utterance, dec); err != nil {
			return err
		}
		if dec.Kind == router.ActionOpenApp || dec.Kind == router.ActionOpenURL ||
			dec.Kind == router.ActionTypeText || dec.Kind == router.ActionClickTarget ||
			dec.Kind == router.ActionInAppSearch {
			e.recordActionContext(utterance, dec, 0)
		}
		return nil
	}
	return e.executeDecision(ctx, turnID, utterance, dec, tStart)
}

func (e *Engine) handleWakeUtterance(ctx context.Context, utt win32.Utterance) {
	t0 := time.Now()
	if ctx.Err() != nil {
		return
	}

	sttCtx, sttCancel := context.WithTimeout(ctx, 6*time.Second)
	out, err := e.transcribeWAV(sttCtx, utt.WAV)
	sttCancel()
	if err != nil || ctx.Err() != nil {
		return
	}
	if out.Dropped {
		fmt.Println("[GATE] Äußerung verworfen: sicher fremde Stimme.")
		return
	}
	sttRes := stt.Result{Text: out.Text, Provider: out.STTProvider, LatencyMs: out.STTLatencyMs}
	text := strings.TrimSpace(sttRes.Text)
	if text == "" {
		return
	}
	// Silently discard ambient room conversations that neither mention the wake word nor fall inside an active wake window.
	wake := router.ExtractWakeCommand(text, e.cfg.WakeWord)
	if !wake.Triggered && !e.isWakeWindowOpen() && router.RouteGerman(text, nil).Kind != router.ActionCancel {
		return
	}
	if e.cfg.SaveLastClick {
		wavCopy := append([]byte(nil), utt.WAV...)
		go func() {
			_ = os.MkdirAll("artifacts", 0o755)
			_ = os.WriteFile(filepath.Join("artifacts", "last_audio.wav"), wavCopy, 0o644)
		}()
	}
	fmt.Printf("[LUNO GEHÖRT] %q (%.0f ms via %s | %.2fs Audio)\n", text, sttRes.LatencyMs, sttRes.Provider, utt.DurSec)
	// Pass the long-lived parent ctx so handleStreamEvent's beginTurn creates a fresh non-cancelled turn!
	// Die Gate-Bewertung reist mit dem Event, damit sie genau dieser
	// Äußerung zugeordnet wird (kein globales „letztes Gate“).
	e.handleStreamEvent(ctx, stt.StreamEvent{
		Transcript:  text,
		IsFinal:     true,
		SpeechFinal: true,
		Confidence:  0.95,
		ReceivedAt:  t0,
		Gate:        out.Gate,
		GateSet:     e.chain != nil,
	})
}

func (e *Engine) handlePTTUtterance(ctx context.Context, turnID uint64, sessionID uint64) {
	t0 := time.Now()
	e.overlay.SetStatus(win32.StateWorking, "ERKENNE")

	wav, durSec, rawPeak, err := e.audio.EndPTT(sessionID, e.cfg.PTTPostRollMs)
	if err != nil {
		fmt.Printf("[AUDIO] %v (%.2fs, Peak %.4f)\n", err, durSec, rawPeak)
		e.refreshIdleHUD()
		return
	}
	if e.cfg.SaveLastClick {
		wavCopy := append([]byte(nil), wav...)
		go func() {
			_ = os.MkdirAll("artifacts", 0o755)
			_ = os.WriteFile(filepath.Join("artifacts", "last_audio.wav"), wavCopy, 0o644)
		}()
	}
	if e.isStale(turnID) {
		return
	}

	out, err := e.transcribeWAV(ctx, wav)
	if err != nil {
		fmt.Printf("[STT-FEHLER] %v\n", err)
		e.overlay.SetStatus(win32.StateError, "STT FEHLER")
		time.AfterFunc(1200*time.Millisecond, e.refreshIdleHUD)
		return
	}
	// Gate-Bewertung an genau diesen Turn binden (Codex P0).
	e.setTurnGate(turnID, out.Gate)
	if out.Dropped {
		fmt.Println("[GATE] Äußerung verworfen: sicher fremde Stimme.")
		e.refreshIdleHUD()
		return
	}
	sttRes := stt.Result{Text: out.Text, Provider: out.STTProvider, LatencyMs: out.STTLatencyMs}
	if e.isStale(turnID) {
		return
	}
	text := strings.TrimSpace(sttRes.Text)
	if text == "" {
		fmt.Printf("[STT] (leer, %.2fs Audio, Peak %.3f, %.0f ms)\n", durSec, rawPeak, sttRes.LatencyMs)
		e.refreshIdleHUD()
		return
	}
	fmt.Printf("[GEHÖRT] %q (%.0f ms via %s | %.2fs Audio, Peak %.3f)\n", text, sttRes.LatencyMs, sttRes.Provider, durSec, rawPeak)

	// PTT bypasses wake-word requirement cleanly.
	if w := router.ExtractWakeCommand(text, e.cfg.WakeWord); w.Triggered && w.Command != "" {
		text = w.Command
	}
	e.executeUtteranceTurn(ctx, turnID, text, t0)
}

func (e *Engine) executeDecision(ctx context.Context, ep uint64, utterance string, dec router.Decision, tStart time.Time) error {
	if e.isStale(ep) || ctx.Err() != nil {
		return nil
	}

	// Destructive confirmation gate (5s TTL, bound to the exact foreground HWND).
	if dec.Kind == router.ActionConfirm {
		pend := e.takePendingConfirm()
		if pend == nil {
			fmt.Println("[INFO] Keine ausstehende Bestätigung.")
			return nil
		}
		fg, _ := win32.ForegroundSnapshot()
		if fg.HWND != pend.hwnd {
			fmt.Println("[SICHERHEIT] Vordergrundfenster hat sich geändert — Bestätigung verworfen.")
			return nil
		}
		// Sprecher-Bindung (Codex P0): Wurde die Bestätigung verlangt,
		// weil die auslösende Stimme unsicher war, zählt ein Sprach-„ja“
		// nur von einer sicher erkannten Stimme (Zone Pass). Ein
		// unsicheres „ja“ derselben fremden/unsicheren Stimme darf die
		// Aktion nicht freigeben — dann bleibt nur die physische
		// Bestätigung; die Anfrage bleibt bis zum Ablauf bestehen.
		if pend.speakerCritical {
			g := e.gateForTurn(ep)
			if !g.Enrolled || g.Zone != speakergate.ZonePass {
				e.restorePendingConfirm(pend)
				fmt.Println("[SICHERHEIT] Bestätigung abgelehnt: Die ursprüngliche Stimme war unsicher — ein unsicheres „ja“ reicht nicht. Physische Bestätigung nötig (oder Befehl mit sicher erkannter Stimme wiederholen).")
				e.overlay.SetStatus(win32.StateError, "BESTÄTIGUNG ABGELEHNT")
				return nil
			}
		}
		pend.decision.Confirmed = true
		return e.executeDecision(ctx, ep, pend.utterance, pend.decision, tStart)
	}
	if dec.Kind == router.ActionCancel {
		e.clearPendingConfirm()
		e.cancelActiveTurn()
		fmt.Println("[ABBRUCH] Aktion verworfen.")
		return nil
	}
	// Decision-Lane: riskant und unbestätigt heißt erst bestätigen lassen
	// (bestehendes 5-s-Gate, an das Vordergrund-HWND gebunden). Das
	// Sprecher-Gate wirkt als Metadatum: riskant + Stimme unsicher
	// (Zone „mark“) braucht ebenfalls eine Bestätigung.
	sig := decision.FromDecision(dec)
	speakerCrit := e.speakerNeedsConfirm(dec, e.gateForTurn(ep))
	if speakerCrit {
		sig.SpeakerUncertain = true
	}
	if j := decision.Judge(sig); j.Verdict == decision.Confirm && !e.dryRun.Load() {
		fg, _ := win32.ForegroundSnapshot()
		e.setPendingConfirm(dec, utterance, fg.HWND, speakerCrit)
		if speakerCrit {
			fmt.Printf("[BESTÄTIGUNG] Kritische Aktion (%s) — Stimme unsicher: „ja“ zählt nur mit sicher erkannter Stimme, sonst physisch bestätigen (5 s).\n", dec.Reason)
		} else {
			fmt.Printf("[BESTÄTIGUNG] Kritische Aktion (%s) — sag innerhalb von 5 s \"ja\" zum Ausführen.\n", dec.Reason)
		}
		e.overlay.SetStatus(win32.StateWorking, "BESTAETIGEN")
		return nil
	}

	switch dec.Kind {
	case router.ActionNone:
		return nil

	case router.ActionClarify:
		// Clarification-Gate: nichts ausführen, eine kurze Rückfrage.
		// Kein TTS vorhanden; Ausgabe wie beim Confirm-Gate über
		// Konsole/Overlay, Antwort kommt als nächste Äußerung.
		fmt.Printf("[RÜCKFRAGE] %s\n", dec.Text)
		e.overlay.SetStatus(win32.StateWorking, "RUECKFRAGE")
		return nil

	case router.ActionOpenApp:
		if e.dryRun.Load() {
			fmt.Printf("[DRY-RUN] App öffnen/fokussieren: %s\n", dec.AppName)
			e.recordActionContext(utterance, dec, 0)
			return nil
		}
		msg, err := win32.OpenOrFocusApp(dec.AppName)
		if err != nil {
			return err
		}
		fg, _ := win32.ForegroundSnapshot()
		e.recordActionContext(utterance, dec, fg.HWND)
		e.journal.Record(msg, false)
		fmt.Printf("[AKTION] %s (gesamt %.0f ms)\n", msg, msSince(tStart))
		return nil

	case router.ActionOpenURL:
		if e.dryRun.Load() {
			fmt.Printf("[DRY-RUN] URL öffnen: %s\n", dec.URL)
			e.recordActionContext(utterance, dec, 0)
			return nil
		}
		if err := win32.OpenSafeURL(dec.URL); err != nil {
			return err
		}
		fg, _ := win32.ForegroundSnapshot()
		e.recordActionContext(utterance, dec, fg.HWND)
		e.journal.Record("URL: "+dec.URL, false)
		fmt.Printf("[AKTION] Webseite geöffnet: %s (gesamt %.0f ms)\n", dec.URL, msSince(tStart))
		return nil

	case router.ActionTypeText:
		isReplace := strings.HasPrefix(dec.Reason, "Korrektur")
		fgBefore, _ := win32.ForegroundSnapshot()
		if e.dryRun.Load() {
			fmt.Printf("[DRY-RUN] Tippen: %q\n", dec.Text)
			e.recordActionContext(utterance, dec, fgBefore.HWND)
			return nil
		}
		// On dictation/typing correction, replace ONLY if the foreground window is STILL the exact same window.
		// Prefer exact Backspace deletion for short previously typed text (works in search boxes like WhatsApp
		// where Ctrl+Z does nothing); fall back to Ctrl+Z for longer text.
		if isReplace {
			if prev, ok := e.getRecentContext(30 * time.Second); ok && prev.WindowHWND != 0 && prev.WindowHWND == fgBefore.HWND {
				prevRunes := len([]rune(prev.TypedText))
				if prevRunes > 0 && prevRunes <= 40 {
					for i := 0; i < prevRunes; i++ {
						_ = win32.PressHotkey([]string{"backspace"})
					}
					time.Sleep(35 * time.Millisecond)
				} else {
					_ = win32.PressHotkey([]string{"ctrl", "z"})
					time.Sleep(40 * time.Millisecond)
				}
			}
		}
		if err := win32.TypeText(dec.Text, func() bool { return e.isStale(ep) || ctx.Err() != nil }); err != nil {
			return err
		}
		e.recordActionContext(utterance, dec, fgBefore.HWND)
		e.journal.Record("Text getippt", true)
		fmt.Printf("[AKTION] Getippt (%d Zeichen, gesamt %.0f ms)\n", len([]rune(dec.Text)), msSince(tStart))
		return nil

	case router.ActionUndo:
		last, hasLast := e.journal.Last()
		if e.dryRun.Load() {
			fmt.Printf("[DRY-RUN] Rückgängig (Strg+Z)\n")
			return nil
		}
		if err := win32.PressHotkey([]string{"ctrl", "z"}); err != nil {
			return err
		}
		if hasLast {
			fmt.Printf("[RÜCKGÄNGIG] Strg+Z gesendet (letzte Aktion: %s)\n", last.Summary)
		} else {
			fmt.Println("[RÜCKGÄNGIG] Strg+Z gesendet.")
		}
		return nil

	case router.ActionHotkey:
		if e.dryRun.Load() {
			fmt.Printf("[DRY-RUN] Hotkey: %v\n", dec.Keys)
			return nil
		}
		if err := win32.PressHotkey(dec.Keys); err != nil {
			return err
		}
		e.journal.Record(fmt.Sprintf("Hotkey %v", dec.Keys), false)
		fmt.Printf("[AKTION] Hotkey %v (gesamt %.0f ms)\n", dec.Keys, msSince(tStart))
		return nil

	case router.ActionScroll:
		if e.dryRun.Load() {
			fmt.Printf("[DRY-RUN] Scroll: %d\n", dec.ScrollNotches)
			return nil
		}
		if err := win32.ScrollWheel(dec.ScrollNotches); err != nil {
			return err
		}
		fmt.Printf("[AKTION] Gesrollt (%d, gesamt %.0f ms)\n", dec.ScrollNotches, msSince(tStart))
		return nil

	case router.ActionClickAt:
		pt, ok := win32.CursorPos()
		if !ok {
			return fmt.Errorf("Cursorposition nicht lesbar")
		}
		e.overlay.FlashTargetRing(int(pt.X), int(pt.Y), 400)
		if e.dryRun.Load() {
			fmt.Printf("[DRY-RUN] Direktklick (%s) bei (%d, %d)\n", dec.ClickButton, pt.X, pt.Y)
			return nil
		}
		if err := win32.MoveAndClick(int(pt.X), int(pt.Y), dec.ClickButton); err != nil {
			return err
		}
		e.journal.Record(fmt.Sprintf("Klick bei (%d,%d)", pt.X, pt.Y), false)
		fmt.Printf("[AKTION] Direktklick (%s) bei (%d, %d) (gesamt %.0f ms)\n", dec.ClickButton, pt.X, pt.Y, msSince(tStart))
		return nil

	case router.ActionClickTarget:
		if err := e.groundAndClick(ctx, ep, dec.VisualTarget, dec.ClickButton, dec.NeedsCursorHalo, tStart); err != nil {
			return err
		}
		fg, _ := win32.ForegroundSnapshot()
		e.recordActionContext(utterance, dec, fg.HWND)
		return nil

	case router.ActionInAppSearch:
		return e.executeInAppSearch(ctx, ep, utterance, dec, tStart)

	case router.ActionNeedsPlan:
		return e.runPlannedTask(ctx, ep, utterance, dec.NeedsCursorHalo, tStart)
	}
	return nil
}

func (e *Engine) executeInAppSearch(ctx context.Context, ep uint64, utterance string, dec router.Decision, tStart time.Time) error {
	if e.isStale(ep) || ctx.Err() != nil {
		return nil
	}
	if e.dryRun.Load() {
		appLabel := dec.AppName
		if appLabel == "" {
			appLabel = "aktives Fenster"
		}
		fmt.Printf("[DRY-RUN] App-Suche (%s): %q\n", appLabel, dec.SearchQuery)
		e.recordActionContext(utterance, dec, 0)
		return nil
	}

	if dec.AppName != "" {
		if _, err := win32.OpenOrFocusApp(dec.AppName); err != nil {
			return err
		}
		time.Sleep(140 * time.Millisecond)
		if e.isStale(ep) || ctx.Err() != nil {
			return nil
		}
	}

	fg, _ := win32.ForegroundSnapshot()
	if fg.HWND == 0 {
		return fmt.Errorf("kein aktives Fenster für App-Suche %q", dec.SearchQuery)
	}

	// Query UIA once to locate a direct search input or search trigger button (and check password guard).
	uiaSnap, uiaErr := win32.DefaultUIA().SnapshotWindow(ctx, fg.HWND, 250*time.Millisecond)
	if v := privacy.Check(e.cfg.PrivacyGuard, privacy.WindowInfo{
		ProcessName:       fg.ProcessName,
		Title:             fg.Title,
		HasPasswordFields: fg.HasPasswordFields || (uiaErr == nil && uiaSnap.HasPassword),
	}); v.Blocked {
		e.overlay.SetStatus(win32.StatePrivacyPaused, "PRIVAT-PAUSE")
		fmt.Printf("[PRIVAT-SCHUTZ] %s\n", v.Reason)
		return fmt.Errorf("Privat-Schutz aktiv: %s", v.Reason)
	}

	usedMethod := "hotkey"
	typed := false
	if uiaErr == nil && len(uiaSnap.Elements) > 0 {
		cands := make([]grounding.UIACandidate, 0, len(uiaSnap.Elements))
		for _, el := range uiaSnap.Elements {
			cands = append(cands, grounding.UIACandidate{
				Name:              el.Name,
				AutomationID:      el.AutomationID,
				ControlType:       el.ControlType,
				Left:              int(el.Bounds.Left),
				Top:               int(el.Bounds.Top),
				Right:             int(el.Bounds.Right),
				Bottom:            int(el.Bounds.Bottom),
				KeyboardFocusable: el.KeyboardFocusable,
				HasKeyboardFocus:  el.HasKeyboardFocus,
				IsPassword:        el.IsPassword,
			})
		}
		if res, isDirectInput, ok := grounding.FindUIASearchControl(cands, uiaSnap.LatencyMs); ok {
			e.overlay.FlashTargetRing(res.ScreenX, res.ScreenY, 350)
			if err := win32.MoveAndClick(res.ScreenX, res.ScreenY, "left"); err != nil {
				return err
			}
			if isDirectInput {
				usedMethod = "UIA-Suchfeld (" + res.TargetHint + ")"
				time.Sleep(80 * time.Millisecond)
				_ = win32.PressHotkey([]string{"ctrl", "a"})
				time.Sleep(30 * time.Millisecond)
				typed = true
			} else {
				usedMethod = "UIA-Suchbutton (" + res.TargetHint + ")"
				time.Sleep(160 * time.Millisecond)
				foc, ferr := win32.DefaultUIA().FocusedElement(ctx, 120*time.Millisecond)
				if ferr == nil && foc.Found && foc.IsPassword {
					return fmt.Errorf("App-Suche abgebrochen: Fokus landete auf einem Passwortfeld")
				}
				if ferr == nil && foc.Found && (foc.ControlType == 50004 || foc.ControlType == 50003 || foc.ControlType == 50030) {
					typed = true
				}
			}
		}
	}

	if !typed {
		keys := []string{"ctrl", "f"}
		procLow := strings.ToLower(strings.TrimSpace(fg.ProcessName))
		if procLow == "explorer.exe" || procLow == "outlook.exe" {
			keys = []string{"ctrl", "e"}
		}
		usedMethod = "Hotkey " + strings.Join(keys, "+")
		if err := win32.PressHotkey(keys); err != nil {
			return err
		}
		time.Sleep(120 * time.Millisecond)
	}

	if e.isStale(ep) || ctx.Err() != nil {
		return nil
	}
	if err := win32.TypeText(dec.SearchQuery, func() bool { return e.isStale(ep) || ctx.Err() != nil }); err != nil {
		return err
	}
	e.recordActionContext(utterance, dec, fg.HWND)
	e.journal.Record(fmt.Sprintf("App-Suche %q (%s)", dec.SearchQuery, usedMethod), false)
	fmt.Printf("[AKTION] App-Suche in %s via %s: %q (gesamt %.0f ms)\n",
		fg.ProcessName, usedMethod, dec.SearchQuery, msSince(tStart))
	return nil
}

func (e *Engine) groundAndClick(ctx context.Context, ep uint64, target, button string, cursorHalo bool, tStart time.Time) error {
	e.overlay.SetStatus(win32.StateWorking, "SUCHE ZIEL")

	fg, controls := win32.ForegroundSnapshot()
	if fg.HWND == 0 {
		return fmt.Errorf("kein aktives Vordergrundfenster für Klick auf %q", target)
	}

	// Stage A: Win32 Fast-Path (< 1 ms, 0 tokens, completely offline)
	fastControls := make([]grounding.FastControl, 0, len(controls))
	for _, c := range controls {
		cx, cy := c.Center()
		fastControls = append(fastControls, grounding.FastControl{
			Name:      c.Name,
			CenterX:   cx,
			CenterY:   cy,
			Sensitive: c.Sensitive,
		})
	}
	if res, ok := grounding.TryWin32FastMatch(target, fastControls); ok {
		return e.applyClick(ctx, ep, fg.HWND, res, button, nil, 0, 0, tStart)
	}

	// Stage B: Windows UI-Automation Fast-Path (~58 ms, offline, 0 tokens — works in Antigravity, Chrome, Electron!)
	// Skip UIA when the user explicitly gave a cursor-relative deictic phrase ("dort drüben").
	uiaHasPassword := false
	if !cursorHalo {
		if uiaSnap, err := win32.DefaultUIA().SnapshotWindow(ctx, fg.HWND, 220*time.Millisecond); err == nil {
			uiaHasPassword = uiaSnap.HasPassword
			if !uiaHasPassword && len(uiaSnap.Elements) > 0 {
				cands := make([]grounding.UIACandidate, 0, len(uiaSnap.Elements))
				for _, el := range uiaSnap.Elements {
					cands = append(cands, grounding.UIACandidate{
						Name:              el.Name,
						AutomationID:      el.AutomationID,
						ControlType:       el.ControlType,
						Left:              int(el.Bounds.Left),
						Top:               int(el.Bounds.Top),
						Right:             int(el.Bounds.Right),
						Bottom:            int(el.Bounds.Bottom),
						KeyboardFocusable: el.KeyboardFocusable,
						HasKeyboardFocus:  el.HasKeyboardFocus,
						IsPassword:        el.IsPassword,
					})
				}
				if res, ok := grounding.TryUIAMatch(target, cands, uiaSnap.LatencyMs); ok {
					return e.applyClick(ctx, ep, fg.HWND, res, button, nil, 0, 0, tStart)
				}
			}
		}
	}

	// Privacy Guard check BEFORE taking/uploading any screenshot to Cloudflare!
	if v := privacy.Check(e.cfg.PrivacyGuard, privacy.WindowInfo{
		ProcessName:       fg.ProcessName,
		Title:             fg.Title,
		HasPasswordFields: fg.HasPasswordFields || uiaHasPassword,
	}); v.Blocked {
		e.overlay.SetStatus(win32.StatePrivacyPaused, "PRIVAT-PAUSE")
		fmt.Printf("[PRIVAT-SCHUTZ] %s\n", v.Reason)
		time.AfterFunc(2000*time.Millisecond, e.refreshIdleHUD)
		return fmt.Errorf("Privat-Schutz aktiv: %s", v.Reason)
	}

	// Retrieve cached frame ONLY if bound to the EXACT same foreground HWND; otherwise capture fresh.
	frame, err := e.capturer.LatestFrameForWindow(fg.HWND, 900*time.Millisecond)
	if err != nil {
		return fmt.Errorf("Screenshot fehlgeschlagen: %w", err)
	}
	// Fail-closed provenance check: verify frame's captured window matches fg.HWND and passes privacy guard.
	if frame.Window.HWND != fg.HWND {
		return fmt.Errorf("Fenster wechselte während der Bildschirmaufnahme — Klick verworfen")
	}
	if v := privacy.Check(e.cfg.PrivacyGuard, privacy.WindowInfo{
		ProcessName:       frame.Window.ProcessName,
		Title:             frame.Window.Title,
		HasPasswordFields: frame.Window.HasPasswordFields,
	}); v.Blocked {
		e.overlay.SetStatus(win32.StatePrivacyPaused, "PRIVAT-PAUSE")
		fmt.Printf("[PRIVAT-SCHUTZ] %s\n", v.Reason)
		return fmt.Errorf("Privat-Schutz aktiv: %s", v.Reason)
	}
	if e.isStale(ep) || ctx.Err() != nil {
		return nil
	}

	curRelX, curRelY := -1, -1
	if cursorHalo {
		if pt, ok := win32.CursorPos(); ok {
			curRelX = int(pt.X - frame.Bounds.Left)
			curRelY = int(pt.Y - frame.Bounds.Top)
		}
	}

	res, err := e.grounder.Ground(
		ctx,
		frame.Image,
		int(frame.Bounds.Left),
		int(frame.Bounds.Top),
		target,
		cursorHalo,
		curRelX,
		curRelY,
	)
	if err != nil {
		return err
	}
	return e.applyClick(ctx, ep, fg.HWND, res, button, frame, int(frame.Bounds.Left), int(frame.Bounds.Top), tStart)
}

func (e *Engine) applyClick(ctx context.Context, ep uint64, expectedHWND uintptr, res grounding.GroundResult, button string, frame *win32.ScreenFrame, originX, originY int, tStart time.Time) error {
	if e.isStale(ep) || ctx.Err() != nil {
		return fmt.Errorf("Klick abgebrochen")
	}
	// Kauf-Gate am letzten Ausführungspunkt des klassischen Pfads
	// (Codex P0): Checkout-Klicks laufen hier nie ohne den
	// Bestätigungsfluss durch — egal, welche Stufe das Ziel fand.
	if !e.dryRun.Load() {
		if blocked, reason := e.purchaseBlocked(res.TargetHint); blocked {
			fmt.Printf("[KAUF-GATE] Klick auf %q blockiert: %s\n", res.TargetHint, reason)
			return fmt.Errorf("Kauf-Gate: %s", reason)
		}
	}
	// Verify foreground window did not switch while Clef-2 was in flight.
	if expectedHWND != 0 {
		curFg, _ := win32.ForegroundSnapshot()
		if curFg.HWND != expectedHWND {
			j := decision.Judge(decision.Signals{WindowChanged: true})
			return decision.StaleError{Judgment: j}
		}
	}
	if button == "" {
		button = "left"
	}
	e.overlay.FlashTargetRing(res.ScreenX, res.ScreenY, 450)

	if e.dryRun.Load() {
		fmt.Printf("[DRY-RUN] %s -> (%d, %d) [%s/%s | Grounding %.0f ms | Gesamt %.0f ms]\n",
			res.Source, res.ScreenX, res.ScreenY, res.CoarseCell, res.FineCell, res.LatencyMs, msSince(tStart))
	} else {
		if err := win32.MoveAndClick(res.ScreenX, res.ScreenY, button); err != nil {
			return err
		}
		e.journal.Record(fmt.Sprintf("Klick %q (%d,%d)", res.TargetHint, res.ScreenX, res.ScreenY), false)
		fmt.Printf("[KLICK] %s -> (%d, %d) [%s/%s | S1:%.0fms S2:%.0fms | Gesamt %.0f ms]\n",
			res.Source, res.ScreenX, res.ScreenY, res.CoarseCell, res.FineCell, res.Stage1Ms, res.Stage2Ms, msSince(tStart))
	}

	// Write diagnostic click proof asynchronously AFTER executing the click (0 ms critical-path cost).
	if e.cfg.SaveLastClick && frame != nil {
		proofPath := e.cfg.LastClickPath
		if proofPath == "" {
			proofPath = filepath.Join("artifacts", "last_click.png")
		}
		imgRef := frame.Image
		rx, ry := res.ScreenX-originX, res.ScreenY-originY
		go func() {
			_ = grounding.SaveClickProof(imgRef, rx, ry, proofPath)
		}()
	}
	return nil
}

type plannerScreenState struct {
	hwnd       uintptr
	procName   string
	title      string // Fenstertitel des Vordergrundfensters (für die Zielprüfung)
	screenCtx  string
	idMap      map[int]win32.UIAElement
	truncated  bool      // UIA-Snapshot abgeschnitten: Abwesenheit ist kein Beweis (goalcheck)
	focused    string    // Name des fokussierten Elements, "" wenn unbekannt
	capturedAt time.Time // Snapshot-Zeitpunkt für das abort_stale-Gate
}

// Altersgrenzen für das abort_stale-Gate (Annahmen, nicht gemessen):
// Der Planer hat ein 6-s-Timeout, 20 s ist eine reine Sanity-Grenze
// gegen Hänger/Systemschlaf – der eigentliche Schutz im Planer ist
// der Fensterwechsel-Check. Im Live-Modus ist observe_screen ->
// click_id unbegrenzt alt möglich; 60 s lassen eine kurze Rückfrage
// zu, danach muss das Modell neu beobachten (billig, kein Abbruch
// für den Nutzer).
const (
	plannerSnapshotMaxAge = 20 * time.Second
	liveSnapshotMaxAge    = 60 * time.Second
	// Begrenzte Neu-Beobachtungen, wenn sich der Bildschirm während
	// der Planung ändert; danach ehrlicher Abbruch statt Token-Loop.
	maxStaleReobserves = 2
)

// staleGateSignals baut die Veraltet-Signale für einen Snapshot:
// Alter (nur wenn Zeitstempel vorhanden) und Fensterwechsel (nur
// wenn beide HWNDs bekannt sind – unbekannt heißt kein Einwand,
// sonst False Blocks bei flakiger Abfrage).
func staleGateSignals(screen plannerScreenState, maxAge time.Duration) decision.Signals {
	sig := decision.Signals{SnapshotMaxAge: maxAge}
	if !screen.capturedAt.IsZero() {
		sig.SnapshotAge = time.Since(screen.capturedAt)
	}
	if screen.hwnd != 0 {
		if curFg, _ := win32.ForegroundSnapshot(); curFg.HWND != 0 && curFg.HWND != screen.hwnd {
			sig.WindowChanged = true
		}
	}
	return sig
}

func uiaTypeLabel(ct int32) string {
	switch ct {
	case 50000:
		return "Button"
	case 50003:
		return "ComboBox"
	case 50004:
		return "Edit"
	case 50005:
		return "Link"
	case 50011:
		return "MenuItem"
	case 50019:
		return "Tab"
	case 50030:
		return "Document"
	default:
		return "Control"
	}
}

func (e *Engine) capturePlannerScreenContext(ctx context.Context) plannerScreenState {
	capturedAt := time.Now()
	fg, _ := win32.ForegroundSnapshot()
	activeTitle := strings.TrimSpace(fg.ProcessName + " — " + fg.Title)

	// If active window is blocked (or has UIA password fields), exclude its own process name from openWins too.
	activeBlocked := privacy.Check(e.cfg.PrivacyGuard, privacy.WindowInfo{
		ProcessName:       fg.ProcessName,
		Title:             fg.Title,
		HasPasswordFields: fg.HasPasswordFields,
	}).Blocked
	// Open-window summaries are independent of the UIA snapshot;
	// run them in parallel instead of serially after it.
	openWinsCh := make(chan []win32.TopWindowSummary, 1)
	go func() { openWinsCh <- win32.OpenWindowSummaries() }()
	var uiaSnap win32.UIASnapshot
	var uiaErr error
	if !activeBlocked && fg.HWND != 0 {
		uiaSnap, uiaErr = win32.DefaultUIA().SnapshotWindow(ctx, fg.HWND, 260*time.Millisecond)
		if uiaErr == nil && privacy.Check(e.cfg.PrivacyGuard, privacy.WindowInfo{
			ProcessName:       fg.ProcessName,
			Title:             fg.Title,
			HasPasswordFields: fg.HasPasswordFields || uiaSnap.HasPassword,
		}).Blocked {
			activeBlocked = true
		}
	}

	// Collect ONLY non-sensitive process names of open background windows (never leak private titles or blocked active app).
	var openWins []string
	seenProc := map[string]bool{}
	for _, w := range <-openWinsCh {
		if activeBlocked && w.HWND == fg.HWND {
			continue
		}
		if privacy.Check(e.cfg.PrivacyGuard, privacy.WindowInfo{
			ProcessName: w.ProcessName,
			Title:       w.Title,
		}).Blocked {
			continue
		}
		proc := strings.ToLower(strings.TrimSpace(w.ProcessName))
		if proc != "" && !seenProc[proc] {
			seenProc[proc] = true
			openWins = append(openWins, proc)
		}
	}

	if activeBlocked {
		return plannerScreenState{
			hwnd:       fg.HWND,
			procName:   fg.ProcessName,
			title:      fg.Title,
			screenCtx:  planner.FormatScreenContext("[geschütztes Fenster]", "", openWins, nil),
			idMap:      map[int]win32.UIAElement{},
			capturedAt: capturedAt,
		}
	}

	focusedDesc := ""
	if foc, ferr := win32.DefaultUIA().FocusedElement(ctx, 80*time.Millisecond); ferr == nil && foc.Found && !foc.IsPassword {
		// Verify foreground HWND didn't change before trusting FocusedElement for this window.
		if curFg, _ := win32.ForegroundSnapshot(); curFg.HWND == fg.HWND {
			focusedDesc = fmt.Sprintf("%s %q", uiaTypeLabel(foc.ControlType), strings.TrimSpace(foc.Name))
		}
	}

	idMap := make(map[int]win32.UIAElement)
	capped := false // ID-Tabelle bei 128 Elementen gekappt (goalcheck: Abwesenheit dann kein Beweis)
	var elems []planner.ScreenElement
	if uiaErr == nil && len(uiaSnap.Elements) > 0 {
		nextID := 1
		seenLabel := map[string]int{}
		for _, el := range uiaSnap.Elements {
			if nextID > 128 {
				capped = true
				break
			}
			if el.IsPassword {
				continue
			}
			w := int(el.Bounds.Right - el.Bounds.Left)
			h := int(el.Bounds.Bottom - el.Bounds.Top)
			if w < 8 || h < 8 {
				continue
			}
			name := strings.TrimSpace(el.Name)
			aid := strings.TrimSpace(el.AutomationID)
			if name == "" && aid == "" {
				continue
			}
			// Deduplicate repetitive identical row-action buttons (e.g. 15x "Archive conversation")
			// so key toolbar/search/input elements later in the UIA tree are never clipped.
			if el.ControlType == 50000 && name != "" {
				key := strings.ToLower(name)
				seenLabel[key]++
				if seenLabel[key] > 2 {
					continue
				}
			}
			cx := int(el.Bounds.Left+el.Bounds.Right) / 2
			cy := int(el.Bounds.Top+el.Bounds.Bottom) / 2
			idMap[nextID] = el
			elems = append(elems, planner.ScreenElement{
				ID:           nextID,
				Kind:         uiaTypeLabel(el.ControlType),
				Name:         name,
				AutomationID: aid,
				CenterX:      cx,
				CenterY:      cy,
				Focused:      el.HasKeyboardFocus,
			})
			nextID++
		}
	}

	focusedName := ""
	for _, el := range idMap {
		if el.HasKeyboardFocus {
			focusedName = strings.TrimSpace(el.Name)
			break
		}
	}
	return plannerScreenState{
		hwnd:       fg.HWND,
		procName:   fg.ProcessName,
		title:      fg.Title,
		screenCtx:  planner.FormatScreenContext(activeTitle, focusedDesc, openWins, elems),
		idMap:      idMap,
		truncated:  uiaSnap.Truncated || capped,
		focused:    focusedName,
		capturedAt: capturedAt,
	}
}

func (e *Engine) runPlannedTask(ctx context.Context, ep uint64, utterance string, cursorHalo bool, tStart time.Time) error {
	e.overlay.SetStatus(win32.StateWorking, "PLANE")
	e.hooks.SetPlanActive(true)
	defer e.hooks.SetPlanActive(false)

	var executedSummary []string
	var executedSteps []planner.Step // für die deterministische Zielprüfung (goalderive.go)
	guard := &loopguard.Tracker{}
	prevFingerprint := ""
	var lastActionAt time.Time
	goalCheckNote := ""
	staleReobserves := 0
	staleNote := ""
	for pass := 0; pass < loopguard.DefaultMaxPasses; pass++ {
		if e.isStale(ep) || ctx.Err() != nil {
			fmt.Println("[PLAN] Durch Benutzer/Barge-In abgebrochen.")
			return nil
		}
		// Post-action settle: the snapshot for this pass must provably be
		// taken after the last action, never from before it.
		if !lastActionAt.IsZero() {
			if wait := time.Until(lastActionAt.Add(150 * time.Millisecond)); wait > 0 {
				time.Sleep(wait)
			}
		}
		snapStart := time.Now()
		screen := e.capturePlannerScreenContext(ctx)
		snapMs := msSince(snapStart)
		fingerprint := loopguard.Fingerprint(screen.screenCtx)
		if j := decision.Judge(decision.Signals{Loop: guard.BeginPass(fingerprint), HasLoop: true}); j.Verdict == decision.Abort {
			return fmt.Errorf("Aufgabe nach %d Durchläufen ohne Zielerreichung gestoppt (%s)", loopguard.DefaultMaxPasses, j.Reason)
		}
		if pass > 0 {
			if j := decision.Judge(decision.Signals{Loop: guard.RecordOutcome(fingerprint != prevFingerprint), HasLoop: true}); j.Verdict == decision.Abort {
				return fmt.Errorf("Bildschirm unverändert trotz Aktion — Schleife als festgefahren gestoppt (%s)", j.Reason)
			}
		}
		prevFingerprint = fingerprint
		recent := e.recentTurnsPrompt()
		if staleNote != "" {
			if recent != "" {
				recent += "\n" + staleNote
			} else {
				recent = staleNote
			}
			staleNote = ""
		}
		if pass > 0 && len(executedSummary) > 0 {
			note := "Bereits ausgeführte Schritte: " + strings.Join(executedSummary, ", ") +
				". Du siehst jetzt den aktualisierten Bildschirm nach diesen Schritten. Prüfe, ob das Ziel des Sprachbefehls erreicht ist: Wenn ja, antworte mit []. Wenn nein, führe den nächsten einzelnen Schritt aus und ende mit reobserve, damit du das Ergebnis siehst. Ein einzelner Klick beendet eine mehrschrittige Aufgabe nicht."
			if goalCheckNote != "" {
				note += " " + goalCheckNote
			}
			if recent != "" {
				recent += "\n" + note
			} else {
				recent = note
			}
		}

		// Bounded interaction budget so stale plans never execute late.
		pCtx, pCancel := context.WithTimeout(ctx, 6*time.Second)
		planStart := time.Now()
		steps, provider, err := e.planner.PlanWithScreen(pCtx, utterance, screen.screenCtx, recent)
		planMs := msSince(planStart)
		pCancel()
		fmt.Printf("[LATENZ] pass=%d snapshot=%.0fms planer=%.0fms gesamt=%.0fms\n", pass, snapMs, planMs, msSince(tStart))
		if err != nil {
			if pass == 0 {
				if fb := router.RouteGerman(utterance, win32.MatchKnownApp); fb.Kind == router.ActionInAppSearch {
					fmt.Printf("[PLAN-FALLBACK] Planer nicht erreichbar (%v) -> nutze lokale App-Suche\n", err)
					return e.executeInAppSearch(ctx, ep, utterance, fb, tStart)
				}
			}
			return fmt.Errorf("Planung fehlgeschlagen (%s): %w", provider, err)
		}
		if len(steps) == 0 {
			if pass == 0 || len(executedSummary) == 0 {
				fmt.Printf("[PLAN] Keine eindeutige Aktion für %q (%s)\n", utterance, provider)
				return nil
			}
			// Deterministische Zielprüfung vor jeder Fertig-Akzeptanz:
			// Ist der Endzustand maschinell prüfbar (goalcheck), zählt
			// der Beweis, nicht die Modell-Einschätzung. Reached beendet
			// sofort; ein hartes NotReached (z. B. falscher Vordergrund-
			// Prozess nach open_app) darf nie als „fertig“ durchgehen.
			hardUnmet := ""
			if dg, ok := deriveGoal(executedSteps); ok {
				res := goalcheck.Evaluate(dg.goal, goalView(screen))
				switch {
				case res.Status == goalcheck.Reached:
					fmt.Printf("[PLAN] Ziel deterministisch bestätigt: %s\n", dg.goal.Desc)
					return nil
				case res.Status == goalcheck.NotReached && dg.hard:
					hardUnmet = res.Reason
					fmt.Printf("[PLAN] Zielprüfung: nachweislich nicht erreicht (%s)\n", res.Reason)
				default:
					fmt.Printf("[PLAN] Zielprüfung ohne hartes Urteil (%s: %s)\n", res.Status, res.Reason)
				}
			}
			// The model may not silently declare a multi-step task done
			// after one click. First empty plan triggers an explicit goal
			// check on a fresh snapshot; only the second is accepted.
			if j := decision.JudgeEmptyPlan(guard.EmptyPlanAfterAction()); j.Verdict != decision.Done {
				fmt.Println("[PLAN] Leerer Plan nach Aktion — ausdrückliche Zielprüfung statt stillem Ende")
				goalCheckNote = "Du hast eben keinen Schritt vorgeschlagen, obwohl die Aufgabe möglicherweise nicht fertig ist. Sieh dir den Bildschirm genau an: Ist das Ziel wirklich erreicht, antworte []. Sonst mache den nächsten Schritt."
				if hardUnmet != "" {
					goalCheckNote = "Die automatische Zielprüfung zeigt: " + hardUnmet + ". Das Ziel ist damit nachweislich NICHT erreicht. Sieh dir den Bildschirm an und mache den Schritt, der das Ziel wirklich herstellt."
				}
				lastActionAt = time.Now()
				continue
			}
			if hardUnmet != "" {
				return fmt.Errorf("Ziel nachweislich nicht erreicht: %s", hardUnmet)
			}
			fmt.Println("[PLAN] Ziel nach Prüfung als erreicht akzeptiert (done)")
			return nil
		}
		// abort_stale-Gate vor der Ausführung: Hat das Fenster während
		// der Planung gewechselt (oder ist der Snapshot uralt), träfen
		// fenstergebundene Schritte das falsche Fenster – auch type/
		// hotkey/scroll, die applyClick nicht absichert. Deterministisch,
		// ohne Modellaufruf; begrenzt neu beobachten statt abbrechen.
		// Pläne, die das Fenster selbst wechseln (open_app/open_url
		// zuerst), sind nicht an den Snapshot gebunden.
		ops := make([]string, len(steps))
		for i, st := range steps {
			ops[i] = st.Op
		}
		if _, bound := decision.FirstWindowBoundOp(ops); bound {
			if j := decision.Judge(staleGateSignals(screen, plannerSnapshotMaxAge)); j.Verdict == decision.AbortStale {
				if staleReobserves < maxStaleReobserves {
					staleReobserves++
					fmt.Printf("[PLAN] abort_stale (%s): %s Ich beobachte neu (%d/%d).\n",
						j.Reason, j.Message, staleReobserves, maxStaleReobserves)
					staleNote = "Der Bildschirm hat sich während der Planung verändert (" + j.Reason +
						"), der vorige Plan wurde nicht ausgeführt. Plane nur auf Grundlage des aktuellen Bildschirms neu."
					lastActionAt = time.Now()
					continue
				}
				return fmt.Errorf("%w Bitte sag den Befehl noch einmal.", decision.StaleError{Judgment: j})
			}
		}
		if v := guard.RecordPlan(planSignature(steps)); v != loopguard.Continue {
			j := decision.Judge(decision.Signals{Loop: v, HasLoop: true})
			return fmt.Errorf("Schleife gestoppt (%s/%s): gleicher Plan auf gleichem Bildschirm", j.Verdict, j.Reason)
		}
		fmt.Printf("[PLAN] %d Schritt(e) via %s (UIA: %d Elemente)\n", len(steps), provider, len(screen.idMap))

		wantReobserve := false
		expectWindowSwitch := false
		clickedBeforeType := false
		lastClickedLabel := ""
		for i, st := range steps {
			if e.isStale(ep) || ctx.Err() != nil {
				fmt.Println("[PLAN] Durch Benutzer/Barge-In abgebrochen.")
				return nil
			}
			fmt.Printf("  [%d/%d] %s", i+1, len(steps), st.Op)
			executedSteps = append(executedSteps, st)
			switch st.Op {
			case "open_app":
				expectWindowSwitch = true
				fmt.Printf(" (%s)\n", st.App)
				if !e.dryRun.Load() {
					if _, err := win32.OpenOrFocusApp(st.App); err != nil {
						return err
					}
				}
				clickedBeforeType = false
				executedSummary = append(executedSummary, "open_app("+st.App+")")
				e.recordActionContext(utterance, router.Decision{Kind: router.ActionOpenApp, AppName: st.App, Reason: "Plan open_app"}, 0)

			case "open_url":
				expectWindowSwitch = true
				fmt.Printf(" (%s)\n", st.URL)
				if !e.dryRun.Load() {
					if err := win32.OpenSafeURL(st.URL); err != nil {
						return err
					}
				}
				clickedBeforeType = false
				executedSummary = append(executedSummary, "open_url("+st.URL+")")
				e.recordActionContext(utterance, router.Decision{Kind: router.ActionOpenURL, URL: st.URL, Reason: "Plan open_url"}, 0)

			case "click_id":
				el, ok := screen.idMap[st.ID]
				if !ok {
					fmt.Printf(" (#%d ungültig)\n", st.ID)
					return fmt.Errorf("Planer nannte unbekannte UIA-ID #%d", st.ID)
				}
				if isUnexpectedDestructiveElement(el.Name, utterance) {
					fmt.Printf(" (#%d %q blockiert — destruktiv)\n", st.ID, el.Name)
					return fmt.Errorf("Sicherheitsstopp: Element #%d (%q) wirkt destruktiv und wurde nicht explizit angefordert", st.ID, el.Name)
				}
				cx, cy, rerr := e.revalidateClickTarget(ctx, screen.hwnd, el)
				if rerr != nil {
					// Ziel weg/gewandert mitten im Plan: ehrlich abbrechen
					// statt neu planen – frühere Schritte dieses Plans
					// könnten sonst doppelt laufen (z. B. type).
					fmt.Printf(" (#%d %q abort_stale)\n", st.ID, el.Name)
					return rerr
				}
				fmt.Printf(" (#%d %q -> %d,%d)\n", st.ID, el.Name, cx, cy)
				res := grounding.GroundResult{
					ScreenX:    cx,
					ScreenY:    cy,
					Source:     fmt.Sprintf("uia_plan[#%d]", st.ID),
					Confidence: 0.96,
					TargetHint: el.Name,
				}
				if err := e.applyClick(ctx, ep, screen.hwnd, res, st.Button, nil, 0, 0, tStart); err != nil {
					return err
				}
				clickedBeforeType = true
				lastClickedLabel = el.Name
				executedSummary = append(executedSummary, fmt.Sprintf("click_id(#%d %q)", st.ID, el.Name))

			case "click_target":
				fmt.Printf(" (%q)\n", st.Target)
				if err := e.groundAndClick(ctx, ep, st.Target, st.Button, cursorHalo, tStart); err != nil {
					return err
				}
				clickedBeforeType = true
				lastClickedLabel = st.Target
				executedSummary = append(executedSummary, "click_target("+st.Target+")")

			case "type":
				fmt.Printf(" (%q)\n", st.Text)
				if !e.dryRun.Load() {
					// Always verify UIA focus before typing: NEVER type into a password field, and after a click
					// verify focus landed on an editable control (with one brief settle retry).
					foc, ferr := win32.DefaultUIA().FocusedElement(ctx, 120*time.Millisecond)
					if ferr == nil && foc.Found && foc.IsPassword {
						return fmt.Errorf("Sicherheitsstopp: Fokus liegt auf einem Passwortfeld — Tippen abgebrochen")
					}
					if clickedBeforeType && !isSafePostClickFocus(foc, ferr, lastClickedLabel, router.ActionTypeText) {
						time.Sleep(110 * time.Millisecond)
						foc, ferr = win32.DefaultUIA().FocusedElement(ctx, 120*time.Millisecond)
						if !isSafePostClickFocus(foc, ferr, lastClickedLabel, router.ActionTypeText) {
							return fmt.Errorf("Fokus nach Klick auf %q ist kein Eingabefeld (type=%d, pwd=%v) — Tippen abgebrochen",
								lastClickedLabel, foc.ControlType, foc.IsPassword)
						}
					}
					clickedBeforeType = false
					if err := win32.TypeText(st.Text, func() bool { return e.isStale(ep) || ctx.Err() != nil }); err != nil {
						return err
					}
					fgTyped, _ := win32.ForegroundSnapshot()
					e.recordActionContext(utterance, router.Decision{Kind: router.ActionTypeText, Text: st.Text, Reason: "Plan type"}, fgTyped.HWND)
				}
				executedSummary = append(executedSummary, "type")

			case "hotkey":
				fmt.Printf(" (%v)\n", st.Keys)
				if !e.dryRun.Load() {
					if err := win32.PressHotkey(st.Keys); err != nil {
						return err
					}
				}
				executedSummary = append(executedSummary, "hotkey("+strings.Join(st.Keys, "+")+")")

			case "scroll":
				fmt.Printf(" (%d)\n", st.Notches)
				if !e.dryRun.Load() {
					if err := win32.ScrollWheel(st.Notches); err != nil {
						return err
					}
				}

			case "sleep":
				fmt.Printf(" (%d ms)\n", st.Ms)
				deadline := time.Now().Add(time.Duration(st.Ms) * time.Millisecond)
				for time.Now().Before(deadline) {
					if e.isStale(ep) || ctx.Err() != nil {
						return nil
					}
					time.Sleep(35 * time.Millisecond)
				}

			case "reobserve":
				fmt.Println(" (aktualisiere Bildschirmkontext)")
				wantReobserve = true
			default:
				fmt.Println()
			}
		}

		lastActionAt = time.Now()
		if !wantReobserve {
			return nil
		}
		// Reobserve settle, measured 2026-12-18: the old code polled
		// up to 1.1 s for a window switch after EVERY reobserve, so
		// same-window actions (click a video, open a menu) paid
		// ~1.22 s of pure waiting per pass - a core part of the
		// perceived 5 s reaction time. Only plans that switch
		// windows (open_app/open_url) need the switch poll;
		// same-window actions settle briefly and the next pass
		// snapshot (post-action, fingerprint-checked) verifies.
		if expectWindowSwitch {
			waitUntil := time.Now().Add(1100 * time.Millisecond)
			for time.Now().Before(waitUntil) {
				if e.isStale(ep) || ctx.Err() != nil {
					return nil
				}
				time.Sleep(50 * time.Millisecond)
				if curFg, _ := win32.ForegroundSnapshot(); curFg.HWND != 0 && curFg.HWND != screen.hwnd {
					time.Sleep(80 * time.Millisecond) // UIA tree settle
					break
				}
			}
		} else {
			time.Sleep(180 * time.Millisecond)
		}
	}
	return nil
}

// planSignature is a compact identity of a plan for loopguard stuck detection.
func planSignature(steps []planner.Step) string {
	parts := make([]string, 0, len(steps))
	for _, st := range steps {
		switch st.Op {
		case "click_id":
			parts = append(parts, fmt.Sprintf("click_id(%d,%s)", st.ID, st.Button))
		case "click_target":
			parts = append(parts, "click_target("+st.Target+")")
		case "open_app":
			parts = append(parts, "open_app("+st.App+")")
		case "open_url":
			parts = append(parts, "open_url("+st.URL+")")
		case "type":
			parts = append(parts, "type("+st.Text+")")
		case "hotkey":
			parts = append(parts, "hotkey("+strings.Join(st.Keys, "+")+")")
		default:
			parts = append(parts, st.Op)
		}
	}
	return strings.Join(parts, ";")
}

// revalidateClickTarget re-resolves a UIA element from an earlier snapshot
// against a fresh snapshot right before mouse-down (Linger's stale_context
// check, before the click instead of after). If the element moved a little,
// the new center is used; if it is gone or moved far, the Decision-Lane
// judges abort_stale and the click is aborted instead of landing on
// whatever now sits at the old coordinates. A failed/empty UIA query stays
// fail-open (snapshot center): no evidence either way, and blocking every
// click on a flaky query would be the worse false block. The age/window
// gate before execution bounds that risk.
func (e *Engine) revalidateClickTarget(ctx context.Context, hwnd uintptr, el win32.UIAElement) (int, int, error) {
	cx := int(el.Bounds.Left+el.Bounds.Right) / 2
	cy := int(el.Bounds.Top+el.Bounds.Bottom) / 2
	if e.dryRun.Load() || hwnd == 0 {
		return cx, cy, nil
	}
	snap, err := win32.DefaultUIA().SnapshotWindow(ctx, hwnd, 200*time.Millisecond)
	if err != nil || len(snap.Elements) == 0 {
		// No fresh evidence either way: fall back to the snapshot center
		// rather than blocking every click on a flaky UIA query.
		return cx, cy, nil
	}
	bestDist := -1
	bestX, bestY := cx, cy
	for _, cand := range snap.Elements {
		if cand.ControlType != el.ControlType || cand.IsPassword {
			continue
		}
		if strings.TrimSpace(cand.Name) != strings.TrimSpace(el.Name) ||
			strings.TrimSpace(cand.AutomationID) != strings.TrimSpace(el.AutomationID) {
			continue
		}
		ccx := int(cand.Bounds.Left+cand.Bounds.Right) / 2
		ccy := int(cand.Bounds.Top+cand.Bounds.Bottom) / 2
		d := (ccx-cx)*(ccx-cx) + (ccy-cy)*(ccy-cy)
		if bestDist < 0 || d < bestDist {
			bestDist, bestX, bestY = d, ccx, ccy
		}
	}
	// Urteil über die Decision-Lane: Ziel weg oder zu weit gewandert
	// heißt abort_stale mit deutscher Meldung, kleine Wanderung wird
	// mit den frischen Koordinaten geklickt (kein False Block).
	sig := decision.Signals{TargetName: el.Name, TargetGone: bestDist < 0}
	if bestDist >= 0 {
		sig.TargetMovedPx = int(math.Ceil(math.Sqrt(float64(bestDist))))
	}
	if j := decision.Judge(sig); j.Verdict == decision.AbortStale {
		return 0, 0, decision.StaleError{Judgment: j}
	}
	return bestX, bestY, nil
}

// isUnexpectedDestructiveElement blocks planner click_id steps that land on destructive UI controls
// (e.g. "Delete", "Archive conversation", "Buy now") unless the user explicitly requested that action.
func isUnexpectedDestructiveElement(label, utterance string) bool {
	l := strings.ToLower(strings.TrimSpace(label))
	u := strings.ToLower(strings.TrimSpace(utterance))
	pairs := [][2]string{
		{"delete", "lösch"}, {"löschen", "lösch"}, {"remove", "entfern"}, {"entfernen", "entfern"},
		{"archive", "archiv"}, {"archivieren", "archiv"}, {"buy", "kauf"}, {"kaufen", "kauf"},
		{"bestellen", "bestell"}, {"überweisen", "überweis"}, {"format", "format"},
	}
	for _, p := range pairs {
		if strings.Contains(l, p[0]) && !strings.Contains(u, p[0]) && !strings.Contains(u, p[1]) {
			return true
		}
	}
	return false
}

// TestShot captures the active monitor, runs 3-tier Hybrid Grounding (Win32 -> UIA -> Clef-2), and writes a proof PNG.
func (e *Engine) TestShot(ctx context.Context, target, outPath string) (grounding.GroundResult, error) {
	win32.EnablePerMonitorDPIV2()
	defer e.capturer.Close()

	fg, controls := win32.ForegroundSnapshot()
	uiaSnap, uiaErr := win32.DefaultUIA().SnapshotWindow(ctx, fg.HWND, 260*time.Millisecond)
	uiaCount := 0
	uiaHasPwd := false
	if uiaErr == nil {
		uiaCount = len(uiaSnap.Elements)
		uiaHasPwd = uiaSnap.HasPassword
	}
	fmt.Printf("Aktives Fenster: %s (%s) | Win32-Controls: %d | UIA-Kandidaten: %d (%.1f ms)\n",
		fg.ProcessName, fg.Title, len(controls), uiaCount, uiaSnap.LatencyMs)

	verdict := privacy.Check(e.cfg.PrivacyGuard, privacy.WindowInfo{
		ProcessName:       fg.ProcessName,
		Title:             fg.Title,
		HasPasswordFields: fg.HasPasswordFields || uiaHasPwd,
	})
	if verdict.Blocked {
		return grounding.GroundResult{}, fmt.Errorf("Privat-Schutz aktiv: %s", verdict.Reason)
	}

	frame, err := e.capturer.CaptureActiveMonitor()
	if err != nil {
		return grounding.GroundResult{}, err
	}
	fmt.Printf("Capture: %dx%d @ %d DPI (%.1f ms)\n", frame.Bounds.Width(), frame.Bounds.Height(), frame.DPI, frame.CaptureMs)

	// Try local UIA match first (~58 ms, 0 tokens)
	if uiaErr == nil && len(uiaSnap.Elements) > 0 {
		cands := make([]grounding.UIACandidate, 0, len(uiaSnap.Elements))
		for _, el := range uiaSnap.Elements {
			cands = append(cands, grounding.UIACandidate{
				Name:              el.Name,
				AutomationID:      el.AutomationID,
				ControlType:       el.ControlType,
				Left:              int(el.Bounds.Left),
				Top:               int(el.Bounds.Top),
				Right:             int(el.Bounds.Right),
				Bottom:            int(el.Bounds.Bottom),
				KeyboardFocusable: el.KeyboardFocusable,
				HasKeyboardFocus:  el.HasKeyboardFocus,
				IsPassword:        el.IsPassword,
			})
		}
		if res, ok := grounding.TryUIAMatch(target, cands, uiaSnap.LatencyMs); ok {
			if outPath != "" {
				_ = grounding.SaveClickProof(frame.Image, res.ScreenX-int(frame.Bounds.Left), res.ScreenY-int(frame.Bounds.Top), outPath)
			}
			return res, nil
		}
	}

	res, err := e.grounder.Ground(ctx, frame.Image, int(frame.Bounds.Left), int(frame.Bounds.Top), target, false, -1, -1)
	if err != nil {
		return grounding.GroundResult{}, err
	}
	if outPath != "" {
		if err := grounding.SaveClickProof(frame.Image, res.ScreenX-int(frame.Bounds.Left), res.ScreenY-int(frame.Bounds.Top), outPath); err != nil {
			fmt.Fprintf(os.Stderr, "Warnung: Proof-PNG konnte nicht geschrieben werden: %v\n", err)
		}
	}
	return res, nil
}

// SimulateSay feeds a scripted sentence word-by-word at ~2.5 words/s (splitting on "...")
// into the real streaming segment & serial turn engine for fast reproducible testing.
func (e *Engine) SimulateSay(ctx context.Context, script string) error {
	win32.EnablePerMonitorDPIV2()
	defer e.capturer.Close()

	fmt.Printf("=== STURZFLUG --say Simulation (%s) ===\n", map[bool]string{true: "DRY-RUN", false: "LIVE"}[e.dryRun.Load()])
	fmt.Printf("Skript: %q\n\n", script)

	turns := strings.Split(script, "...")
	t0 := time.Now()
	for ti, rawTurn := range turns {
		words := strings.Fields(strings.TrimSpace(rawTurn))
		if len(words) == 0 {
			continue
		}
		var built []string
		for wi, w := range words {
			built = append(built, w)
			partial := strings.Join(built, " ")
			isEnd := wi == len(words)-1
			fmt.Printf("  [+%4dms] stream(final=%v): %q\n", time.Since(t0).Milliseconds(), isEnd, partial)
			e.handleStreamEvent(ctx, stt.StreamEvent{
				Transcript:  partial,
				IsFinal:     isEnd,
				SpeechFinal: isEnd,
				Confidence:  0.98,
				ReceivedAt:  time.Now(),
			})
			if !isEnd {
				time.Sleep(380 * time.Millisecond)
			}
		}
		if ti < len(turns)-1 {
			time.Sleep(550 * time.Millisecond)
		}
	}
	time.Sleep(600 * time.Millisecond)
	return nil
}

func (e *Engine) recordActionContext(utterance string, dec router.Decision, hwnd uintptr) {
	e.ctxMu.Lock()
	defer e.ctxMu.Unlock()
	e.lastCtx = router.LastActionContext{
		Utterance:    utterance,
		Kind:         dec.Kind,
		AppName:      dec.AppName,
		URL:          dec.URL,
		SearchEngine: dec.SearchEngine,
		SearchQuery:  dec.SearchQuery,
		TypedText:    dec.Text,
		VisualTarget: dec.VisualTarget,
		WindowHWND:   hwnd,
	}
	e.lastCtxAt = time.Now()
	// Keep literal dictation content out of cloud planner history for privacy.
	if dec.Kind == router.ActionTypeText {
		return
	}
	// Persistent conversation memory: what was said and done, so later
	// follow-ups resolve against history. Scope keeps work/private apart.
	if e.convo != nil {
		e.convo.Record(conversation.Turn{
			Scope:     e.cfg.ConversationScope,
			Utterance: utterance,
			Action:    dec.Reason,
			App:       dec.AppName,
			Target:    dec.VisualTarget,
			URL:       dec.URL,
			Query:     dec.SearchQuery,
		})
	}
	summary := fmt.Sprintf("Nutzer: %q -> %s", utterance, dec.Reason)
	if dec.URL != "" {
		summary += " (" + dec.URL + ")"
	} else if dec.AppName != "" {
		summary += " (" + dec.AppName + ")"
	}
	e.recentTurns = append(e.recentTurns, summary)
	if len(e.recentTurns) > 4 {
		e.recentTurns = e.recentTurns[len(e.recentTurns)-4:]
	}
}

func (e *Engine) clearRecentContext() {
	e.ctxMu.Lock()
	defer e.ctxMu.Unlock()
	e.lastCtx = router.LastActionContext{}
	e.lastCtxAt = time.Time{}
	e.recentTurns = nil
}

func (e *Engine) getRecentContext(ttl time.Duration) (router.LastActionContext, bool) {
	e.ctxMu.Lock()
	defer e.ctxMu.Unlock()
	if e.lastCtxAt.IsZero() || time.Since(e.lastCtxAt) > ttl {
		return router.LastActionContext{}, false
	}
	return e.lastCtx, true
}

func (e *Engine) hasRecentContext(ttl time.Duration) bool {
	_, ok := e.getRecentContext(ttl)
	return ok
}

func (e *Engine) recentTurnsPrompt() string {
	// Conversation memory first: open goal + compacted history + recent
	// turns, hard-capped by the configured character budget.
	if e.convo != nil && e.convo.Enabled() {
		if p := e.convo.Prompt(e.cfg.ConversationScope, e.cfg.ConversationBudgetChars); p != "" {
			return "Gesprächsverlauf (lokales Gedächtnis, nur zur Einordnung der aktuellen Äußerung):\n" + p
		}
	}
	e.ctxMu.Lock()
	defer e.ctxMu.Unlock()
	if e.lastCtxAt.IsZero() || time.Since(e.lastCtxAt) > 60*time.Second || len(e.recentTurns) == 0 {
		return ""
	}
	return strings.Join(e.recentTurns, "\n")
}

func (e *Engine) setPendingConfirm(dec router.Decision, utterance string, hwnd uintptr, speakerCritical bool) {
	e.confirmMu.Lock()
	defer e.confirmMu.Unlock()
	e.pending = &pendingConfirm{
		decision:        dec,
		utterance:       utterance,
		hwnd:            hwnd,
		expiresAt:       time.Now().Add(5 * time.Second),
		speakerCritical: speakerCritical,
	}
}

// restorePendingConfirm legt eine entnommene Bestätigung unverändert
// zurück (z. B. nach abgelehntem unsicherem „ja“) — Ablaufzeit und
// Sprecher-Bindung bleiben die ursprünglichen.
func (e *Engine) restorePendingConfirm(p *pendingConfirm) {
	if p == nil {
		return
	}
	e.confirmMu.Lock()
	defer e.confirmMu.Unlock()
	if e.pending == nil {
		e.pending = p
	}
}

func (e *Engine) takePendingConfirm() *pendingConfirm {
	e.confirmMu.Lock()
	defer e.confirmMu.Unlock()
	if e.pending == nil || time.Now().After(e.pending.expiresAt) {
		e.pending = nil
		return nil
	}
	p := e.pending
	e.pending = nil
	return p
}

func (e *Engine) clearPendingConfirm() {
	e.confirmMu.Lock()
	defer e.confirmMu.Unlock()
	e.pending = nil
}

func msSince(t time.Time) float64 {
	return float64(time.Since(t).Microseconds()) / 1000.0
}
