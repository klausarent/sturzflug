//go:build windows

package engine

import (
	"testing"

	"github.com/klausarent/sturzflug/internal/router"
	"github.com/klausarent/sturzflug/internal/speakergate"
)

// Codex P0 (2026-12-19): Das Gate-Ergebnis gehört zu genau einer
// Äußerung. Ein globales „letztes Gate“ konnte die Bewertung einer
// fremden Stimme auf den nächsten Befehl des Nutzers übertragen.
func TestTurnGateBindingPerUtterance(t *testing.T) {
	e := &Engine{}
	mark := speakergate.Assessment{Enrolled: true, Zone: speakergate.ZoneMark, Score: 0.22}
	pass := speakergate.Assessment{Enrolled: true, Zone: speakergate.ZonePass, Score: 0.91}
	e.setTurnGate(1, mark)
	e.setTurnGate(2, pass)

	risky := router.Decision{Destructive: true}
	if !e.speakerNeedsConfirm(risky, e.gateForTurn(1)) {
		t.Fatal("Turn 1 (Mark, riskant) muss Bestätigung verlangen")
	}
	if e.speakerNeedsConfirm(risky, e.gateForTurn(2)) {
		t.Fatal("Turn 2 (Pass) darf keine Sprecher-Bestätigung verlangen")
	}
	if e.speakerNeedsConfirm(risky, e.gateForTurn(99)) {
		t.Fatal("Turn ohne Gate-Eintrag (klassischer Pfad) darf keine Gate-Reibung erzeugen")
	}
	// Reihenfolge darf nichts ändern: Turn 2 nach Turn 1 lesen.
	if e.gateForTurn(1).Zone != speakergate.ZoneMark {
		t.Fatal("Turn 1 muss seine eigene Bewertung behalten")
	}
	e.clearTurnGate(1)
	if e.gateForTurn(1).Enrolled {
		t.Fatal("nach clearTurnGate darf keine Bewertung mehr anliegen")
	}
}

// Die Sprecher-kritische Bindung überlebt Entnahme + Rücklegen der
// Bestätigung unverändert (abgelehntes unsicheres „ja“).
func TestPendingConfirmRestoreKeepsSpeakerBinding(t *testing.T) {
	e := &Engine{}
	e.setPendingConfirm(router.Decision{Destructive: true}, "lösche die Datei", 42, true)
	p := e.takePendingConfirm()
	if p == nil || !p.speakerCritical {
		t.Fatal("Bestätigung muss als sprecher-kritisch markiert sein")
	}
	e.restorePendingConfirm(p)
	p2 := e.takePendingConfirm()
	if p2 == nil || !p2.speakerCritical || p2.hwnd != 42 {
		t.Fatalf("Restore muss Bindung und Fenster erhalten: %+v", p2)
	}
	if e.takePendingConfirm() != nil {
		t.Fatal("Bestätigung darf nur einmal entnommen werden")
	}
	e.setPendingConfirm(router.Decision{}, "x", 1, false)
	e.clearPendingConfirm()
	if e.takePendingConfirm() != nil {
		t.Fatal("nach clearPendingConfirm (Pause/Stopp) darf nichts mehr offen sein")
	}
}
