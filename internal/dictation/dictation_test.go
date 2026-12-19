package dictation

import "testing"

func kinds(evs []Event) []EventKind {
	out := make([]EventKind, len(evs))
	for i, e := range evs {
		out[i] = e.Kind
	}
	return out
}

// T-05 (Kern): Langes Diktat mit Befehlswörtern im Text. Kein einziges
// Wort darf als Befehl wirken; alles landet als Text im Entwurf.
func TestCommandWordsInsideTextStayText(t *testing.T) {
	var s Session
	s.Start("Claude")
	evs := s.Feed("Bitte öffne die Datei und drücke Enter, dann lösche die alte Version und sende alles ab")
	if len(evs) != 1 || evs[0].Kind != TextAdded {
		t.Fatalf("Events = %v, want [text]", kinds(evs))
	}
	if !s.Active() {
		t.Fatal("Sitzung darf durch Text nicht enden")
	}
	want := "Bitte öffne die Datei und drücke Enter, dann lösche die alte Version und sende alles ab"
	if s.Text() != want {
		t.Fatalf("Text = %q, want %q", s.Text(), want)
	}
}

// D-05: „Enter.“ als eigenständiges Segment ist genau ein Enter.
func TestStandaloneEnter(t *testing.T) {
	var s Session
	s.Start("Codex")
	s.Feed("Prüfe den Build")
	evs := s.Feed("Enter.")
	if len(evs) != 1 || evs[0].Kind != EnterRequested {
		t.Fatalf("Events = %v, want [enter]", kinds(evs))
	}
	if s.Text() != "Prüfe den Build" {
		t.Fatalf("Text verändert: %q", s.Text())
	}
}

// T-06: „Stopp. Den letzten Satz streichen.“ — Sitzung endet und der
// letzte Satz fällt weg, der Rest bleibt.
func TestStopAndRemoveLastSentence(t *testing.T) {
	var s Session
	s.Start("Claude")
	s.Feed("Erster Satz bleibt stehen.")
	s.Feed("Zweiter Satz ist falsch.")
	evs := s.Feed("Stopp. Den letzten Satz streichen.")
	got := kinds(evs)
	if len(got) != 2 || got[0] != Ended || got[1] != LastSentenceRemoved {
		t.Fatalf("Events = %v, want [ended last_sentence_removed]", got)
	}
	if s.Active() {
		t.Fatal("Sitzung muss nach Stopp inaktiv sein")
	}
	if s.Text() != "Erster Satz bleibt stehen." {
		t.Fatalf("Text = %q", s.Text())
	}
}

// T-07: Verwerfen wirkt sofort, ohne Rückfrage, Text ist leer.
func TestDiscardImmediately(t *testing.T) {
	var s Session
	s.Start("Claude")
	s.Feed("Alles nur ein Entwurf")
	evs := s.Feed("Abbruch, alles verwerfen.")
	if len(evs) != 1 || evs[0].Kind != Discarded {
		t.Fatalf("Events = %v, want [discarded]", kinds(evs))
	}
	if s.Text() != "" || s.Active() {
		t.Fatalf("nach Verwerfen: Text=%q aktiv=%v", s.Text(), s.Active())
	}
}

// D-04: Diktat-Ende ohne Enter — Entwurf bleibt, nichts wird gesendet.
func TestEndKeepsDraftNoSend(t *testing.T) {
	var s Session
	s.Start("Chatbox")
	s.Feed("Hallo zusammen, der Termin steht")
	evs := s.Feed("Fertig.")
	if len(evs) != 1 || evs[0].Kind != Ended {
		t.Fatalf("Events = %v, want [ended]", kinds(evs))
	}
	if s.Text() == "" {
		t.Fatal("Entwurf darf beim Beenden nicht verloren gehen")
	}
}

// Senden ist nur ein Wunsch an die Engine, nie eine Diktat-Aktion.
func TestSendIsOnlyRequested(t *testing.T) {
	var s Session
	s.Start("Chatbox")
	s.Feed("Nachricht an das Team")
	evs := s.Feed("Senden.")
	if len(evs) != 1 || evs[0].Kind != SendRequested {
		t.Fatalf("Events = %v, want [send_requested]", kinds(evs))
	}
	if !s.Active() {
		t.Fatal("Senden-Wunsch darf die Sitzung nicht selbst beenden")
	}
}

// D-02: Satzzeichen-Befehle werden Formatierung, keine Wörter.
// „Treffpunkt“ bleibt ein Wort.
func TestPunctuationFormatting(t *testing.T) {
	got := FormatText("Das ist wichtig Punkt Neue Zeile Der Treffpunkt bleibt Komma klar Fragezeichen")
	want := "Das ist wichtig.\nDer Treffpunkt bleibt, klar?"
	if got != want {
		t.Fatalf("FormatText = %q, want %q", got, want)
	}
}

