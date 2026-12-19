package dictation

import (
	"strings"
	"testing"
)

func TestRetargetKeepsText(t *testing.T) {
	var s Session
	s.Start("Claude")
	s.Feed("Wichtiger Text")
	s.Sync()
	if !s.Retarget("Codex") || s.Target() != "Codex" {
		t.Fatal("K-12 Umleitung muss gehen")
	}
	appendText, del := s.Sync()
	if appendText != "Wichtiger Text" || del != 0 {
		t.Fatalf("voller Text ans neue Ziel, got %q del=%d", appendText, del)
	}
}

func TestSuspendResumeNoGap(t *testing.T) {
	var s Session
	s.Start("Claude")
	s.Feed("Erster Teil")
	s.Suspend()
	evs := s.Feed("wie spät ist es")
	if evs[0].Kind != Ignored {
		t.Fatalf("D-10: Frage ist kein Diktat, got %v", evs)
	}
	s.Resume()
	s.Feed("zweiter Teil")
	if s.Text() != "Erster Teil Zweiter Teil" {
		t.Fatalf("nahtlos fortsetzen, got %q", s.Text())
	}
}

func TestReplaceOnce(t *testing.T) {
	var s Session
	s.Start("Claude")
	s.Feed("Der Termin ist am Dienstag und der Termin bleibt")
	s.Sync()
	r := s.ReplaceOnce("Termin", "Besprechung")
	if r.Done || r.Found != 2 || r.Ask == "" {
		t.Fatalf("D-09 mehrdeutig = Rückfrage, got %+v", r)
	}
	r = s.ReplaceOnce("Dienstag", "Mittwoch")
	if !r.Done {
		t.Fatalf("eindeutig ersetzen, got %+v", r)
	}
	appendText, del := s.Sync()
	if !strings.Contains(appendText, "Mittwoch") || del == 0 {
		t.Fatalf("Sync ersetzt Feld komplett, got %q del=%d", appendText, del)
	}
}

func TestFormatNumbersDE(t *testing.T) {
	cases := map[string]string{
		"2.500 Euro, zahlbar in vierzehn Tagen": "2.500 Euro, zahlbar in 14 Tagen",
		"Das kostet 2.5 Euro":                   "Das kostet 2,5 Euro",
		"zwei Herzen schlagen":                  "zwei Herzen schlagen",
		"fünf Prozent mehr":                     "5 Prozent mehr",
	}
	for in, want := range cases {
		if got := FormatNumbersDE(in); got != want {
			t.Fatalf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestCapitalizeUmlaut(t *testing.T) {
	if got := FormatText("änderung ist nötig"); !strings.HasPrefix(got, "Änderung") {
		t.Fatalf("Satzanfang mit Umlaut groß, got %q", got)
	}
}
