package clipshot

import (
	"strings"
	"testing"
	"time"
)

func TestParseRequest(t *testing.T) {
	req, ok := ParseRequest("Mach einen Screenshot und füge ihn bei Codex ein")
	if !ok || req.Kind != ScreenshotAndPaste || req.Target != "Codex" {
		t.Fatalf("K-02 falsch erkannt: %+v ok=%v", req, ok)
	}
	req, ok = ParseRequest("Füge das Bild bei Claude ein und schreib dazu: Was ist hier falsch?")
	if !ok || req.Kind != PasteExisting || req.Target != "Claude" || req.Text != "Was ist hier falsch?" {
		t.Fatalf("K-03 falsch erkannt: %+v ok=%v", req, ok)
	}
	req, ok = ParseRequest("Was ist auf dem Bild in meiner Zwischenablage?")
	if !ok || req.Kind != Describe {
		t.Fatalf("K-04 falsch erkannt: %+v ok=%v", req, ok)
	}
	if _, ok = ParseRequest("Öffne das Terminal"); ok {
		t.Fatal("fremde Äußerung darf nicht als Screenshot-Auftrag zählen")
	}
}

func TestDecidePasteRequestGates(t *testing.T) {
	now := time.Date(2026, 12, 19, 3, 0, 0, 0, time.Local)
	l := &Ledger{}

	// Fremdes Bild: Rückfrage, kein Einfügen.
	req, _ := ParseRequest("Füge das Bild bei Claude ein")
	d := l.DecidePasteRequest(req, now, "fremderhash")
	if d.Allowed || d.Question == "" {
		t.Fatalf("fremdes Bild muss Rückfrage sein: %+v", d)
	}

	// Eigener frischer Screenshot: erlaubt, Plan ohne Senden.
	l.Record(now.Add(-time.Minute), "chrome.exe", "Fehler", "abc123")
	d = l.DecidePasteRequest(req, now, "abc123")
	if !d.Allowed {
		t.Fatalf("eigener frischer Screenshot muss erlaubt sein: %+v", d)
	}
	for _, step := range d.Plan.Steps() {
		if strings.Contains(step, "send") || strings.Contains(step, "enter") {
			t.Fatalf("Plan darf nie Senden/Enter enthalten: %v", d.Plan.Steps())
		}
	}

	// Eigener alter Screenshot: Rückfrage.
	d = l.DecidePasteRequest(req, now.Add(10*time.Minute), "abc123")
	if d.Allowed || d.Verdict != AskStale {
		t.Fatalf("alter Screenshot muss AskStale sein: %+v", d)
	}

	// Neuer Screenshot: immer erlaubt.
	req2, _ := ParseRequest("Mach einen Screenshot und füge ihn bei Codex ein")
	if d = l.DecidePasteRequest(req2, now, ""); !d.Allowed {
		t.Fatalf("ScreenshotAndPaste muss erlaubt sein: %+v", d)
	}

	// Beschreiben fügt nie ein.
	req3, _ := ParseRequest("Was ist auf dem Bild in meiner Zwischenablage?")
	d = l.DecidePasteRequest(req3, now, "abc123")
	if d.Allowed || !strings.Contains(d.Note, "mein Screenshot") {
		t.Fatalf("Describe darf nie einfügen, Herkunft muss stimmen: %+v", d)
	}
}
