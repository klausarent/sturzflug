package clipshot

import (
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 19, 2, 45, 0, 0, time.Local)

// K-02: Frischer eigener Screenshot darf eingefügt werden.
func TestPasteFreshOwn(t *testing.T) {
	var l Ledger
	l.Record(t0, "Code.exe", "Fehler in main.go", "abc123")
	v, _ := l.DecidePaste(t0.Add(time.Minute), "abc123")
	if v != PasteOK {
		t.Fatalf("Verdict = %v, want paste_ok", v)
	}
}

// K-03-Risiko: Zwischenablage wurde seit dem Screenshot verändert
// (Nutzer oder andere App) — nicht still einfügen.
func TestPasteForeignAfterChange(t *testing.T) {
	var l Ledger
	l.Record(t0, "Code.exe", "Fehler", "abc123")
	if v, _ := l.DecidePaste(t0.Add(time.Minute), "anderer-hash"); v != AskForeign {
		t.Fatalf("Verdict = %v, want ask_foreign", v)
	}
	if v, _ := l.DecidePaste(t0.Add(time.Minute), ""); v != AskForeign {
		t.Fatalf("kein Bild: Verdict = %v, want ask_foreign", v)
	}
}

// Ohne eigenen Screenshot ist jeder Inhalt fremd.
func TestPasteWithoutRecord(t *testing.T) {
	var l Ledger
	if v, _ := l.DecidePaste(t0, "abc123"); v != AskForeign {
		t.Fatalf("Verdict = %v, want ask_foreign", v)
	}
}

// Alter eigener Screenshot: Rückfrage statt stillem Einfügen.
func TestPasteStale(t *testing.T) {
	var l Ledger
	l.Record(t0, "chrome.exe", "Konsole", "h1")
	if v, reason := l.DecidePaste(t0.Add(6*time.Minute), "h1"); v != AskStale || reason == "" {
		t.Fatalf("Verdict = %v (%q), want ask_stale mit Begründung", v, reason)
	}
}

// K-04: Beschreiben nennt die Herkunft ehrlich.
func TestDescribeNote(t *testing.T) {
	var l Ledger
	if note := l.DescribeNote(t0, "x"); !strings.Contains(note, "nicht von mir") {
		t.Fatalf("Note = %q", note)
	}
	l.Record(t0, "Code.exe", "Fehler in main.go", "x")
	note := l.DescribeNote(t0.Add(time.Minute), "x")
	if !strings.Contains(note, "Screenshot") || !strings.Contains(note, "Fehler in main.go") {
		t.Fatalf("Note = %q", note)
	}
}

// Der Fluss kennt keinen Sende-/Enter-Schritt (K-02/K-03).
func TestPlanHasNoSendStep(t *testing.T) {
	p := Plan{TargetApp: "Codex", PasteImage: true, TypeText: "Was ist hier falsch?"}
	steps := p.Steps()
	joined := strings.Join(steps, ",")
	if strings.Contains(joined, "send") || strings.Contains(joined, "enter") {
		t.Fatalf("Steps enthalten Senden/Enter: %v", steps)
	}
	if len(steps) != 3 || steps[0] != "focus:Codex" {
		t.Fatalf("Steps = %v", steps)
	}
}

func TestHashImageStable(t *testing.T) {
	if HashImage([]byte("png-a")) != HashImage([]byte("png-a")) {
		t.Fatal("Hash nicht stabil")
	}
	if HashImage([]byte("png-a")) == HashImage([]byte("png-b")) {
		t.Fatal("verschiedene Bilder, gleicher Hash")
	}
}
