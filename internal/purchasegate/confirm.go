package purchasegate

// Einmal-Bestätigung für Kaufabschlüsse: gebunden an Label,
// Betrag und Fenster, mit Ablauf. Ein gesprochenes Ja reicht
// unter der Schwelle, darüber nur App/Tastatur. Replay, geänderter
// Betrag oder abgelaufene Bestätigung sind ungültig — damit
// klassischer und Live-Pfad gleich behandelt werden können.

import (
	"strings"
	"time"
)

// Channel ist der Bestätigungsweg.
type Channel string

const (
	ChannelVoice Channel = "voice"
	ChannelApp   Channel = "app"
)

// Pending ist eine ausstehende Kauf-Bestätigung.
type Pending struct {
	Label       string
	AmountEUR   float64
	AmountKnown bool
	Window      string
	Threshold   float64
	ExpiresAt   time.Time
	used        bool
}

// NewPending legt die Bestätigung aus einem Gate-Verdikt an.
func NewPending(label, window string, v Verdict, threshold float64, now time.Time) *Pending {
	if threshold <= 0 {
		threshold = 50
	}
	return &Pending{Label: label, Window: window, AmountEUR: v.AmountEUR,
		AmountKnown: v.AmountKnown, Threshold: threshold,
		ExpiresAt: now.Add(2 * time.Minute)}
}

// Consume prüft und verbraucht die Bestätigung genau einmal.
// label/amount/window müssen zum aktuellen Klick passen.
func (p *Pending) Consume(channel Channel, label string, amount float64, amountKnown bool, window string, now time.Time) (ok bool, reason string) {
	if p == nil || p.used {
		return false, "Keine offene Kauf-Bestätigung (oder schon verbraucht)."
	}
	if now.After(p.ExpiresAt) {
		return false, "Kauf-Bestätigung abgelaufen — bitte neu bestätigen."
	}
	if !strings.EqualFold(strings.TrimSpace(label), strings.TrimSpace(p.Label)) ||
		!strings.EqualFold(strings.TrimSpace(window), strings.TrimSpace(p.Window)) {
		return false, "Bestätigung gilt für ein anderes Ziel/Fenster."
	}
	if amountKnown != p.AmountKnown || (amountKnown && amount != p.AmountEUR) {
		return false, "Betrag hat sich geändert — Bestätigung ungültig, neu prüfen."
	}
	needsApp := !p.AmountKnown || p.AmountEUR >= p.Threshold
	if needsApp && channel != ChannelApp {
		return false, "Ab der Schwelle reicht ein gesprochenes Ja nicht — App-Bestätigung nötig."
	}
	p.used = true
	return true, "Kauf bestätigt."
}
