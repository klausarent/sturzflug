//go:build windows

package engine

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/klausarent/sturzflug/internal/decision"
	"github.com/klausarent/sturzflug/internal/grounding"
	"github.com/klausarent/sturzflug/internal/live"
	"github.com/klausarent/sturzflug/internal/privacy"
	"github.com/klausarent/sturzflug/internal/router"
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
	muted.Store(!e.cfg.WakeMode) // --ptt starts muted (F9-only), normal mode starts live hands-free

	updateLiveHUD := func() {
		if pttStreaming.Load() {
			e.overlay.SetStatus(win32.StateListening, "LUNO")
			return
		}
		if muted.Load() {
			e.overlay.SetStatus(win32.StatePrivacyPaused, "STUMM")
			return
		}
		if e.dryRun.Load() {
			e.overlay.SetStatus(win32.StateDryRun, "DRY-RUN")
		} else {
			e.overlay.SetStatus(win32.StateIdle, "LUNO")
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
		APIKey:   e.cfg.GeminiAPIKey,
		Model:    e.cfg.GeminiLiveModel,
		WakeWord: wakeLabel,
		PTTOnly:  !e.cfg.WakeMode,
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
	fmt.Printf("  Mikrofon:  %d Hz, %d Kanal/Kanäle\n", e.audio.SampleRate(), e.audio.Channels())
	fmt.Printf("  Modus:     Gemini Live Multimodal (%s)\n", e.cfg.GeminiLiveModel)
	fmt.Printf("  Sprache:   %s\n", micStr)
	fmt.Printf("  Grounding: Live-UIA-DOM (~60 ms, click_id) + Bildschirmfoto + Clef-2 Fallback\n")
	fmt.Println("  Hotkeys:   [Strg+Umschalt+M] Stumm/Freihand | [F9 halten] PTT | [Strg+Umschalt+F9] Live/Dry-Run | [Pause/Esc] Stopp | [Strg+C] Ende")
	fmt.Println()

	var (
		stateMu       sync.Mutex
		lastScreen    plannerScreenState
		lastInputLine strings.Builder
		lastOutputBuf strings.Builder
		lastUtterance string
	)

	// Serialize tool batches cleanly with per-batch cancellable context so barge-in / PanicStop aborts immediately.
	var (
		toolMu        sync.Mutex
		toolCancel    context.CancelFunc
		cancelledIDs  = map[string]bool{}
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
				}
				stateMu.Unlock()
				if inText != "" {
					fmt.Printf("[DU] %s\n", inText)
				}
				if outText != "" {
					fmt.Printf("[LUNO] %s\n", outText)
				}
				updateLiveHUD()

			case live.EventToolCall:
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

					results := make([]live.ToolResult, 0, len(batch))
					for i, fc := range batch {
						if isCancelledID(fc.ID) {
							continue
						}
						if runCtx.Err() != nil {
							results = append(results, live.ToolResult{
								ID:     fc.ID,
								Name:   fc.Name,
								Output: map[string]any{"ok": false, "error": "abgebrochen"},
							})
							continue
						}
						out := e.executeLiveToolCall(runCtx, liveClient, fc, userUtterance, &stateMu, &lastScreen)
						results = append(results, live.ToolResult{
							ID:     fc.ID,
							Name:   fc.Name,
							Output: out,
						})
						// Brief UI focus settle when click_id/click_target is immediately followed by type_text in the same batch.
						if (fc.Name == "click_id" || fc.Name == "click_target") && i+1 < len(batch) && batch[i+1].Name == "type_text" {
							time.Sleep(110 * time.Millisecond)
						}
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
				next := !muted.Load()
				muted.Store(next)
				if next {
					_ = liveClient.SendAudioStreamEnd(ctx)
					fmt.Println("[MIKROFON] STUMM (Privatsphäre aktiv — 0 Hintergrund-Audio; [F9 halten] geht weiter).")
				} else {
					fmt.Println("[MIKROFON] FREIHAND aktiv (Luno hört wieder direkt zu).")
				}
				updateLiveHUD()

			case win32.EventPTTDown:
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

func (e *Engine) executeLiveToolCall(
	ctx context.Context,
	client *live.Client,
	fc live.ToolCall,
	userUtterance string,
	stateMu *sync.Mutex,
	lastScreen *plannerScreenState,
) map[string]any {
	t0 := time.Now()
	fmt.Printf("[TOOL] %s", fc.Name)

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
		return map[string]any{
			"ok":            true,
			"protected":     blocked,
			"image_sent":    sentImage,
			"element_count": len(screen.idMap),
			"screen":        screen.screenCtx,
		}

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
			fmt.Printf(" (#%d nicht gefunden)\n", id)
			return map[string]any{"ok": false, "error": fmt.Sprintf("UIA-ID #%d nicht im letzten observe_screen — bitte zuerst observe_screen aufrufen", id)}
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
		// The click changed the screen: IDs from before it are stale.
		stateMu.Lock()
		*lastScreen = plannerScreenState{}
		stateMu.Unlock()
		return map[string]any{"ok": true, "clicked": el.Name, "x": cx, "y": cy,
			"next": "observe_screen aufrufen, Ergebnis prüfen, erst dann Ziel als erreicht melden oder nächsten Schritt machen"}

	case "click_target":
		target := argString(fc.Args, "target")
		btn := argString(fc.Args, "button")
		if target == "" {
			fmt.Println(" (leeres Ziel)")
			return map[string]any{"ok": false, "error": "target fehlt"}
		}
		fmt.Printf(" (%q)\n", target)
		ep := e.epoch.Load()
		if err := e.groundAndClick(ctx, ep, target, btn, false, t0); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
		stateMu.Lock()
		*lastScreen = plannerScreenState{}
		stateMu.Unlock()
		return map[string]any{"ok": true, "clicked": target,
			"next": "observe_screen aufrufen, Ergebnis prüfen, erst dann Ziel als erreicht melden oder nächsten Schritt machen"}

	case "open_app":
		app := argString(fc.Args, "app")
		fmt.Printf(" (%s)\n", app)
		if app == "" {
			return map[string]any{"ok": false, "error": "app fehlt"}
		}
		if e.dryRun.Load() {
			return map[string]any{"ok": true, "dry_run": true, "app": app}
		}
		prevFg, _ := win32.ForegroundSnapshot()
		msg, err := win32.OpenOrFocusApp(app)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
		// Bounded readiness poll so subsequent observe_screen sees the newly activated window.
		waitUntil := time.Now().Add(900 * time.Millisecond)
		for time.Now().Before(waitUntil) {
			if ctx.Err() != nil {
				break
			}
			time.Sleep(80 * time.Millisecond)
			if curFg, _ := win32.ForegroundSnapshot(); curFg.HWND != 0 && curFg.HWND != prevFg.HWND {
				time.Sleep(100 * time.Millisecond)
				break
			}
		}
		stateMu.Lock()
		*lastScreen = plannerScreenState{} // invalidate stale UIA IDs from previous app
		stateMu.Unlock()
		e.journal.Record(msg, false)
		return map[string]any{"ok": true, "result": msg}

	case "open_url":
		rawURL := argString(fc.Args, "url")
		fmt.Printf(" (%s)\n", rawURL)
		if rawURL == "" {
			return map[string]any{"ok": false, "error": "url fehlt"}
		}
		if e.dryRun.Load() {
			return map[string]any{"ok": true, "dry_run": true, "url": rawURL}
		}
		if err := win32.OpenSafeURL(rawURL); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
		stateMu.Lock()
		*lastScreen = plannerScreenState{}
		stateMu.Unlock()
		e.journal.Record("URL: "+rawURL, false)
		return map[string]any{"ok": true, "url": rawURL}

	case "type_text":
		text := argString(fc.Args, "text")
		replacePrev := argBool(fc.Args, "replace_previous")
		pressEnter := argBool(fc.Args, "press_enter")
		fmt.Printf(" (%q, replace=%v)\n", text, replacePrev)
		if text == "" {
			return map[string]any{"ok": false, "error": "text fehlt"}
		}
		if e.dryRun.Load() {
			return map[string]any{"ok": true, "dry_run": true, "text": text}
		}
		fgBefore, _ := win32.ForegroundSnapshot()
		if foc, ferr := win32.DefaultUIA().FocusedElement(ctx, 120*time.Millisecond); ferr == nil && foc.Found && foc.IsPassword {
			return map[string]any{"ok": false, "error": "Sicherheitsstopp: Fokus liegt auf einem Passwortfeld"}
		}
		if replacePrev {
			if prev, ok := e.getRecentContext(30 * time.Second); ok && prev.WindowHWND != 0 && prev.WindowHWND == fgBefore.HWND {
				prevRunes := len([]rune(prev.TypedText))
				if prevRunes > 0 && prevRunes <= 40 {
					for i := 0; i < prevRunes; i++ {
						_ = win32.PressHotkey([]string{"backspace"})
					}
					time.Sleep(35 * time.Millisecond)
				}
			}
		}
		if err := win32.TypeText(text, func() bool { return ctx.Err() != nil }); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
		if pressEnter && ctx.Err() == nil {
			time.Sleep(30 * time.Millisecond)
			_ = win32.PressHotkey([]string{"enter"})
		}
		e.recordActionContext(userUtterance, router.Decision{Kind: router.ActionTypeText, Text: text, Reason: "Live type_text"}, fgBefore.HWND)
		e.journal.Record("Text getippt", true)
		return map[string]any{"ok": true, "typed": text}

	case "hotkey":
		keys := argStringSlice(fc.Args, "keys")
		fmt.Printf(" (%v)\n", keys)
		if len(keys) == 0 || len(keys) > 4 {
			return map[string]any{"ok": false, "error": "ungültige keys"}
		}
		joined := strings.ToLower(strings.Join(keys, "+"))
		if joined == "alt+f4" || joined == "win+r" || joined == "ctrl+alt+del" || joined == "ctrl+alt+delete" {
			return map[string]any{"ok": false, "error": "riskanter Hotkey blockiert"}
		}
		if e.dryRun.Load() {
			return map[string]any{"ok": true, "dry_run": true, "keys": keys}
		}
		if err := win32.PressHotkey(keys); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
		e.journal.Record(fmt.Sprintf("Hotkey %v", keys), false)
		return map[string]any{"ok": true, "keys": keys}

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
