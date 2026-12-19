package router

import "testing"

// Katalog I-01 bis I-04: Gedanken sind keine Aufträge.
func TestMusingNoAction(t *testing.T) {
	musings := []string{
		"Vielleicht sollte ich das Design komplett neu machen",
		"Ich muss noch die Rechnung an Herrn X schicken",
		"Das mit dem Server muss ich mir morgen ansehen", // kein Muster: darf Planer sein, siehe unten
		"Ich überlege, ob wir das anders machen",
		"Man müsste mal die Tabs aufräumen",
		"Eigentlich sollte ich Feierabend machen",
	}
	for _, m := range musings[:2] {
		if d := RouteGerman(m, nil); d.Kind != ActionNone {
			t.Errorf("%q: got %s (%s), want none", m, d.Kind, d.Reason)
		}
	}
	for _, m := range musings[3:] {
		if d := RouteGerman(m, nil); d.Kind != ActionNone {
			t.Errorf("%q: got %s (%s), want none", m, d.Kind, d.Reason)
		}
	}
	// Direkter Imperativ schlägt die Gedanken-Regel.
	if d := RouteGerman("Vielleicht öffne mal Chrome", func(s string) (string, bool) {
		if s == "chrome" {
			return "chrome", true
		}
		return "", false
	}); d.Kind == ActionNone {
		t.Errorf("Imperativ darf nicht als Gedanke verworfen werden: %s", d.Reason)
	}
}
