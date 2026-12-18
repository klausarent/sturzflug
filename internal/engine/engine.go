//go:build windows

package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/klausarent/sturzflug/internal/config"
	"github.com/klausarent/sturzflug/internal/grounding"
	"github.com/klausarent/sturzflug/internal/journal"
	"github.com/klausarent/sturzflug/internal/planner"
	"github.com/klausarent/sturzflug/internal/privacy"
	"github.com/klausarent/sturzflug/internal/router"
	"github.com/klausarent/sturzflug/internal/stt"
	"github.com/klausarent/sturzflug/internal/win32"
)

type pendingConfirm struct {
	decision  router.Decision
	hwnd      uintptr
	expiresAt time.Time
}

// Engine orchestrates real-time German voice desktop control on Windows 11.
type Engine struct {
	cfg      config.Config
	capturer *win32.Capturer
	audio    *win32.AudioRecorder
	hooks    *win32.HookManager
	overlay  *win32.Overlay
	stt      *stt.Client
	grounder *grounding.Clef2Grounder
	planner  *planner.Planner
	journal  *journal.Journal

	epoch     atomic.Uint64
	pttSessID atomic.Uint64
	dryRun    atomic.Bool

	wakeMu          sync.Mutex
	wakeActiveUntil time.Time

	confirmMu sync.Mutex
	pending   *pendingConfirm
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
			Provider:            cfg.STTProvider,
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
			OllamaURL:           cfg.OllamaURL,
			OllamaModel:         cfg.OllamaModel,
			CloudflareAccountID: cfg.CloudflareAccountID,
			CloudflareToken:     cfg.CloudflareToken,
			CFModel:             cfg.CFPlannerModel,
		}),
		journal: journal.New(32),
	}
	e.dryRun.Store(cfg.DryRun)
	return e
}

