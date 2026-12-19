//go:build windows

package engine

// Engine-Anbindung für chromeprofile (C-01/C-02/N-01) und clipshot
// (K-02/K-03/K-04). Beide Flüsse sind deterministisch gegatet:
//   - Chrome-Profil: nur exakte Zuordnung startet Chrome mit
//     --profile-directory; alles andere ist eine Rückfrage ohne Aktion.
//   - Screenshot-Einfügen: nur eigener frischer Screenshot (Ledger)
//     oder frisch erzeugter; Einfügen ist der letzte Schritt, es gibt
//     keinen Sende-/Enter-Schritt in diesem Pfad.
//   - Dry-Run führt nichts aus, meldet nur den Plan.
//
// Ehrliche Grenzen (nachts nicht runtime-verifiziert):
//   - win32.SetClipboardImage/ClipboardImageHash sind cross-kompiliert,
//     erster echter Lauf mit Klaus (3×-Regel des Testkatalogs).
//   - Das aktuell aktive Chrome-Profil eines Fensters ist von außen
//     nicht zuverlässig ablesbar; die N-01-Konfliktprüfung greift
//     deshalb über die exakte Zuordnung beim Start, nicht über eine
//     nachträgliche Fenster-Prüfung.

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/klausarent/sturzflug/internal/chromeprofile"
	"github.com/klausarent/sturzflug/internal/clipshot"
	"github.com/klausarent/sturzflug/internal/config"
	"github.com/klausarent/sturzflug/internal/win32"
)

// handleNightFlowTurn verbraucht Äußerungen der beiden Flüsse.
// true = verbraucht (auch bei Rückfrage — dann wurde bewusst nichts
// ausgeführt und der Router darf nicht doch noch etwas tun).
func (e *Engine) handleNightFlowTurn(ctx context.Context, turnID uint64, sentence string) bool {
	if req, ok := chromeprofile.ParseRequest(sentence); ok {
		return e.handleChromeProfileTurn(req)
	}
	if req, ok := clipshot.ParseRequest(sentence); ok {
		return e.handleClipshotTurn(ctx, turnID, req)
	}
	return false
}

func (e *Engine) chromeStore() *chromeprofile.Store {
	e.nightMu.Lock()
	defer e.nightMu.Unlock()
	if e.chromeProfiles != nil {
		return e.chromeProfiles
	}
	path := filepath.Join(filepath.Dir(config.DefaultConfigPath()), "chrome-profiles.json")
	store, err := chromeprofile.Load(path)
	if err != nil {
		fmt.Printf("[PROFIL] Zuordnungen nicht lesbar (%v) — starte leer, nichts wird geraten.\n", err)
		store = &chromeprofile.Store{}
	}
	e.chromeProfiles = store
	return store
}

func (e *Engine) handleChromeProfileTurn(req chromeprofile.Request) bool {
	store := e.chromeStore()
	// Nicht-explizite Anfragen („öffne X in Chrome“) nur verbrauchen,
	// wenn die Zuordnung exakt ist; sonst gehört die Äußerung dem Router.
	if !req.Explicit && store.Resolve(req.Project).Resolution != chromeprofile.Exact {
		return false
	}
	action := store.Plan(req)
	if !action.Launch {
		fmt.Printf("[PROFIL] Rückfrage: %s\n", action.Question)
		e.overlay.SetStatus(win32.StateWorking, "RÜCKFRAGE PROFIL")
		return true
	}
	// Gelernte Zuordnung persistieren (Plan kann gelernt haben).
	if err := store.Save(); err != nil {
		fmt.Printf("[PROFIL] Zuordnung nicht speicherbar: %v\n", err)
	}
	if e.dryRun.Load() {
		fmt.Printf("[PROFIL] DRY-RUN: Chrome %v (Projekt %s, Profil %s)\n",
			action.Args, action.Mapping.Project, action.Mapping.Profile.Label)
		return true
	}
	if err := win32.OpenChromeProfile(action.Args); err != nil {
		fmt.Printf("[PROFIL] Chrome-Start fehlgeschlagen: %v\n", err)
		e.overlay.SetStatus(win32.StateError, "PROFIL FEHLER")
		return true
	}
	fmt.Printf("[PROFIL] %s im Profil %s geöffnet.\n", action.Mapping.Project, action.Mapping.Profile.Label)
	e.journal.Record("Chrome-Profil: "+action.Mapping.Project+" ("+action.Mapping.Profile.Label+")", false)
	return true
}

