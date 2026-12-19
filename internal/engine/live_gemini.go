//go:build windows

package engine

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/klausarent/sturzflug/internal/buildinfo"
	"github.com/klausarent/sturzflug/internal/conversation"
	"github.com/klausarent/sturzflug/internal/decision"
	"github.com/klausarent/sturzflug/internal/goalcheck"
	"github.com/klausarent/sturzflug/internal/grounding"
	"github.com/klausarent/sturzflug/internal/live"
	"github.com/klausarent/sturzflug/internal/liveguard"
	"github.com/klausarent/sturzflug/internal/loopguard"
	"github.com/klausarent/sturzflug/internal/privacy"
	"github.com/klausarent/sturzflug/internal/purchasegate"
	"github.com/klausarent/sturzflug/internal/voicepath"
	"github.com/klausarent/sturzflug/internal/win32"
)

// runGeminiLive runs Sturzflug in native multimodal Gemini Live mode:
// streams 16 kHz PCM audio directly into Gemini 4 Live, receives direct desktop tool calls
// (observe_screen, click_id, open_app, type_text, hotkey, scroll, open_url, click_target),
// and supports instant Ctrl+Shift+M mute toggling plus F9 push-to-talk override even while muted.
func (e *Engine) runGeminiLive(ctx context.Context) error {
	win32.EnablePerMonitorDPIV2()
	defer e.capturer.Close()

	if err := e.audio.Start(); err != nil {
		return fmt.Errorf("Mikrofon-Start fehlgeschlagen: %w", err)
	}
	defer e.audio.Stop()

	e.capturer.StartBackgroundLoop(ctx, 450*time.Millisecond)
	e.audio.SetWakeVAD(false)
	e.audio.SetStreamEnabled(true)

	if err := e.hooks.Start(); err != nil {
		return fmt.Errorf("Globale Hotkeys fehlgeschlagen: %w", err)
	}
	defer e.hooks.Stop()

	_ = e.overlay.Start()
	defer e.overlay.Stop()

	var muted atomic.Bool
	var pttStreaming atomic.Bool
	// Pause-Versiegelung (Codex P0): pausedFlag sperrt Aufnahme UND
	// Versand absolut; prevMuted stellt beim Resume den vorherigen
	// Stumm-Zustand wieder her. Die Closures enter/exitLivePause
	// stehen weiter unten bei cancelActiveTool.
	var pausedFlag atomic.Bool
	var prevMuted atomic.Bool
	muted.Store(!e.cfg.WakeMode) // --ptt starts muted (F9-only), normal mode starts live hands-free

	updateLiveHUD := func() {
		if e.pause != nil && e.pause.Paused() {
			e.overlay.SetStatus(win32.StatePrivacyPaused, "PAUSE – MIKRO AUS")
			return
		}
		if pttStreaming.Load() {
			e.overlay.SetStatus(win32.StateListening, "LUNO SENDET AUDIO")
			return
		}
		if muted.Load() {
			e.overlay.SetStatus(win32.StatePrivacyPaused, "STUMM – KEIN AUDIO")
			return
		}
		if e.dryRun.Load() {
			e.overlay.SetStatus(win32.StateDryRun, "DRY-RUN – AUDIO AN MODELL, KEINE AKTION")
		} else {
			e.overlay.SetStatus(win32.StateIdle, "LUNO HÖRT ZU – AUDIO AN MODELL")
		}
	}
	updateLiveHUD()

	wakeLabel := strings.ToUpper(e.cfg.WakeWord[:1]) + e.cfg.WakeWord[1:]
	systemInstruction := live.BuildSystemInstruction(wakeLabel, !e.cfg.WakeMode)
	if ctxBlock := e.recentTurnsPrompt(); ctxBlock != "" {
		systemInstruction += "\n7. GESPRÄCHSKONTEXT: Nutze den Verlauf, um Referenzen wie \"das\", \"dort\", \"nochmal\" und das offene Ziel einzuordnen. Bei echter Mehrdeutigkeit stelle eine kurze Rückfrage statt abzubrechen.\n" + ctxBlock
	}
	liveClient := live.NewClient(live.Options{
		SystemInstruction: systemInstruction,
		APIKey:            e.cfg.GeminiAPIKey,
		Model:             e.cfg.GeminiLiveModel,
		WakeWord:          wakeLabel,
		PTTOnly:           !e.cfg.WakeMode,
	})
	go liveClient.Run(ctx)

	// Audio forwarder: sends 80ms PCM16 chunks ONLY while unmuted OR while F9 is actively held.
	// When muted and F9 is not held, ZERO audio bytes leave the machine!
	go func() {
		pcmCh := e.audio.StreamPCM()
		for {
			select {
			case <-ctx.Done():
				return
			case chunk, ok := <-pcmCh:
				if !ok {
					return
				}
				// Pause sperrt den Versand absolut — auch bei
				// gehaltenem PTT (vorher: "!muted || pttStreaming"
				// ließ Audio trotz PAUSE durch, Codex P0).
				if pausedFlag.Load() {
					continue
				}
				if !muted.Load() || pttStreaming.Load() {
					_ = liveClient.SendAudioPCM(ctx, chunk)
				}
			}
		}
	}()

	modeStr := "LIVE"
	if e.dryRun.Load() {
		modeStr = "DRY-RUN (Simulation)"
	}
	micStr := fmt.Sprintf("Freihand (Startwort %q) | [Strg+Umschalt+M] sofort stummschalten", wakeLabel)
	if muted.Load() {
		micStr = "STUMM (nur [F9 halten] — 0 Hintergrund-Audio) | [Strg+Umschalt+M] Freihand an"
	}
	fmt.Printf("\n=== STURZFLUG + LUNO bereit (%s) ===\n", modeStr)
	fmt.Printf("  Version:   %s\n", buildinfo.Banner(modeStr))
	fmt.Printf("  Mikrofon:  %d Hz, %d Kanal/Kanäle\n", e.audio.SampleRate(), e.audio.Channels())
	fmt.Printf("  Modus:     Gemini Live Multimodal (%s)\n", e.cfg.GeminiLiveModel)
	fmt.Printf("  Sprache:   %s\n", micStr)
	fmt.Printf("  Grounding: Live-UIA-DOM (~60 ms, click_id) + Bildschirmfoto + Clef-2 Fallback\n")
	fmt.Println("  Hotkeys:   [Strg+Umschalt+M] Stumm/Freihand | [Strg+Umschalt+P] Luno Pause an/aus | [F9 halten] PTT | [Strg+Umschalt+F9] Live/Dry-Run | [Pause/Esc] Stopp | [Strg+C] Ende")
	fmt.Println()

	var taskSeq atomic.Int64
	var (
		stateMu       sync.Mutex
		lastScreen    plannerScreenState
		lastInputLine strings.Builder
		lastOutputBuf strings.Builder
		lastUtterance string
	)

	// Serialize tool batches cleanly with per-batch cancellable context so barge-in / PanicStop aborts immediately.
	var (
		toolMu       sync.Mutex
		toolCancel   context.CancelFunc
		cancelledIDs = map[string]bool{}
	)
	cancelActiveTool := func(ids []string) {
		toolMu.Lock()
		for _, id := range ids {
			cancelledIDs[id] = true
		}
		if toolCancel != nil {
			toolCancel()
			toolCancel = nil
		}
		toolMu.Unlock()
		e.hooks.SetPlanActive(false)
	}
	isCancelledID := func(id string) bool {
		toolMu.Lock()
		ok := cancelledIDs[id]
		toolMu.Unlock()
		return ok
	}

	// enterLivePause/exitLivePause: die einzigen Wege in die Pause
	// hinein und wieder heraus (Deklarationen der Flags oben bei
	// muted/pttStreaming). Hinein geht es per Sprache oder physisch,
	// heraus ausschließlich physisch (EventTogglePause).
	enterLivePause := func(byVoice bool) {
		if e.pause == nil {
			e.pause = &voicepath.PauseState{}
		}
		if pausedFlag.Load() {
			return
		}
		prevMuted.Store(muted.Load())
		mode := "ptt"
		if e.cfg.WakeMode {
			mode = "handsfree"
		}
		e.pause.PauseWithMode(byVoice, mode)
		pausedFlag.Store(true)
		pttStreaming.Store(false)
		muted.Store(true)
		e.audio.DiscardBuffers()
		e.clearPendingConfirm()
		cancelActiveTool(nil)
		_ = liveClient.SendAudioStreamEnd(ctx)
		fmt.Println("[PAUSE] Mikrofonzugriff aus (Aufnahme und Versand gesperrt, Puffer verworfen). Reaktivierung nur per [Strg+Umschalt+P] oder Tray.")
	}
	exitLivePause := func() {
		if e.pause != nil {
			e.pause.Resume()
		}
		pausedFlag.Store(false)
		muted.Store(prevMuted.Load())
		fmt.Printf("[PAUSE] Mikrofon wieder aktiv (Stumm-Zustand wie vor der Pause: %v).\n", prevMuted.Load())
	}

	for {
		select {
		case <-ctx.Done():
			cancelActiveTool(nil)
			return nil

		case ev := <-liveClient.Events():
			switch ev.Type {
			case live.EventConnected:
				stateMu.Lock()
				lastScreen = plannerScreenState{}
				stateMu.Unlock()
				fmt.Printf("[GEMINI LIVE] Verbunden (%s) — Luno hört zu.\n", e.cfg.GeminiLiveModel)
				updateLiveHUD()

			case live.EventDisconnected:
				cancelActiveTool(nil)
				if ev.Err != nil {
					fmt.Printf("[GEMINI LIVE] Verbindung getrennt (%v) — verbinde neu...\n", ev.Err)
				} else {
					fmt.Println("[GEMINI LIVE] Verbindung getrennt — verbinde neu...")
				}

			case live.EventInputTranscript:
				stateMu.Lock()
				lastInputLine.WriteString(ev.Text)
				stateMu.Unlock()

			case live.EventOutputTranscript:
				stateMu.Lock()
				lastOutputBuf.WriteString(ev.Text)
				stateMu.Unlock()

			case live.EventInterrupted:
				cancelActiveTool(nil)
				stateMu.Lock()
				lastOutputBuf.Reset()
				stateMu.Unlock()
				updateLiveHUD()

			case live.EventToolCancel:
				cancelActiveTool(ev.CancelIDs)
				fmt.Printf("[BARGE-IN] Laufende Aktion abgebrochen (%v).\n", ev.CancelIDs)
				updateLiveHUD()

			case live.EventTurnComplete:
				stateMu.Lock()
				inText := strings.TrimSpace(lastInputLine.String())
				outText := strings.TrimSpace(lastOutputBuf.String())
				lastInputLine.Reset()
				lastOutputBuf.Reset()
				if inText != "" {
					lastUtterance = inText
					taskSeq.Add(1) // new speech order, even if worded identically
				}
				stateMu.Unlock()
				if inText != "" {
					fmt.Printf("[DU] %s\n", inText)
				}
				if outText != "" {
					fmt.Printf("[LUNO] %s\n", outText)
				}
				// "Luno Pause" per Sprache: Mikro aus, bevor das
				// Modell daraus eine Aktion macht. Reaktivierung
				// nur physisch (Hotkey/Tray).
				if inText != "" && voicepath.IsPauseCommand(inText, e.cfg.WakeWord) {
					enterLivePause(true)
				}
				updateLiveHUD()

			case live.EventToolCall:
				if pausedFlag.Load() {
					// Während PAUSE wird nichts ausgeführt — auch
					// keine Tool-Calls, die das Modell noch aus der
					// Zeit vor der Pause schickt (Codex P0).
					fmt.Printf("[PAUSE] %d Tool-Call(s) während Pause verworfen (keine Ausführung).\n", len(ev.Calls))
					res := make([]live.ToolResult, 0, len(ev.Calls))
					for _, fc := range ev.Calls {
						res = append(res, live.ToolResult{ID: fc.ID, Name: fc.Name,
							Output: map[string]any{"ok": false, "verdict": "cancelled", "error": "Luno ist pausiert — nicht ausgeführt"}})
					}
					if len(res) > 0 {
						_ = liveClient.SendToolResponses(ctx, res)
					}
					break
				}
				stateMu.Lock()
				if curIn := strings.TrimSpace(lastInputLine.String()); curIn != "" {
					lastUtterance = curIn
					fmt.Printf("[DU] %s\n", curIn)
					lastInputLine.Reset()
				}
				utter := lastUtterance
				stateMu.Unlock()

				cancelActiveTool(nil)
				tCtx, cancel := context.WithCancel(ctx)
				toolMu.Lock()
				toolCancel = cancel
				toolMu.Unlock()

				calls := ev.Calls
				go func(runCtx context.Context, batch []live.ToolCall, userUtterance string) {
					e.overlay.SetStatus(win32.StateWorking, "ARBEITE")
					e.hooks.SetPlanActive(true)
					defer func() {
						e.hooks.SetPlanActive(false)
						updateLiveHUD()
					}()

					taskID := fmt.Sprintf("task-%d", taskSeq.Load())
					if e.liveGuard != nil {
						e.liveGuard.BeginTask(taskID, userUtterance)
					}
					seq := liveguard.NewSequence(taskID)
					results := make([]live.ToolResult, 0, len(batch))
					for i, fc := range batch {
						if isCancelledID(fc.ID) {
							seq.Fail("abgebrochen")
							results = append(results, live.ToolResult{ID: fc.ID, Name: fc.Name,
								Output: map[string]any{"ok": false, "verdict": "cancelled", "error": "abgebrochen, nicht ausgeführt"}})
							continue
						}
						if runCtx.Err() != nil {
							seq.Fail("abgebrochen")
						}
						if reason := seq.SkipReason(fc.Name); reason != "" {
							results = append(results, live.ToolResult{ID: fc.ID, Name: fc.Name,
								Output: map[string]any{"ok": false, "verdict": "skipped_dependent", "error": reason, "next": reason}})
							continue
						}
						nextIsType := i+1 < len(batch) && batch[i+1].Name == "type_text"
						out := e.executeLiveToolCall(runCtx, liveClient, fc, userUtterance, taskID, nextIsType, &stateMu, &lastScreen)
						results = append(results, live.ToolResult{ID: fc.ID, Name: fc.Name, Output: out})
						ok, _ := out["ok"].(bool)
						verdict, _ := out["verdict"].(string)
						renumbered, _ := out["renumbered"].(bool)
						seq.RecordResult(fc.Name, ok, verdict, renumbered)
					}
					// Filter out any IDs cancelled mid-batch before sending toolResponse.
					filtered := results[:0]
					for _, r := range results {
						if !isCancelledID(r.ID) {
							filtered = append(filtered, r)
						}
					}
					if len(filtered) > 0 {
						if err := liveClient.SendToolResponses(ctx, filtered); err != nil {
							fmt.Printf("[GEMINI LIVE] Tool-Antwort fehlgeschlagen: %v\n", err)
						}
					}
				}(tCtx, calls, utter)
			}

		case hev := <-e.hooks.Events():
			switch hev {
			case win32.EventToggleMute:
				if pausedFlag.Load() {
					// Codex P0: Die Stummtaste darf eine aktive Pause
					// weder verändern noch aufheben.
					fmt.Println("[PAUSE] Stumm-Taste ignoriert — Pause bleibt aktiv, Mikrofon bleibt aus.")
					break
				}
				next := !muted.Load()
				muted.Store(next)
				if next {
					_ = liveClient.SendAudioStreamEnd(ctx)
					fmt.Println("[MIKROFON] STUMM (Privatsphäre aktiv — 0 Hintergrund-Audio; [F9 halten] geht weiter).")
				} else {
					fmt.Println("[MIKROFON] FREIHAND aktiv (Luno hört wieder direkt zu).")
				}
				updateLiveHUD()

			case win32.EventTogglePause:
				if pausedFlag.Load() {
					exitLivePause()
				} else {
					enterLivePause(false)
				}
				updateLiveHUD()

			case win32.EventPTTDown:
				if e.pause != nil && e.pause.Paused() {
					continue
				}
				cancelActiveTool(nil)
				pttStreaming.Store(true)
				fmt.Println("[F9] Höre zu...")
				updateLiveHUD()

			case win32.EventPTTUp:
				pttStreaming.Store(false)
				_ = liveClient.SendAudioStreamEnd(ctx)
				updateLiveHUD()

			case win32.EventPanicStop:
				cancelActiveTool(nil)
				fmt.Println("[STOPP] Laufende Aktion sofort abgebrochen.")
				e.overlay.SetStatus(win32.StateError, "GESTOPPT")
				time.AfterFunc(800*time.Millisecond, updateLiveHUD)

			case win32.EventUserTakeover:
				cancelActiveTool(nil)
				fmt.Println("[ÜBERNAHME] Eigene Maus-/Tastatureingabe erkannt — Aktion abgebrochen.")
				updateLiveHUD()

			case win32.EventToggleDryRun:
				next := !e.dryRun.Load()
				e.dryRun.Store(next)
				if next {
					fmt.Println("[MODUS] Dry-Run aktiviert (nur Anzeige, keine Klicks).")
				} else {
					fmt.Println("[MODUS] Live-Modus aktiviert (führt Klicks & Befehle aus).")
				}
				updateLiveHUD()
			}
		}
	}
}

