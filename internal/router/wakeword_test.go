package router

import "testing"

func TestExtractWakeCommand(t *testing.T) {
	cases := []struct {
		in      string
		wantHit bool
		wantCmd string
	}{
		{"Luno, öffne Chrome.", true, "öffne Chrome."},
		{"L'uno Chrome bitte", true, "Chrome bitte"},
		{"L'uno öffne Chrome bitte sofort.", true, "öffne Chrome bitte sofort."},
		{"Luno klick auf die Chatbox", true, "klick auf die Chatbox"},
		{"Hey Luno, geh auf heise punkt de", true, "geh auf heise punkt de"},
		{"Hallo Luna, schreib Hallo Welt", true, "schreib Hallo Welt"},
		{"Luno!", true, ""},
		{"Luno", true, ""},
		{"Hallo zusammen, wie geht es?", false, ""},
		{"Öffne Chrome", false, ""},
		{"Ich sage später Luno vielleicht", false, ""},
	}
	for _, tc := range cases {
		got := ExtractWakeCommand(tc.in, "luno")
		if got.Triggered != tc.wantHit || got.Command != tc.wantCmd {
			t.Errorf("ExtractWakeCommand(%q) = (%v, %q), want (%v, %q)",
				tc.in, got.Triggered, got.Command, tc.wantHit, tc.wantCmd)
		}
	}
}
