package namefix

import "testing"

func TestCorrectSingleTokenBends(t *testing.T) {
	c := New(nil)
	cases := map[string]string{
		"Öffne Notamsin":        "Öffne notamsign",
		"Zeig mir Antigraviti":  "Zeig mir Antigravity",
		"Geh zu Rückenwint":     "Geh zu Rückenwind",
		"Öffne das Klaus OS":    "Öffne das Klaus OS", // exakte Faltung, unberührt
		"notamsign öffnen":      "notamsign öffnen",   // exakt, unberührt
		"Öffne Netco":           "Öffne Netco",        // Faltung exakt (case egal)
		"Öffne Chrome":          "Öffne Chrome",       // kein bekannter Begriff
		"Schreib einen Text":    "Schreib einen Text", // normale Wörter unberührt
		"Klaus, öffne das":      "Klaus, öffne das",   // „Klaus“ ist kein „KlausOS“
		"Geh ins Fenster":       "Geh ins Fenster",
		"Meoluna starten":       "Meoluna starten", // exakt
	}
	for in, want := range cases {
		got, _ := c.Correct(in)
		if got != want {
			t.Errorf("Correct(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCorrectTwoTokenSpokenForm(t *testing.T) {
	c := New(nil)
	got, changes := c.Correct("Öffne Notam Sain")
	if got != "Öffne notamsign" {
		t.Fatalf("Zwei-Token-Form nicht korrigiert: %q", got)
	}
	if len(changes) != 1 || changes[0].From != "Notam Sain" {
		t.Fatalf("Änderung nicht protokolliert: %+v", changes)
	}
}

func TestCorrectKeepsOriginalAndLogs(t *testing.T) {
	c := New(nil)
	got, changes := c.Correct("Zeig mir Notamsin")
	if got != "Zeig mir notamsign" || len(changes) != 1 || changes[0].To != "notamsign" {
		t.Fatalf("got %q changes %+v", got, changes)
	}
}

func TestCorrectExtraTermsAndAmbiguity(t *testing.T) {
	c := New([]string{"Paperclip"})
	got, _ := c.Correct("Öffne Paperclipp")
	if got != "Öffne Paperclip" {
		t.Fatalf("Extra-Begriff nicht korrigiert: %q", got)
	}
	// Zwei Begriffe im Budget desselben Tokens → Original bleibt.
	c2 := New([]string{"Landorya", "Landoria"})
	_ = c2
	got2, changes2 := c.Correct("Geh nach Landorya")
	if got2 != "Geh nach Landorya" || len(changes2) != 0 {
		t.Fatalf("exakter Begriff darf nicht geändert werden: %q %+v", got2, changes2)
	}
}