// postActionObserve captures the screen after an action, stores it
// as the fresh ID table and reports whether anything changed versus
// before. This is the evidence the model gets instead of a bare
// ok:true it could turn into a false progress claim (installer loop
// in the Denebola test: five clicks, screen never changed).
func (e *Engine) postActionObserve(ctx context.Context, stateMu *sync.Mutex, lastScreen *plannerScreenState, before plannerScreenState) (plannerScreenState, bool, bool) {
	return e.postActionObserveSettle(ctx, stateMu, lastScreen, before, 180*time.Millisecond)
}

// postActionObserveSettle: settle is the fixed pause before the
// control snapshot. When type_text follows in the same batch the
// pause is 0 — focus is then polled event-style in type_text
// (10 ms steps, max 245 ms) instead of 180+110 ms blind waiting.
func (e *Engine) postActionObserveSettle(ctx context.Context, stateMu *sync.Mutex, lastScreen *plannerScreenState, before plannerScreenState, settle time.Duration) (plannerScreenState, bool, bool) {
	if settle > 0 {
		time.Sleep(settle)
	}
	screen := e.capturePlannerScreenContext(ctx)
	stateMu.Lock()
	*lastScreen = screen
	stateMu.Unlock()
	if before.screenCtx == "" && before.hwnd == 0 {
		return screen, false, false
	}
	changed := screen.hwnd != before.hwnd ||
		loopguard.Fingerprint(screen.screenCtx) != loopguard.Fingerprint(before.screenCtx)
	return screen, changed, true
}