// D-03: Selbstkorrektur ersetzt das letzte Wort vor dem Marker,
// Füllwort verschwindet.
func TestSelfCorrection(t *testing.T) {
	got := FormatText("Wir treffen uns am Dienstag, äh, nein, ich meine Mittwoch um zehn")
	want := "Wir treffen uns am Mittwoch um zehn"
	if got != want {
		t.Fatalf("FormatText = %q, want %q", got, want)
	}
}

// Ohne Korrektur-Signal bleibt „ich meine“ normaler Text.
func TestIchMeineWithoutSignalStays(t *testing.T) {
	in := "Ich meine das ernst"
	if got := FormatText(in); got != in {
		t.Fatalf("FormatText = %q, want %q", got, in)
	}
}

// Füllwörter werden nicht mitgeschrieben (D-01/D-03).
func TestFillersRemoved(t *testing.T) {
	got := FormatText("Das ist äh sehr wichtig")
	if got != "Das ist sehr wichtig" {
		t.Fatalf("FormatText = %q", got)
	}
}

// Gemischtes Segment: Steuerphrase plus Text ist Text (Sicherheit).
func TestMixedSegmentIsText(t *testing.T) {
	var s Session
	s.Start("Claude")
	evs := s.Feed("Stopp, das ist nur ein Satz über das Anhalten")
	if len(evs) != 1 || evs[0].Kind != TextAdded {
		t.Fatalf("Events = %v, want [text]", kinds(evs))
	}
	if !s.Active() {
		t.Fatal("Gemischtes Segment darf die Sitzung nicht beenden")
	}
}

// Inaktive Sitzung ignoriert alles.
func TestInactiveIgnored(t *testing.T) {
	var s Session
	if evs := s.Feed("Hallo"); len(evs) != 1 || evs[0].Kind != Ignored {
		t.Fatalf("Events = %v, want [ignored]", kinds(evs))
	}
}

// „Letzten Satz streichen“ allein entfernt nur den letzten Satz.
func TestRemoveLastSentenceOnly(t *testing.T) {
	var s Session
	s.Start("Claude")
	s.Feed("Satz eins. Satz zwei. Satz drei.")
	s.Feed("Letzten Satz streichen.")
	if s.Text() != "Satz eins. Satz zwei." {
		t.Fatalf("Text = %q", s.Text())
	}
	if !s.Active() {
		t.Fatal("Streichen allein darf die Sitzung nicht beenden")
	}
}

func TestParseStart(t *testing.T) {
	cases := []struct {
		in, target, rest string
		ok               bool
	}{
		{"Diktat an Claude: Prüfe den Build", "Claude", "Prüfe den Build", true},
		{"Diktat an Codex", "Codex", "", true},
		{"Diktat: Hallo Welt", "aktuelles Feld", "Hallo Welt", true},
		{"Das Diktat ist fertig", "", "", false},
		{"Diktiere einen Brief", "", "", false},
		{"Öffne das Terminal", "", "", false},
	}
	for _, c := range cases {
		target, rest, ok := ParseStart(c.in)
		if target != c.target || rest != c.rest || ok != c.ok {
			t.Errorf("ParseStart(%q) = (%q,%q,%v), want (%q,%q,%v)", c.in, target, rest, ok, c.target, c.rest, c.ok)
		}
	}
}

// Sync liefert Anhänge- und Lösch-Differenzen in Runen.
func TestSyncDeltas(t *testing.T) {
	var s Session
	s.Start("Claude")
	s.Feed("Erster Satz.")
	app, del := s.Sync()
	if app != "Erster Satz." || del != 0 {
		t.Fatalf("Sync1 = (%q,%d)", app, del)
	}
	s.Feed("Zweiter Satz.")
	app, del = s.Sync()
	if app != " Zweiter Satz." || del != 0 {
		t.Fatalf("Sync2 = (%q,%d)", app, del)
	}
	s.Feed("Letzten Satz streichen.")
	app, del = s.Sync()
	if app != "" || del != len([]rune(" Zweiter Satz.")) {
		t.Fatalf("Sync3 = (%q,%d), want Löschung des zweiten Satzes", app, del)
	}
	s.Feed("Abbruch, alles verwerfen.")
	app, del = s.Sync()
	if app != "" || del != len([]rune("Erster Satz.")) {
		t.Fatalf("Sync4 = (%q,%d), want Löschung des Rests", app, del)
	}
}

// „Neue Zeile“ als eigenes Segment ist Formatierung im Entwurf.
func TestStandaloneNewLine(t *testing.T) {
	var s Session
	s.Start("Claude")
	s.Feed("Erste Zeile")
	s.Feed("Neue Zeile.")
	s.Feed("Zweite Zeile")
	if s.Text() != "Erste Zeile\nZweite Zeile" {
		t.Fatalf("Text = %q", s.Text())
	}
}
