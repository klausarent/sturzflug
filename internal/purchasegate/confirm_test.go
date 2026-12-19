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