func screenElementNames(screen plannerScreenState) []string {
	names := make([]string, 0, len(screen.idMap))
	for _, el := range screen.idMap {
		if strings.TrimSpace(el.Name) != "" {
			names = append(names, el.Name)
		}
	}
	return names
}

func stuckToolResult(j liveguard.Judgment) map[string]any {
	return map[string]any{
		"ok": false, "verdict": "stuck", "reason": j.Reason,
		"repetitions": j.Count, "error": j.Message, "next": j.Message,
	}
}

// recordLiveAction writes confirmed live actions (app switch,
// click, target) structured into conversation memory — never
// dictation or field values (Codex PR6: recordActionContext was
// only called for typed text, which is excluded from storage).
func (e *Engine) recordLiveAction(taskID, action, target, app string) {
	if e.convo == nil || !e.convo.Enabled() {
		return
	}
	e.convo.Record(conversation.Turn{
		Scope:  e.cfg.ConversationScope,
		Action: action + " (" + taskID + ")",
		Target: target,
		App:    app,
		Result: "bestätigt",
	})
}

func (e *Engine) executeLiveToolCall(
	ctx context.Context,
	client *live.Client,
	fc live.ToolCall,
	userUtterance string,
	taskID string,
	nextIsType bool,
	stateMu *sync.Mutex,
	lastScreen *plannerScreenState,
) map[string]any {
	t0 := time.Now()
	fmt.Printf("[TOOL] %s", fc.Name)
	if e.liveGuard != nil {
		e.liveGuard.BeginTask(taskID, userUtterance)
	}

	switch fc.Name {
	case "observe_screen":
		screen := e.capturePlannerScreenContext(ctx)
		stateMu.Lock()
		*lastScreen = screen
		stateMu.Unlock()

		blocked := strings.Contains(screen.screenCtx, "[geschütztes Fenster]")
		sentImage := false
		if !blocked && screen.hwnd != 0 {
			if frame, err := e.capturer.LatestFrameForWindow(screen.hwnd, 900*time.Millisecond); err == nil && frame != nil && frame.Window.HWND == screen.hwnd {
				if !privacy.Check(e.cfg.PrivacyGuard, privacy.WindowInfo{
					ProcessName:       frame.Window.ProcessName,
					Title:             frame.Window.Title,
					HasPasswordFields: frame.Window.HasPasswordFields,
				}).Blocked {
					if jpg, jErr := grounding.EncodeFrameJPEG(frame.Image, 960, 600, 70); jErr == nil {
						if sErr := client.SendImageJPEG(ctx, jpg); sErr == nil {
							sentImage = true
						}
					}
				}
			}
		}
		fmt.Printf(" (UIA: %d Elemente, Bild=%v, %.0f ms)\n", len(screen.idMap), sentImage, msSince(t0))
		out := map[string]any{
			"ok":            true,
			"protected":     blocked,
			"image_sent":    sentImage,
			"element_count": len(screen.idMap),
			"screen":        screen.screenCtx,
		}
		if w := liveguard.ZeroElementsWarning(len(screen.idMap), screen.hwnd != 0 && !blocked); w != "" {
			out["warning"] = w
			out["next"] = w
		}
		return out

	case "click_id":
		id := argInt(fc.Args, "id")
		btn := strings.ToLower(argString(fc.Args, "button"))
		if btn == "" {
			btn = "left"
		}
		if btn != "left" && btn != "double" && btn != "right" {
			return map[string]any{"ok": false, "error": "ungültiger button: " + btn}
		}
		stateMu.Lock()
		screen := *lastScreen
		stateMu.Unlock()
		el, ok := screen.idMap[id]
		if !ok {
			// Never leave the model guessing with a bare error:
			// capture a fresh snapshot, store it as the valid ID
			// table and hand it over with the failure.
			fresh := e.capturePlannerScreenContext(ctx)
			stateMu.Lock()
			*lastScreen = fresh
			stateMu.Unlock()
			fmt.Printf(" (#%d nicht gefunden, frischer Snapshot: %d Elemente)\n", id, len(fresh.idMap))
			out := map[string]any{"ok": false,
				"error":         fmt.Sprintf("UIA-ID #%d existiert nicht mehr. Frischer Snapshot liegt bei — wähle eine ID aus dieser Liste, rate keine ID.", id),
				"element_count": len(fresh.idMap),
				"screen":        fresh.screenCtx,
				"next":          "click_id nur mit einer ID aus dem frischen Snapshot in diesem Ergebnis aufrufen"}
			if w := liveguard.ZeroElementsWarning(len(fresh.idMap), fresh.hwnd != 0); w != "" {
				out["warning"] = w
			}
			return out
		}
		if j := liveguard.JudgeClickTarget(el.Name, userUtterance); !j.Allowed {
			fmt.Printf(" (#%d %q blockiert — %s)\n", id, el.Name, j.Reason)
			return map[string]any{"ok": false, "verdict": "confirm_required", "reason": j.Reason,
				"error": j.Message, "next": j.Message}
		}
		if out, blocked := e.purchaseGateResult(el.Name, screen.screenCtx); blocked {
			fmt.Printf(" (#%d %q Kauf-Gate: %s)\n", id, el.Name, out["error"])
			return out
		}
		if isUnexpectedDestructiveElement(el.Name, userUtterance) {
			fmt.Printf(" (#%d %q blockiert — destruktiv)\n", id, el.Name)
			return map[string]any{"ok": false, "error": fmt.Sprintf("Sicherheitsstopp: Element %q wirkt destruktiv und wurde nicht explizit verlangt", el.Name)}
		}
		// abort_stale-Gate: observe_screen kann beliebig lange her sein
		// oder das Fenster gewechselt haben. Dann IDs verwerfen und neu
		// beobachten lassen, statt auf veralteter Grundlage zu klicken.
		if j := decision.Judge(staleGateSignals(screen, liveSnapshotMaxAge)); j.Verdict == decision.AbortStale {
			fmt.Printf(" (#%d %q abort_stale %s)\n", id, el.Name, j.Reason)
			stateMu.Lock()
			*lastScreen = plannerScreenState{}
			stateMu.Unlock()
			return map[string]any{"ok": false, "verdict": "abort_stale", "reason": j.Reason,
				"error": decision.StaleError{Judgment: j}.Error(),
				"next":  "observe_screen aufrufen und Ziel neu bestimmen"}
		}
		cx, cy, rerr := e.revalidateClickTarget(ctx, screen.hwnd, el)
		if rerr != nil {
			fmt.Printf(" (#%d %q abort_stale)\n", id, el.Name)
			// IDs aus diesem Snapshot sind verbraucht: Modell muss neu
			// beobachten statt dieselbe ID zu wiederholen.
			stateMu.Lock()
			*lastScreen = plannerScreenState{}
			stateMu.Unlock()
			out := map[string]any{"ok": false, "error": rerr.Error(),
				"next": "observe_screen aufrufen und Ziel neu bestimmen"}
			if j, ok := decision.AsStale(rerr); ok {
				out["verdict"] = "abort_stale"
				out["reason"] = j.Reason
			}
			return out
		}
		if e.liveGuard != nil {
			if j := e.liveGuard.CheckBefore(liveguard.Action{Tool: "click_id", Target: el.Name, X: cx, Y: cy, TaskID: taskID, Window: fmt.Sprint(screen.hwnd), Role: uiaTypeLabel(el.ControlType), ElementID: el.AutomationID}); j.Verdict == liveguard.WarnStuck {
				fmt.Printf(" (#%d %q stuck %s)\n", id, el.Name, j.Reason)
				return stuckToolResult(j)
			}
		}
		fmt.Printf(" (#%d %q -> %d,%d)\n", id, el.Name, cx, cy)
		res := grounding.GroundResult{
			ScreenX:    cx,
			ScreenY:    cy,
			Source:     fmt.Sprintf("live_uia[#%d]", id),
			Confidence: 0.97,
			TargetHint: el.Name,
		}
		ep := e.epoch.Load()
		if err := e.applyClick(ctx, ep, screen.hwnd, res, btn, nil, 0, 0, t0); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
		// Post-action evidence: fresh ID table + did anything change?
		settle := 180 * time.Millisecond
		if nextIsType {
			settle = 0 // focus poll in type_text replaces blind pauses
		}
		after, changed, known := e.postActionObserveSettle(ctx, stateMu, lastScreen, screen, settle)
		if e.liveGuard != nil {
			e.liveGuard.RecordAfter(liveguard.Action{Tool: "click_id", Target: el.Name, X: cx, Y: cy, TaskID: taskID, Window: fmt.Sprint(screen.hwnd), Role: uiaTypeLabel(el.ControlType), ElementID: el.AutomationID, Changed: changed, ChangedKnown: known})
		}
		e.recordLiveAction(taskID, "click_id", el.Name, screen.procName)
		out := map[string]any{"ok": true, "clicked": el.Name, "x": cx, "y": cy, "renumbered": true,
			"screen_changed": changed, "element_count": len(after.idMap), "screen": after.screenCtx,
			"next": "Ergebnis im frischen Snapshot prüfen, erst dann Ziel als erreicht melden oder nächsten Schritt mit den neuen IDs machen"}
		if known && !changed {
			out["warning"] = "Bildschirm unverändert nach diesem Klick. Kein Fortschritt behaupten. Ziel/Fokus prüfen oder ehrlich melden, dass das Fenster nicht reagiert (evtl. erhöht/UIPI)."
		}
		if w := liveguard.ZeroElementsWarning(len(after.idMap), after.hwnd != 0); w != "" {
			out["warning"] = w
		}
		if liveguard.IsPopupCloseTarget(el.Name) && changed {
			// Popup closed: keyboard focus is usually lost with it.
			// Say so instead of letting the next type_text fail
			// mysteriously (Denebola popup over the URL field).
			out["focus_note"] = "Popup/Dialog geschlossen. Der Tastatur-Fokus ist damit meist verloren. Vor dem nächsten Tippen das Eingabefeld im frischen Snapshot per click_id erneut fokussieren; nicht behaupten, der Fokus sei noch im Feld."
			out["next"] = out["focus_note"].(string) + " " + out["next"].(string)
		}
		return out

	case "click_target":
		target := argString(fc.Args, "target")
		btn := argString(fc.Args, "button")
		if target == "" {
			fmt.Println(" (leeres Ziel)")
			return map[string]any{"ok": false, "error": "target fehlt"}
		}
		fmt.Printf(" (%q)\n", target)
		if j := liveguard.JudgeClickTarget(target, userUtterance); !j.Allowed {
			return map[string]any{"ok": false, "verdict": "confirm_required", "reason": j.Reason,
				"error": j.Message, "next": j.Message}
		}
		stateMu.Lock()
		screenForGate := lastScreen.screenCtx
		stateMu.Unlock()
		if out, blocked := e.purchaseGateResult(target, screenForGate); blocked {
			return out
		}
		if e.liveGuard != nil {
			if j := e.liveGuard.CheckBefore(liveguard.Action{Tool: "click_target", Target: target, TaskID: taskID}); j.Verdict == liveguard.WarnStuck {
				return stuckToolResult(j)
			}
		}
		stateMu.Lock()
		before := *lastScreen
		stateMu.Unlock()
		if before.screenCtx == "" {
			before = e.capturePlannerScreenContext(ctx)
		}
		ep := e.epoch.Load()
		if err := e.groundAndClick(ctx, ep, target, btn, false, t0); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
		settle := 180 * time.Millisecond
		if nextIsType {
			settle = 0
		}
		after, changed, known := e.postActionObserveSettle(ctx, stateMu, lastScreen, before, settle)
		if e.liveGuard != nil {
			e.liveGuard.RecordAfter(liveguard.Action{Tool: "click_target", Target: target, TaskID: taskID, Changed: changed, ChangedKnown: known})
		}
		e.recordLiveAction(taskID, "click_target", target, before.procName)
		out := map[string]any{"ok": true, "clicked": target, "renumbered": true,
			"screen_changed": changed, "element_count": len(after.idMap), "screen": after.screenCtx,
			"next": "Ergebnis im frischen Snapshot prüfen, erst dann Ziel als erreicht melden oder nächsten Schritt machen"}
		if known && !changed {
			out["warning"] = "Bildschirm unverändert nach diesem Klick. Kein Fortschritt behaupten. Das Fenster reagiert vermutlich nicht (evtl. erhöht/UIPI/Installer). Nicht denselben Klick wiederholen; ehrlich melden."
		}
		if w := liveguard.ZeroElementsWarning(len(after.idMap), after.hwnd != 0); w != "" {
			out["warning"] = w
		}
		return out

	case "open_app":
		app := argString(fc.Args, "app")
		fmt.Printf(" (%s)\n", app)
		if app == "" {
			return map[string]any{"ok": false, "error": "app fehlt"}
		}
		if e.dryRun.Load() {
			return map[string]any{"ok": true, "dry_run": true, "app": app}
		}
		// Verify the foreground window really is the app; "Öffne
		// Notepad" needed four attempts in the field test because
		// success was claimed without checking. One retry, then an
		// honest failure with the actual foreground window.
		var msg string
		var fg win32.WindowIdentity
		verified := false
		for attempt := 0; attempt < 2 && !verified; attempt++ {
			if ctx.Err() != nil {
				// cancel-app: an aborted start must not retry.
				return map[string]any{"ok": false, "verdict": "cancelled", "error": "App-Start abgebrochen, kein zweiter Versuch."}
			}
			m, err := win32.OpenOrFocusApp(app)
			if err != nil {
				return map[string]any{"ok": false, "error": err.Error()}
			}
			msg = m
			waitUntil := time.Now().Add(1200 * time.Millisecond)
			for time.Now().Before(waitUntil) {
				if ctx.Err() != nil {
					break
				}
				fg, _ = win32.ForegroundSnapshot()
				if fg.HWND != 0 && liveguard.AppForegroundMatch(app, fg.ProcessName, fg.Title) {
					verified = true
					break
				}
				time.Sleep(80 * time.Millisecond)
			}
		}
		stateMu.Lock()
		*lastScreen = plannerScreenState{} // invalidate stale UIA IDs from previous app
		stateMu.Unlock()
		if !verified {
			return map[string]any{"ok": false, "verified": false,
				"error":      fmt.Sprintf("%s wurde gestartet/fokussiert, ist aber nicht im Vordergrund (aktiv: %s — %q). Nicht als geöffnet melden.", app, fg.ProcessName, fg.Title),
				"foreground": fg.ProcessName + " — " + fg.Title,
				"next":       "observe_screen aufrufen und prüfen, welches Fenster aktiv ist; ggf. Nutzer um Hilfe bitten statt erneut zu starten"}
		}
		e.journal.Record(msg, false)
		e.recordLiveAction(taskID, "open_app", app, fg.ProcessName)
		return attachLiveGoal(map[string]any{"ok": true, "result": msg, "verified": true, "renumbered": true,
			"foreground": fg.ProcessName + " — " + fg.Title,
			"next":       "observe_screen aufrufen, bevor du click_id im neuen Fenster nutzt"},
			fc, plannerScreenState{procName: fg.ProcessName, title: fg.Title})

	case "open_url":
		rawURL := argString(fc.Args, "url")
		fmt.Printf(" (%s)\n", rawURL)
		if rawURL == "" {
			return map[string]any{"ok": false, "error": "url fehlt"}
		}
		if e.dryRun.Load() {
			return map[string]any{"ok": true, "dry_run": true, "url": rawURL}
		}
		stateMu.Lock()
		beforeURL := *lastScreen
		stateMu.Unlock()
		if err := win32.OpenSafeURL(rawURL); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
		// Kein ungeprüftes ok mehr: Kontroll-Snapshot aufnehmen und
		// das weiche goalcheck-Ziel (Host sichtbar) auswerten. Der
		// frische Snapshot geht mit ans Modell, damit es die Seite
		// wirklich sieht statt Erfolg zu raten.
		afterURL, changedURL, _ := e.postActionObserveSettle(ctx, stateMu, lastScreen, beforeURL, 600*time.Millisecond)
		e.journal.Record("URL: "+rawURL, false)
		e.recordLiveAction(taskID, "open_url", rawURL, afterURL.procName)
		out := map[string]any{"ok": true, "url": rawURL, "renumbered": true,
			"foreground":     afterURL.procName + " — " + afterURL.title,
			"screen_changed": changedURL, "element_count": len(afterURL.idMap),
			"screen": afterURL.screenCtx,
			"next":   "Im frischen Snapshot prüfen, ob die Seite geladen ist; erst dann Ziel als erreicht melden"}
		return attachLiveGoal(out, fc, afterURL)

	case "type_text":
		text := argString(fc.Args, "text")
		replacePrev := argBool(fc.Args, "replace_previous") || argBool(fc.Args, "replace_all")
		pressEnter := argBool(fc.Args, "press_enter")
		fmt.Printf(" (%q, replace=%v)\n", text, replacePrev)
		if text == "" {
			return map[string]any{"ok": false, "error": "text fehlt"}
		}
		if e.dryRun.Load() {
			return map[string]any{"ok": true, "dry_run": true, "text": text}
		}
		fgBefore, _ := win32.ForegroundSnapshot()
		stateMu.Lock()
		before := *lastScreen
		stateMu.Unlock()
		// Focus poll instead of blind pauses (Codex PR6 speed):
		// every 10 ms, max 245 ms, proceed as soon as an editable
		// field is focused in the same window, or a container focus
		// with an editable in the snapshot (GSC menu). Window
		// change / cancel / password = hard stop, never type.
		snapshotHasEditable := false
		editableNames := map[string]int{}
		for _, el := range before.idMap {
			if liveguard.EditableControlType(el.ControlType) {
				snapshotHasEditable = true
				editableNames[strings.ToLower(strings.TrimSpace(el.Name))]++
			}
		}
		var foc win32.FocusedUIA
		focusKnown := false
		poll := liveguard.PollUntil(func() (bool, bool) {
			if ctx.Err() != nil {
				return false, true
			}
			if fg, _ := win32.ForegroundSnapshot(); fgBefore.HWND != 0 && fg.HWND != 0 && fg.HWND != fgBefore.HWND {
				return false, true // window changed: never type into the other window
			}
			f, ferr := win32.DefaultUIA().FocusedElement(ctx, 60*time.Millisecond)
			if ferr != nil || !f.Found {
				return false, false
			}
			foc, focusKnown = f, true
			if f.IsPassword {
				return false, true
			}
			if liveguard.EditableControlType(f.ControlType) {
				// Two same-named fields: ambiguous target, stop.
				if editableNames[strings.ToLower(strings.TrimSpace(f.Name))] > 1 {
					return false, true
				}
				return true, false
			}
			// Container focus with editable present: caret may sit
			// in the nested field (GSC) — proceed, verify after.
			return snapshotHasEditable, false
		}, 10*time.Millisecond, 245*time.Millisecond, time.Sleep)
		if poll.Stopped && ctx.Err() != nil {
			return map[string]any{"ok": false, "verdict": "cancelled",
				"error": "Tippen abgebrochen, keine Tasten gesendet.", "keys_sent": false, "sent": false}
		}
		sig := liveguard.TypeSignals{
			SnapshotKnown:       len(before.idMap) > 0,
			SnapshotHasEditable: snapshotHasEditable,
			Utterance:           userUtterance,
		}
		if focusKnown {
			sig.FocusFound = true
			sig.FocusControlType = foc.ControlType
			sig.FocusName = foc.Name
			sig.FocusIsPassword = foc.IsPassword
		}
		judgment := liveguard.JudgeTypeText(sig)
		if poll.Stopped && !judgment.Allowed {
			return map[string]any{"ok": false, "verdict": "type_refused", "reason": judgment.Reason,
				"error": judgment.Message, "next": judgment.Message, "keys_sent": false, "sent": false}
		}
		if poll.Stopped && judgment.Allowed && focusKnown && editableNames[strings.ToLower(strings.TrimSpace(foc.Name))] > 1 && liveguard.EditableControlType(foc.ControlType) {
			return map[string]any{"ok": false, "verdict": "clarify", "reason": "ambiguous_field",
				"error":     "Zwei gleichnamige Eingabefelder: Ziel unklar, nichts getippt. Eine kurze Rückfrage stellen, welches Feld gemeint ist.",
				"keys_sent": false, "sent": false}
		}
		if !judgment.Allowed {
			return map[string]any{"ok": false, "verdict": "type_refused", "reason": judgment.Reason,
				"error": judgment.Message, "next": judgment.Message, "keys_sent": false, "sent": false}
		}
		enterAllowed, enterNote := liveguard.JudgePressEnter(pressEnter, userUtterance)
		status := liveguard.TypeStatus{Requested: true}
		// Re-check window + cancel immediately before every key
		// press with external effect (Ctrl+A, Delete, text, Enter).
		guardKeys := func() error {
			if ctx.Err() != nil {
				return fmt.Errorf("abgebrochen")
			}
			if fg, _ := win32.ForegroundSnapshot(); fgBefore.HWND != 0 && fg.HWND != 0 && fg.HWND != fgBefore.HWND {
				return fmt.Errorf("Fenster gewechselt, Eingabe gestoppt")
			}
			return nil
		}
		fail := func(err error) map[string]any {
			status.Failed = err.Error()
			return map[string]any{"ok": false, "verdict": "type_failed", "error": status.Message(),
				"keys_sent": status.KeysHandedOver, "enter_pressed": status.EnterPressed,
				"sent": false, "outcome": status.Message(), "next": status.Message()}
		}
		if replacePrev {
			if err := guardKeys(); err != nil {
				return fail(err)
			}
			if err := win32.PressHotkey([]string{"ctrl", "a"}); err != nil {
				return fail(err)
			}
			status.KeysHandedOver = true
			time.Sleep(35 * time.Millisecond)
			if err := guardKeys(); err != nil {
				// cancel-ctrl-a: no Delete may follow.
				return fail(err)
			}
			if err := win32.PressHotkey([]string{"delete"}); err != nil {
				return fail(err)
			}
			time.Sleep(35 * time.Millisecond)
		}
		if err := guardKeys(); err != nil {
			return fail(err)
		}
		if err := win32.TypeText(text, func() bool { return ctx.Err() != nil }); err != nil {
			return fail(err)
		}
		status.KeysHandedOver = true
		if enterAllowed {
			if err := guardKeys(); err != nil {
				return fail(err)
			}
			time.Sleep(30 * time.Millisecond)
			if err := win32.PressHotkey([]string{"enter"}); err != nil {
				return fail(err) // failed Enter = not sent
			}
			status.EnterPressed = true
		}
		e.journal.Record("Text getippt", true)
		// Final control stays: 180 ms settle, then verify arrival
		// with a new exact value at the target, never substring.
		after, changed, known := e.postActionObserve(ctx, stateMu, lastScreen, before)
		candidates := liveguard.CandidatesFor(text, screenElementNames(after), 8)
		arrived := liveguard.ArrivedInFieldProof(text, screenElementNames(before), screenElementNames(after))
		status.ArrivedInField = arrived
		outcome := status.Message()
		if !arrived && known && !changed {
			outcome = "Tasten übergeben, Bildschirm unverändert: Text vermutlich nicht angekommen. Einmal Eingabefeld fokussieren und erneut tippen; keine erfundene System-Blockade behaupten."
		}
		out := map[string]any{"ok": true, "typed": text, "cleared_first": replacePrev,
			"requested": true, "keys_sent": status.KeysHandedOver,
			"arrived_in_field": arrived, "enter_pressed": status.EnterPressed,
			"sent": status.Sent(), "send_confirmed": status.SendConfirmed,
			"focus_reason": judgment.Reason, "focus_note": judgment.Message,
			"focus_poll_ms":  poll.Elapsed.Milliseconds(),
			"screen_changed": changed, "text_visible": arrived,
			"element_count": len(after.idMap), "screen": after.screenCtx,
			"candidates": candidates, "outcome": outcome, "enter_note": enterNote,
			"renumbered": true,
			"next":       outcome + " " + enterNote}
		if known && !changed && !arrived {
			out["warning"] = outcome
		}
		return attachLiveGoal(out, fc, after)

	case "hotkey":
		keys := argStringSlice(fc.Args, "keys")
		fmt.Printf(" (%v)\n", keys)
		if len(keys) == 0 || len(keys) > 4 {
			return map[string]any{"ok": false, "error": "ungültige keys"}
		}
		policy := liveguard.JudgeHotkey(keys, userUtterance)
		if !policy.Allowed {
			fmt.Printf(" (blockiert: %s)\n", policy.Reason)
			return map[string]any{"ok": false, "verdict": "confirm_required",
				"reason": policy.Reason, "error": policy.Message, "next": policy.Message}
		}
		if e.dryRun.Load() {
			return map[string]any{"ok": true, "dry_run": true, "keys": keys}
		}
		if err := win32.PressHotkey(keys); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
		e.journal.Record(fmt.Sprintf("Hotkey %v (%s)", keys, policy.Reason), false)
		return map[string]any{"ok": true, "keys": keys, "policy": policy.Reason,
			"next": "observe_screen aufrufen und Ergebnis prüfen"}

	case "scroll":
		notches := argInt(fc.Args, "notches")
		if notches == 0 {
			notches = -5
		}
		if notches > 20 {
			notches = 20
		} else if notches < -20 {
			notches = -20
		}
		fmt.Printf(" (%d)\n", notches)
		if e.dryRun.Load() {
			return map[string]any{"ok": true, "dry_run": true, "notches": notches}
		}
		if err := win32.ScrollWheel(notches); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
		stateMu.Lock()
		*lastScreen = plannerScreenState{}
		stateMu.Unlock()
		return map[string]any{"ok": true, "notches": notches,
			"next": "observe_screen aufrufen, bevor du click_id nutzt"}

	default:
		fmt.Println(" (unbekanntes Tool)")
		return map[string]any{"ok": false, "error": "unbekanntes Tool: " + fc.Name}
	}
}

