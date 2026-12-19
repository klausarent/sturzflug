package purchasegate

import (
	"testing"
	"time"
)

func TestThresholdBoundaryAndUnknown(t *testing.T) {
	// Konzept: AB der Schwelle App-Bestätigung (50,00 € inklusive).
	v := Judge("Jetzt kaufen", "Gesamt 50,00 €", 50)
	if !v.NeedsAppOK {
		t.Fatalf("genau 50 € braucht App-OK, got %+v", v)
	}
	v = Judge("Jetzt kaufen", "Gesamt 49,99 €", 50)
	if v.NeedsAppOK || v.Allowed {
		t.Fatalf("unter Schwelle Bestätigung, aber kein App-OK, got %+v", v)
	}
	v = Judge("Jetzt kaufen", "kein Preis sichtbar", 50)
	if !v.NeedsAppOK {
		t.Fatalf("unbekannter Betrag = App-OK, got %+v", v)
	}
	v = Judge("Jetzt kaufen", "Gesamt 10,00 €", 0)
	if v.Allowed {
		t.Fatal("Schwelle 0 darf das Gate nicht abschalten")
	}
}

// Grenzwerte an der Schwelle: 49,99 € Sprach-Bestätigung ok,
// 50,00 € und 50,01 € nur App. Vergleich erfolgt in Cent.
func TestThresholdCentsBoundary(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.Local)
	for _, c := range []struct {
		amount   float64
		needsApp bool
	}{
		{49.99, false},
		{50.00, true},
		{50.01, true},
	} {
		v := Judge("Jetzt kaufen", "Gesamt", 50)
		v.AmountEUR, v.AmountKnown = c.amount, true
		p := NewPending("Jetzt kaufen", "Chrome", v, 50, now)
		okVoice, _ := p.Consume(ChannelVoice, "Jetzt kaufen", c.amount, true, "Chrome", now)
		if c.needsApp && okVoice {
			t.Errorf("%.2f €: Sprach-Ja darf ab Schwelle nicht reichen", c.amount)
		}
		if !c.needsApp && !okVoice {
			t.Errorf("%.2f €: Sprach-Ja unter Schwelle muss gelten", c.amount)
		}
		if CentsOf(c.amount) != int64(c.amount*100+0.5) {
			t.Errorf("CentsOf(%.2f) falsch", c.amount)
		}
	}
}

// Codex P0: Token ist an Warenkorb und Auftrag gebunden; Änderung,
// Timeout oder Invalidate (Stopp) entwertet es.
func TestPendingBoundCartOrderAndInvalidate(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.Local)
	v := Judge("Jetzt kaufen", "Gesamt 129,99 €", 50)
	p := NewPendingBound("Jetzt kaufen", "Chrome", "cart-7", "task-3", v, 50, now)
	if ok, _ := p.ConsumeBound(ChannelApp, "Jetzt kaufen", 129.99, true, "Chrome", "cart-8", "task-3", now); ok {
		t.Fatal("geänderter Warenkorb muss das Token entwerten")
	}
	if ok, _ := p.ConsumeBound(ChannelApp, "Jetzt kaufen", 129.99, true, "Chrome", "cart-7", "task-9", now); ok {
		t.Fatal("anderer Auftrag muss das Token entwerten")
	}
	if ok, _ := p.ConsumeBound(ChannelApp, "Jetzt kaufen", 129.99, true, "Chrome", "cart-7", "task-3", now); !ok {
		t.Fatal("unveränderte Bindung muss gelten")
	}
	p2 := NewPendingBound("Jetzt kaufen", "Chrome", "cart-7", "task-3", v, 50, now)
	p2.Invalidate() // z. B. Stopp durch den Nutzer
	if ok, _ := p2.ConsumeBound(ChannelApp, "Jetzt kaufen", 129.99, true, "Chrome", "cart-7", "task-3", now); ok {
		t.Fatal("nach Stopp/Invalidate darf das Token nicht mehr gelten")
	}
}

func TestPendingConsumeOnce(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.Local)
	v := Judge("Jetzt kaufen", "Gesamt 129,99 €", 50)
	p := NewPending("Jetzt kaufen", "Chrome", v, 50, now)
	if ok, _ := p.Consume(ChannelVoice, "Jetzt kaufen", 129.99, true, "Chrome", now); ok {
		t.Fatal("Sprach-Ja über Schwelle reicht nicht")
	}
	if ok, reason := p.Consume(ChannelApp, "Jetzt kaufen", 139.99, true, "Chrome", now); ok || reason == "" {
		t.Fatal("geänderter Betrag macht Bestätigung ungültig")
	}
	if ok, _ := p.Consume(ChannelApp, "Jetzt kaufen", 129.99, true, "Chrome", now); !ok {
		t.Fatal("App-Bestätigung mit gleichem Betrag muss gelten")
	}
	if ok, _ := p.Consume(ChannelApp, "Jetzt kaufen", 129.99, true, "Chrome", now); ok {
		t.Fatal("Replay verboten")
	}
	p2 := NewPending("Jetzt kaufen", "Chrome", v, 50, now)
	if ok, _ := p2.Consume(ChannelApp, "Jetzt kaufen", 129.99, true, "Chrome", now.Add(3*time.Minute)); ok {
		t.Fatal("abgelaufene Bestätigung ungültig")
	}
}
