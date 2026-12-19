package engine

// Diktat-Modus der Engine (Katalog T-05 bis T-07, D-01 bis D-05).
//
// „Diktat an Claude“ startet eine dictation.Session. Solange sie
// aktiv ist, geht JEDE Äußerung in die Sitzung — nichts davon erreicht
// Router, Selector oder Planer. Die Sitzung entscheidet deterministisch
// (internal/dictation), was Text ist und was Steuerung ist; die Engine
// setzt nur die Feld-Synchronisation um: Anhängen über den normalen
// TypeText-Pfad, Rücklöschen über Backspace, Enter als eigenständiger
// Befehl über den Hotkey-Pfad.
//
// Senden ist bewusst NICHT Teil des Diktats: SendRequested wird nur
// vermerkt. Wer senden will, beendet das Diktat („Stopp“) und löst das
// Senden als normalen Befehl aus — dann greifen alle Bestätigungs-
// Gates der Decision-Lane wie sonst auch.

import (
	"context"
	"fmt"
	"time"

	"github.com/klausarent/sturzflug/internal/dictation"
	"github.com/klausarent/sturzflug/internal/router"
	"github.com/klausarent/sturzflug/internal/win32"
)

// handleDictationTurn verarbeitet eine Äußerung im Diktat-Modus oder
// erkennt einen Diktat-Start. true = Äußerung wurde verbraucht.
func (e *Engine) handleDictationTurn(ctx context.Context, turnID uint64, sentence string, tStart time.Time) bool {
	e.dictMu.Lock()
	defer e.dictMu.Unlock()

	if e.dictSes == nil || !e.dictSes.Active() {
		target, rest, ok := dictation.ParseStart(sentence)
		if !ok {
			return false
		}
		e.dictSes = &dictation.Session{}
		e.dictSes.Start(target)
		fmt.Printf("[DIKTAT] Sitzung gestartet (Ziel: %s)\n", target)
		e.overlay.SetStatus(win32.StateWorking, "DIKTAT")
		if rest != "" {
			e.applyDictationEvents(ctx, turnID, e.dictSes.Feed(rest), tStart)
		}
		return true
	}

	evs := e.dictSes.Feed(sentence)
	e.applyDictationEvents(ctx, turnID, evs, tStart)
	if !e.dictSes.Active() {
		fmt.Printf("[DIKTAT] Sitzung beendet. Entwurf (%d Zeichen) bleibt im Feld.\n", len([]rune(e.dictSes.Text())))
	}
	return true
}

// applyDictationEvents setzt Sitzungs-Ereignisse und die Feld-
// Synchronisation (Sync-Differenz) über die gegateten Eingabe-Pfade um.
func (e *Engine) applyDictationEvents(ctx context.Context, turnID uint64, evs []dictation.Event, tStart time.Time) {
	for _, ev := range evs {
		switch ev.Kind {
		case dictation.EnterRequested:
			_ = e.runSingleStep(ctx, turnID, "enter",
				router.Decision{Kind: router.ActionHotkey, Keys: []string{"enter"}, Reason: "Diktat: Enter-Befehl"}, tStart)
		case dictation.SendRequested:
			fmt.Println("[DIKTAT] Senden angefragt — wird nicht aus dem Diktat gesendet. Erst „Stopp“, dann Senden als Befehl auslösen.")
			e.overlay.SetStatus(win32.StateWorking, "DIKTAT: SENDEN OFFEN")
		case dictation.Discarded:
			fmt.Println("[DIKTAT] Entwurf verworfen.")
		case dictation.LastSentenceRemoved:
			fmt.Println("[DIKTAT] Letzter Satz gestrichen.")
		}
	}
	app, del := e.dictSes.Sync()
	for i := 0; i < del; i++ {
		if e.isStale(turnID) || ctx.Err() != nil {
			return
		}
		_ = e.runSingleStep(ctx, turnID, "backspace",
			router.Decision{Kind: router.ActionHotkey, Keys: []string{"backspace"}, Reason: "Diktat: Rücklöschen"}, tStart)
	}
	if app != "" {
		_ = e.runSingleStep(ctx, turnID, app,
			router.Decision{Kind: router.ActionTypeText, Text: app, Reason: "Diktat"}, tStart)
	}
}