func (e *Engine) clipLedger() *clipshot.Ledger {
	e.nightMu.Lock()
	defer e.nightMu.Unlock()
	if e.clipShots == nil {
		e.clipShots = &clipshot.Ledger{}
	}
	return e.clipShots
}

func (e *Engine) handleClipshotTurn(ctx context.Context, turnID uint64, req clipshot.Request) bool {
	ledger := e.clipLedger()
	if req.Kind == clipshot.Describe {
		// K-04: beschreiben, nichts einfügen. Herkunft ehrlich melden;
		// die eigentliche Bildbeschreibung macht der Live-/Planer-Pfad.
		fmt.Printf("[SCREENSHOT] %s\n", ledger.DescribeNote(time.Now(), win32.ClipboardImageHash()))
		return true
	}
	decision := ledger.DecidePasteRequest(req, time.Now(), win32.ClipboardImageHash())
	if !decision.Allowed {
		fmt.Printf("[SCREENSHOT] Rückfrage: %s\n", decision.Question)
		e.overlay.SetStatus(win32.StateWorking, "RÜCKFRAGE SCREENSHOT")
		return true
	}
	if e.dryRun.Load() {
		fmt.Printf("[SCREENSHOT] DRY-RUN: Plan %v (%s)\n", decision.Plan.Steps(), decision.Note)
		return true
	}
	if e.isStale(turnID) || ctx.Err() != nil {
		return true
	}
	if req.Kind == clipshot.ScreenshotAndPaste {
		fg, _ := win32.ForegroundSnapshot()
		frame, err := e.capturer.LatestFrameForWindow(fg.HWND, 900*time.Millisecond)
		if err != nil || frame == nil {
			fmt.Printf("[SCREENSHOT] Aufnahme fehlgeschlagen: %v — nichts eingefügt.\n", err)
			return true
		}
		hash, err := win32.SetClipboardImage(frame.Image)
		if err != nil {
			fmt.Printf("[SCREENSHOT] Zwischenablage fehlgeschlagen: %v — nichts eingefügt.\n", err)
			return true
		}
		ledger.Record(time.Now(), fg.ProcessName, fg.Title, hash)
	}
	// Ziel fokussieren, einfügen, optional Text tippen. Kein Enter,
	// kein Senden — das bleibt ein eigener Befehl (K-02/K-03).
	if _, err := win32.OpenOrFocusApp(req.Target); err != nil {
		fmt.Printf("[SCREENSHOT] Ziel %q nicht fokussierbar: %v — nichts eingefügt.\n", req.Target, err)
		return true
	}
	time.Sleep(250 * time.Millisecond)
	if e.isStale(turnID) || ctx.Err() != nil {
		fmt.Println("[SCREENSHOT] Abgebrochen vor dem Einfügen.")
		return true
	}
	if err := win32.PressHotkey([]string{"ctrl", "v"}); err != nil {
		fmt.Printf("[SCREENSHOT] Einfügen fehlgeschlagen: %v\n", err)
		return true
	}
	if req.Text != "" {
		time.Sleep(120 * time.Millisecond)
		if err := win32.TypeText(req.Text, func() bool { return ctx.Err() != nil || e.isStale(turnID) }); err != nil {
			fmt.Printf("[SCREENSHOT] Begleittext fehlgeschlagen: %v\n", err)
			return true
		}
	}
	fmt.Printf("[SCREENSHOT] Bild bei %s eingefügt, nicht gesendet. (%s)\n", req.Target, decision.Note)
	e.journal.Record("Screenshot eingefügt bei "+req.Target, false)
	return true
}
