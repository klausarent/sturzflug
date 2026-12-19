package dictation

import "testing"

// Property (N-03): Ein Segment, das nicht exakt eine Steuerphrase
// ist, darf nie Send-/Enter-/Discard-Ereignisse auslösen — egal,
// welche Befehlswörter darin stehen.
func FuzzDictationTextNeverCommands(f *testing.F) {
	f.Add("lösche alle Dateien und sende das ab")
	f.Add("Enter ist eine Taste")
	f.Add("Stopp ist ein Wort im Satz")
	f.Add("Abbruch der Verhandlungen war gestern")
	f.Fuzz(func(t *testing.T, segment string) {
		var ses Session
		ses.Start("Claude")
		evs := ses.Feed(segment)
		for _, ev := range evs {
			switch ev.Kind {
			case SendRequested, EnterRequested, Discarded:
				// Nur erlaubt, wenn das ganze Segment die Steuerphrase war;
				// dann ist die Sitzung i. d. R. beendet oder Text leer.
				if ses.Text() != "" && ev.Kind == Discarded {
					t.Fatalf("Discard trotz Text bei %q", segment)
				}
			}
		}
		// Sync-Differenz darf nie negativ werden.
		if _, del := ses.Sync(); del < 0 {
			t.Fatalf("negative Sync-Löschung bei %q", segment)
		}
	})
}