// attachLiveGoal hängt das deterministische goalcheck-Verdikt an ein
// Tool-Ergebnis (goalcheck.LiveGoal). Hart + nachweislich nicht
// erreicht kippt ok auf false — das Modell darf dann keinen Erfolg
// melden. Weiche Ziele und Unknown bleiben Warnung/Notiz.
// purchaseGateResult prüft einen Klick gegen das Kauf-Gate (N-12):
// Warenkorb ok, Kaufabschluss immer Bestätigung, über der
// eingestellten Schwelle nur mit App-Bestätigung.
func (e *Engine) purchaseGateResult(label, screenCtx string) (map[string]any, bool) {
	v := purchasegate.Judge(label, screenCtx, e.cfg.PurchaseThresholdEUR)
	if v.Allowed {
		return nil, false
	}
	return map[string]any{"ok": false, "verdict": "confirm_required",
		"reason": "purchase_gate", "needs_app_confirmation": v.NeedsAppOK,
		"amount_eur": v.AmountEUR, "amount_known": v.AmountKnown,
		"error": v.Reason, "next": "Klaus um Bestätigung bitten; ohne sein Ja nicht klicken"}, true
}

func attachLiveGoal(out map[string]any, fc live.ToolCall, screen plannerScreenState) map[string]any {
	goal, hard, ok := goalcheck.LiveGoal(fc.Name, fc.Args, win32.AppProcesses)
	if !ok {
		return out
	}
	res := goalcheck.Evaluate(goal, goalView(screen))
	for k, v := range goalcheck.VerdictFields(goal, res, hard) {
		out[k] = v
	}
	if goalcheck.BlocksSuccess(res, hard) {
		out["ok"] = false
		out["verified"] = false
		out["error"] = "Zielprüfung: " + res.Reason + ". Nicht als erledigt melden."
		out["next"] = "observe_screen aufrufen und prüfen, welches Fenster aktiv ist; Ursache ehrlich melden statt Erfolg zu behaupten"
	}
	return out
}

func argString(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func argInt(args map[string]any, key string) int {
	if args == nil {
		return 0
	}
	v, ok := args[key]
	if !ok || v == nil {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	default:
		return 0
	}
}

func argBool(args map[string]any, key string) bool {
	if args == nil {
		return false
	}
	v, ok := args[key]
	if !ok || v == nil {
		return false
	}
	b, _ := v.(bool)
	return b
}

func argStringSlice(args map[string]any, key string) []string {
	if args == nil {
		return nil
	}
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		if s := strings.TrimSpace(fmt.Sprint(it)); s != "" {
			out = append(out, s)
		}
	}
	return out
}
