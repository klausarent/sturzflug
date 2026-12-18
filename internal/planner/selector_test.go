package planner

import "testing"

func TestCheckEvidenceVeto(t *testing.T) {
	cases := []struct {
		text      string
		rawChoice string
		browser   bool
		want      string
	}{
		{"Mach eine zusätzliche Registerkarte auf", "A", true, "A"},
		{"Mach eine zusätzliche Registerkarte auf", "A", false, "X"}, // not in browser!
		{"Bitte zurück zur Seite davor", "B", true, "B"},
		{"Spring im Verlauf wieder vorwärts", "C", true, "C"},
		{"Die Webseite bitte einmal neu laden", "D", true, "D"},
		{"Schieb die Seite etwas weiter runter", "E", true, "E"},
		{"Einmal bis nach ganz oben scrollen bitte", "F", true, "F"},
		{"Fokussiere die URL-Leiste", "G", true, "G"},
		{"Ruf die Textsuche im Dokument auf", "H", true, "H"},
		{"Öffne noch mal das Outlook-Fenster", "I", false, "I"},
		{"Zurück zum Outlook-Fenster bitte", "I", false, "I"},
		{"Ich möchte jetzt zu Excel rüber", "J", false, "J"},
		{"Hol Excel wieder nach vorn", "J", false, "J"},
		{"Rüber zum Chrome-Fenster", "K", false, "K"},
		{"Zu Excel wechseln bitte", "J", false, "J"},
		{"Kannst du bitte zu Chrome gehen?", "K", false, "K"},
		{"Den geschlossenen Tab bitte wiederherstellen", "L", true, "L"},
		// Unsuitable utterances MUST be vetoed to X even if the LLM hallucinates a letter!
		{"Ist Excel eigentlich schon offen?", "J", true, "X"},
		{"Nicht nach unten scrollen", "E", true, "X"},
		{"Bitte doch keinen weiteren Tab", "A", true, "X"},
		{"Sag mir die aktuelle Webadresse", "G", true, "X"},
		{"Drucke die Seite aus", "D", true, "X"},
		{"Ich brauche Hilfe mit dem Outlook-Fenster", "I", true, "X"},
		{"Such auf YouTube nach Gitarren", "H", true, "X"},
		{"Das war ein neuer Tab", "A", true, "X"},
		{"Wie wäre es mit Chrome?", "K", true, "X"},
		{"Ich bin mit Excel fertig", "J", true, "X"},
		{"Speichere die Seite unten im Ordner", "E", true, "X"},
		{"Erklär mir die Adresszeile", "G", true, "X"},
		{"Nicht den Tab wiederherstellen", "L", true, "X"},
		{"Schreibe bitte zurück an den Kunden", "B", true, "X"},
	}

	for _, tc := range cases {
		got := CheckEvidence(tc.text, tc.rawChoice, tc.browser)
		if got != tc.want {
			t.Errorf("CheckEvidence(%q, %q, browser=%v) = %q, want %q",
				tc.text, tc.rawChoice, tc.browser, got, tc.want)
		}
	}
}
