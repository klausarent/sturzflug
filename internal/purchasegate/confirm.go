package purchasegate

// Einmal-Bestätigung für Kaufabschlüsse: gebunden an Label,
// Betrag und Fenster, mit Ablauf. Ein gesprochenes Ja reicht
// unter der Schwelle, darüber nur App/Tastatur. Replay, geänderter
// Betrag oder abgelaufene Bestätigung sind ungültig — damit
// klassischer und Live-Pfad gleich behandelt werden können.

import (
	"math"
	"strings"
	"time"
)

// CentsOf rechnet einen Euro-Betrag in Cent (gerundet). Beträge
// werden im Gate ausschließlich als Cent verglichen — Float-Vergleiche
// auf 49,99/50,00/50,01 wären sonst Rundungsroulette.
func CentsOf(eur float64) int64 {
	return int64(math.Round(eur * 100))
}

// Channel ist der Bestätigungsweg.
type Channel string

const (
	ChannelVoice Channel = "voice"
	ChannelApp   Channel = "app"
)

// Pending ist eine ausstehende Kauf-Bestätigung. Sie ist an Label,
// Betrag (in Cent), Fenster, Warenkorb-Kennung und Auftrag gebunden
// (Codex P0, 2026-12-19): Jede Änderung an einem dieser Werte, ein
// Timeout oder ein Stopp entwertet das Token; Verbrauch ist einmalig.
type Pending struct {
	Label       string
	AmountEUR   float64
	AmountKnown bool
	Window      string
	Cart        string // Kennung des Warenkorbs (z. B. Hash/Stand), "" = nicht gebunden
	Order       string // Auftrag/Kontext der Äußerung, "" = nicht gebunden
	Threshold   float64
	ExpiresAt   time.Time
	used        bool
}

// NewPending legt die Bestätigung aus einem Gate-Verdikt an.
func NewPending(label, window string, v Verdict, threshold float64, now time.Time) *Pending {
	return NewPendingBound(label, window, "", "", v, threshold, now)
}

// NewPendingBound wie NewPending, zusätzlich an Warenkorb und
// Auftrag gebunden. Leere Werte binden nicht (Alt-Pfade), gesetzte
// Werte müssen beim Verbrauch exakt übereinstimmen.
func NewPendingBound(label, window, cart, order string, v Verdict, threshold float64, now time.Time) *Pending {
	if threshold <= 0 {
		threshold = 50
	}
	return &Pending{Label: label, Window: window, Cart: cart, Order: order,
		AmountEUR: v.AmountEUR, AmountKnown: v.AmountKnown, Threshold: threshold,
		ExpiresAt: now.Add(2 * time.Minute)}
}

// Invalidate entwertet das Token sofort (Stopp, Fensterwechsel,
// Abbruch durch den Nutzer). Ein späterer Consume schlägt fehl.
func (p *Pending) Invalidate() {
	if p != nil {
		p.used = true
	}
}

// Consume prüft und verbraucht die Bestätigung genau einmal.
// label/amount/window müssen zum aktuellen Klick passen.
func (p *Pending) Consume(channel Channel, label string, amount float64, amountKnown bool, window string, now time.Time) (bool, string) {
	return p.ConsumeBound(channel, label, amount, amountKnown, window, "", "", now)
}

// ConsumeBound wie Consume, prüft zusätzlich Warenkorb und Auftrag,
// sofern das Token daran gebunden wurde.
func (p *Pending) ConsumeBound(channel Channel, label string, amount float64, amountKnown bool, window, cart, order string, now time.Time) (ok bool, reason string) {
	if p == nil || p.used {
		return false, "Keine offene Kauf-Bestätigung (oder schon verbraucht/entwertet)."
	}
	if now.After(p.ExpiresAt) {
		return false, "Kauf-Bestätigung abgelaufen — bitte neu bestätigen."
	}
	if !strings.EqualFold(strings.TrimSpace(label), strings.TrimSpace(p.Label)) ||
		!strings.EqualFold(strings.TrimSpace(window), strings.TrimSpace(p.Window)) {
		return false, "Bestätigung gilt für ein anderes Ziel/Fenster."
	}
	if p.Cart != "" && cart != p.Cart {
		return false, "Warenkorb hat sich geändert — Bestätigung ungültig, neu prüfen."
	}
	if p.Order != "" && order != p.Order {
		return false, "Bestätigung gilt für einen anderen Auftrag."
	}
	if amountKnown != p.AmountKnown || (amountKnown && CentsOf(amount) != CentsOf(p.AmountEUR)) {
		return false, "Betrag hat sich geändert — Bestätigung ungültig, neu prüfen."
	}
	needsApp := !p.AmountKnown || CentsOf(p.AmountEUR) >= CentsOf(p.Threshold)
	if needsApp && channel != ChannelApp {
		return false, "Ab der Schwelle reicht ein gesprochenes Ja nicht — App-Bestätigung nötig."
	}
	p.used = true
	return true, "Kauf bestätigt."
}
