package tabwatch

import (
	"testing"
	"time"
)

func TestWaitingNeedsStillnessAndPrompt(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.Local)
	working := TabState{Title: "Claude", Tail: "Baue gerade…", LastChange: now.Add(-5 * time.Second)}
	if DoneYet(working, now) {
		t.Fatal("laufende Ausgabe ist nicht fertig")
	}
	thinking := TabState{Title: "Claude", Tail: "Denke nach", LastChange: now.Add(-60 * time.Second)}
	if DoneYet(thinking, now) {
		t.Fatal("Denkpause ohne Prompt darf nicht als fertig melden (T-08)")
	}
	waiting := TabState{Title: "Claude", Tail: "Fertig. Soll ich committen?", LastChange: now.Add(-60 * time.Second)}
	if !DoneYet(waiting, now) {
		t.Fatal("Stillstand + Frage = wartet auf Klaus")
	}
	stale := TabState{Title: "Codex", Tail: "Ergebnis", LastChange: now.Add(-10 * time.Minute)}
	if !DoneYet(stale, now) {
		t.Fatal("sehr langer Stillstand meldet auch ohne Prompt")
	}
}

func TestWaitingTabsList(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.Local)
	tabs := []TabState{
		{Title: "Claude", Tail: "Soll ich weiter?", LastChange: now.Add(-time.Minute)},
		{Title: "Codex", Tail: "läuft", LastChange: now},
		{Title: "Gemini", Tail: ">", LastChange: now.Add(-time.Minute)},
	}
	w := WaitingTabs(tabs, now)
	if len(w) != 2 || w[0].Title != "Claude" || w[1].Title != "Gemini" {
		t.Fatalf("T-09/K-07 Liste falsch: %+v", w)
	}
}