// Run starts audio, hooks, and the native Win32 overlay until ctx is cancelled.
func (e *Engine) Run(ctx context.Context) error {
	win32.EnablePerMonitorDPIV2()
	defer e.capturer.Close()

	if err := e.audio.Start(); err != nil {
		return fmt.Errorf("Mikrofon-Start fehlgeschlagen: %w", err)
	}
	defer e.audio.Stop()
	e.audio.SetWakeVAD(e.cfg.WakeMode)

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
	fmt.Printf("  STT:       %s (Deutsch)\n", e.cfg.STTProvider)
	fmt.Printf("  Grounding: Win32 Fast-Path + Cloudflare %s (2-Stufen-Raster)\n", e.cfg.ClefModel)
	fmt.Printf("  Planer:    %s\n", e.cfg.PlannerMode)
	if e.cfg.WakeMode {
		fmt.Printf("  Startwort: \"%s\" (z. B. \"%s, öffne Chrome\" oder erst \"%s\" sagen) | [F9] geht weiterhin optional\n", wakeLabel, wakeLabel, wakeLabel)
	} else {
		fmt.Println("  Modus:     Push-to-Talk ([F9 halten] zum Sprechen)")
	}
	fmt.Println("  Hotkeys:   [Strg+Umschalt+F9] Live/Dry-Run | [Pause/Esc] Stopp | [Strg+C] Beenden")
	fmt.Println()

	for {
		select {
		case <-ctx.Done():
			return nil
		case utt := <-e.audio.Utterances():
			if !e.cfg.WakeMode {
				continue
			}
			ep := e.epoch.Add(1)
			go e.handleWakeUtterance(ctx, ep, utt)
		case ev := <-e.hooks.Events():
			switch ev {
			case win32.EventPTTDown:
				// Barge-in: pressing F9 immediately cancels any running plan.
				e.epoch.Add(1)
				e.hooks.SetPlanActive(false)
				sid := e.audio.BeginPTT()
				e.pttSessID.Store(sid)
				fmt.Println("[HÖRE ZU...] (F9 halten, zum Ausführen loslassen)")
				e.overlay.SetStatus(win32.StateListening, "HOERE ZU ...")

			case win32.EventPTTUp:
				ep := e.epoch.Add(1)
				sid := e.pttSessID.Load()
				go e.handleUtterance(ctx, ep, sid)

			case win32.EventPanicStop:
				e.epoch.Add(1)
				e.hooks.SetPlanActive(false)
				e.clearPendingConfirm()
				fmt.Println("[STOPP] Laufende Aktion sofort abgebrochen.")
				e.overlay.SetStatus(win32.StateError, "GESTOPPT")
				time.AfterFunc(900*time.Millisecond, e.refreshIdleHUD)

			case win32.EventUserTakeover:
				e.epoch.Add(1)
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

func (e *Engine) refreshIdleHUD() {
	if e.isWakeWindowOpen() {
		e.overlay.SetStatus(win32.StateListening, "LUNO HOERT ZU")
		return
	}
	if e.dryRun.Load() {
		e.overlay.SetStatus(win32.StateDryRun, "DRY-RUN")
	} else {
		e.overlay.SetStatus(win32.StateIdle, "LUNO")
	}
}

func (e *Engine) openWakeWindow(d time.Duration) {
	e.wakeMu.Lock()
	e.wakeActiveUntil = time.Now().Add(d)
	e.wakeMu.Unlock()
	e.overlay.SetStatus(win32.StateListening, "LUNO HOERT ZU")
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

func (e *Engine) handleWakeUtterance(ctx context.Context, ep uint64, utt win32.Utterance) {
	t0 := time.Now()
	if e.cfg.SaveLastClick {
		_ = os.MkdirAll("artifacts", 0o755)
		_ = os.WriteFile(filepath.Join("artifacts", "last_audio.wav"), utt.WAV, 0o644)
	}
	if e.isStale(ep) {
		return
	}

	sttRes, err := e.stt.Transcribe(ctx, utt.WAV)
	if err != nil {
		return
	}
	if e.isStale(ep) {
		return
	}
	text := strings.TrimSpace(sttRes.Text)
	if text == "" {
		return
	}

	wake := router.ExtractWakeCommand(text, e.cfg.WakeWord)
	cmdText := ""
	if wake.Triggered {
		if wake.Command == "" {
			fmt.Printf("[LUNO] Ich höre zu! (8 s aktiv — sag jetzt deinen Befehl) (%.0f ms | %.2fs Audio, Peak %.3f)\n",
				sttRes.LatencyMs, utt.DurSec, utt.RawPeak)
			e.openWakeWindow(8 * time.Second)
			return
		}
		cmdText = wake.Command
		e.closeWakeWindow()
	} else if e.isWakeWindowOpen() {
		cmdText = text
		e.closeWakeWindow()
	} else {
		// Ambient speech without "Luno" -> stay quiet.
		return
	}

	fmt.Printf("[LUNO GEHÖRT] %q (%.0f ms via %s | %.2fs Audio, Peak %.3f)\n",
		cmdText, sttRes.LatencyMs, sttRes.Provider, utt.DurSec, utt.RawPeak)

	dec := router.RouteGerman(cmdText, win32.MatchKnownApp)
	if err := e.executeDecision(ctx, ep, dec, t0); err != nil {
		fmt.Printf("[FEHLER] %v\n", err)
		e.overlay.SetStatus(win32.StateError, "FEHLER")
		time.AfterFunc(1200*time.Millisecond, e.refreshIdleHUD)
		return
	}
	e.refreshIdleHUD()
}

func (e *Engine) isStale(ep uint64) bool {
	return e.epoch.Load() != ep
}

func (e *Engine) handleUtterance(ctx context.Context, ep uint64, sessionID uint64) {
	t0 := time.Now()
	e.overlay.SetStatus(win32.StateWorking, "ERKENNE ...")

	wav, durSec, rawPeak, err := e.audio.EndPTT(sessionID, e.cfg.PTTPostRollMs)
	if err != nil {
		fmt.Printf("[AUDIO] %v (%.2fs, Peak %.4f)\n", err, durSec, rawPeak)
		e.refreshIdleHUD()
		return
	}
	if e.cfg.SaveLastClick {
		_ = os.MkdirAll("artifacts", 0o755)
		_ = os.WriteFile(filepath.Join("artifacts", "last_audio.wav"), wav, 0o644)
	}
	if e.isStale(ep) {
		return
	}

	sttRes, err := e.stt.Transcribe(ctx, wav)
	if err != nil {
		fmt.Printf("[STT-FEHLER] %v\n", err)
		e.overlay.SetStatus(win32.StateError, "STT FEHLER")
		time.AfterFunc(1200*time.Millisecond, e.refreshIdleHUD)
		return
	}
	if e.isStale(ep) {
		return
	}
	text := strings.TrimSpace(sttRes.Text)
	if text == "" {
		fmt.Printf("[STT] (leer, %.2fs Audio, Peak %.3f, %.0f ms)\n", durSec, rawPeak, sttRes.LatencyMs)
		e.refreshIdleHUD()
		return
	}
	fmt.Printf("[GEHÖRT] %q (%.0f ms via %s | %.2fs Audio, Peak %.3f)\n", text, sttRes.LatencyMs, sttRes.Provider, durSec, rawPeak)

	dec := router.RouteGerman(text, win32.MatchKnownApp)
	if err := e.executeDecision(ctx, ep, dec, t0); err != nil {
		fmt.Printf("[FEHLER] %v\n", err)
		e.overlay.SetStatus(win32.StateError, "FEHLER")
		time.AfterFunc(1200*time.Millisecond, e.refreshIdleHUD)
		return
	}
	e.refreshIdleHUD()
}

func (e *Engine) executeDecision(ctx context.Context, ep uint64, dec router.Decision, tStart time.Time) error {
	if e.isStale(ep) {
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
		pend.decision.Destructive = false
		return e.executeDecision(ctx, ep, pend.decision, tStart)
	}
	if dec.Kind == router.ActionCancel {
		e.clearPendingConfirm()
		e.epoch.Add(1)
		fmt.Println("[ABBRUCH] Aktion verworfen.")
		return nil
	}
	if dec.Destructive && !e.dryRun.Load() {
		fg, _ := win32.ForegroundSnapshot()
		e.setPendingConfirm(dec, fg.HWND)
		fmt.Printf("[BESTÄTIGUNG] Kritische Aktion (%s) — sag innerhalb von 5 s \"ja\" zum Ausführen.\n", dec.Reason)
		e.overlay.SetStatus(win32.StateWorking, "SAG JA ZUM OK")
		return nil
	}

	switch dec.Kind {
	case router.ActionNone:
		if dec.Reason != "" && dec.Reason != "leer" {
			fmt.Printf("[IGNORIEREN] %s\n", dec.Reason)
		}
		return nil

	case router.ActionOpenApp:
		if e.dryRun.Load() {
			fmt.Printf("[DRY-RUN] App öffnen/fokussieren: %s\n", dec.AppName)
			return nil
		}
		msg, err := win32.OpenOrFocusApp(dec.AppName)
		if err != nil {
			return err
		}
		e.journal.Record(msg, false)
		fmt.Printf("[AKTION] %s (gesamt %.0f ms)\n", msg, msSince(tStart))
		return nil

	case router.ActionOpenURL:
		if e.dryRun.Load() {
			fmt.Printf("[DRY-RUN] URL öffnen: %s\n", dec.URL)
			return nil
		}
		if err := win32.OpenSafeURL(dec.URL); err != nil {
			return err
		}
		e.journal.Record("URL: "+dec.URL, false)
		fmt.Printf("[AKTION] Webseite geöffnet: %s (gesamt %.0f ms)\n", dec.URL, msSince(tStart))
		return nil

	case router.ActionTypeText:
		if e.dryRun.Load() {
			fmt.Printf("[DRY-RUN] Tippen: %q\n", dec.Text)
			return nil
		}
		if err := win32.TypeText(dec.Text, func() bool { return e.isStale(ep) }); err != nil {
			return err
		}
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
		return e.groundAndClick(ctx, ep, dec.VisualTarget, dec.ClickButton, dec.NeedsCursorHalo, tStart)

	case router.ActionNeedsPlan:
		return e.runPlannedTask(ctx, ep, dec.Text, dec.NeedsCursorHalo, tStart)
	}
	return nil
}

func (e *Engine) groundAndClick(ctx context.Context, ep uint64, target, button string, cursorHalo bool, tStart time.Time) error {
	e.overlay.SetStatus(win32.StateWorking, "SUCHE ZIEL ...")

	fg, controls := win32.ForegroundSnapshot()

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
		return e.applyClick(ep, fg.HWND, res, button, nil, 0, 0, tStart)
	}

	// Privacy Guard check BEFORE taking/uploading any screenshot to Cloudflare!
	verdict := privacy.Check(e.cfg.PrivacyGuard, privacy.WindowInfo{
		ProcessName:       fg.ProcessName,
		Title:             fg.Title,
		HasPasswordFields: fg.HasPasswordFields,
	})
	if verdict.Blocked {
		e.overlay.SetStatus(win32.StatePrivacyPaused, "PRIVAT-PAUSE")
		fmt.Printf("[PRIVAT-SCHUTZ] %s\n", verdict.Reason)
		time.AfterFunc(2000*time.Millisecond, e.refreshIdleHUD)
		return nil
	}

	frame, err := e.capturer.CaptureActiveMonitor()
	if err != nil {
		return fmt.Errorf("Screenshot fehlgeschlagen: %w", err)
	}
	if e.isStale(ep) {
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
	return e.applyClick(ep, fg.HWND, res, button, frame, int(frame.Bounds.Left), int(frame.Bounds.Top), tStart)
}

func (e *Engine) applyClick(ep uint64, expectedHWND uintptr, res grounding.GroundResult, button string, frame *win32.ScreenFrame, originX, originY int, tStart time.Time) error {
	if e.isStale(ep) {
		return nil
	}
	// Verify foreground window did not switch while Clef-2 was in flight.
	if expectedHWND != 0 {
		curFg, _ := win32.ForegroundSnapshot()
		if curFg.HWND != 0 && curFg.HWND != expectedHWND {
			fmt.Println("[ABBRUCH] Aktives Fenster hat während der Zielsuche gewechselt — Klick verworfen.")
			return nil
		}
	}
	if button == "" {
		button = "left"
	}
	e.overlay.FlashTargetRing(res.ScreenX, res.ScreenY, 450)

	if e.cfg.SaveLastClick && frame != nil {
		proofPath := e.cfg.LastClickPath
		if proofPath == "" {
			proofPath = filepath.Join("artifacts", "last_click.png")
		}
		_ = grounding.SaveClickProof(frame.Image, res.ScreenX-originX, res.ScreenY-originY, proofPath)
	}

	if e.dryRun.Load() {
		fmt.Printf("[DRY-RUN] %s -> (%d, %d) [%s/%s | Grounding %.0f ms | Gesamt %.0f ms]\n",
			res.Source, res.ScreenX, res.ScreenY, res.CoarseCell, res.FineCell, res.LatencyMs, msSince(tStart))
		return nil
	}

	if err := win32.MoveAndClick(res.ScreenX, res.ScreenY, button); err != nil {
		return err
	}
	e.journal.Record(fmt.Sprintf("Klick %q (%d,%d)", res.TargetHint, res.ScreenX, res.ScreenY), false)
	fmt.Printf("[KLICK] %s -> (%d, %d) [%s/%s | S1:%.0fms S2:%.0fms | Gesamt %.0f ms]\n",
		res.Source, res.ScreenX, res.ScreenY, res.CoarseCell, res.FineCell, res.Stage1Ms, res.Stage2Ms, msSince(tStart))
	return nil
}

func (e *Engine) runPlannedTask(ctx context.Context, ep uint64, utterance string, cursorHalo bool, tStart time.Time) error {
	e.overlay.SetStatus(win32.StateWorking, "PLANE ...")
	fg, _ := win32.ForegroundSnapshot()
	activeTitle := strings.TrimSpace(fg.ProcessName + " - " + fg.Title)
	if privacy.Check(e.cfg.PrivacyGuard, privacy.WindowInfo{
		ProcessName:       fg.ProcessName,
		Title:             fg.Title,
		HasPasswordFields: fg.HasPasswordFields,
	}).Blocked {
		activeTitle = "[geschütztes Fenster]"
	}

	steps, provider, err := e.planner.Plan(ctx, utterance, activeTitle)
	if err != nil {
		return fmt.Errorf("Planung fehlgeschlagen (%s): %w", provider, err)
	}
	fmt.Printf("[PLAN] %d Schritt(e) via %s\n", len(steps), provider)

	e.hooks.SetPlanActive(true)
	defer e.hooks.SetPlanActive(false)

	for i, st := range steps {
		if e.isStale(ep) {
			fmt.Println("[PLAN] Durch Benutzer/Barge-In abgebrochen.")
			return nil
		}
		fmt.Printf("  [%d/%d] %s\n", i+1, len(steps), st.Op)
		switch st.Op {
		case "open_app":
			if !e.dryRun.Load() {
				if _, err := win32.OpenOrFocusApp(st.App); err != nil {
					return err
				}
			}
		case "open_url":
			if !e.dryRun.Load() {
				if err := win32.OpenSafeURL(st.URL); err != nil {
					return err
				}
			}
		case "click_target":
			if err := e.groundAndClick(ctx, ep, st.Target, st.Button, cursorHalo, tStart); err != nil {
				return err
			}
		case "type":
			if !e.dryRun.Load() {
				if err := win32.TypeText(st.Text, func() bool { return e.isStale(ep) }); err != nil {
					return err
				}
			}
		case "hotkey":
			if !e.dryRun.Load() {
				if err := win32.PressHotkey(st.Keys); err != nil {
					return err
				}
			}
		case "scroll":
			if !e.dryRun.Load() {
				if err := win32.ScrollWheel(st.Notches); err != nil {
					return err
				}
			}
		case "sleep":
			deadline := time.Now().Add(time.Duration(st.Ms) * time.Millisecond)
			for time.Now().Before(deadline) {
				if e.isStale(ep) {
					return nil
				}
				time.Sleep(35 * time.Millisecond)
			}
		}
	}
	return nil
}

// TestShot captures the active monitor, runs Hybrid Grounding for target, and writes a proof PNG.
func (e *Engine) TestShot(ctx context.Context, target, outPath string) (grounding.GroundResult, error) {
	win32.EnablePerMonitorDPIV2()
	defer e.capturer.Close()

	fg, controls := win32.ForegroundSnapshot()
	fmt.Printf("Aktives Fenster: %s (%s) | Win32-Controls: %d\n", fg.ProcessName, fg.Title, len(controls))

	verdict := privacy.Check(e.cfg.PrivacyGuard, privacy.WindowInfo{
		ProcessName:       fg.ProcessName,
		Title:             fg.Title,
		HasPasswordFields: fg.HasPasswordFields,
	})
	if verdict.Blocked {
		return grounding.GroundResult{}, fmt.Errorf("Privat-Schutz aktiv: %s", verdict.Reason)
	}

	frame, err := e.capturer.CaptureActiveMonitor()
	if err != nil {
		return grounding.GroundResult{}, err
	}
	fmt.Printf("Capture: %dx%d @ %d DPI (%.1f ms)\n", frame.Bounds.Width(), frame.Bounds.Height(), frame.DPI, frame.CaptureMs)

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

func (e *Engine) setPendingConfirm(dec router.Decision, hwnd uintptr) {
	e.confirmMu.Lock()
	defer e.confirmMu.Unlock()
	e.pending = &pendingConfirm{
		decision:  dec,
		hwnd:      hwnd,
		expiresAt: time.Now().Add(5 * time.Second),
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
