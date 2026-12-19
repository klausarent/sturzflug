package resume

import (
	"strings"
	"testing"
	"time"

	"github.com/klausarent/sturzflug/internal/chromeprofile"
	"github.com/klausarent/sturzflug/internal/conversation"
	"github.com/klausarent/sturzflug/internal/intention"
)

func TestBuildStand(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.Local)
	turns := []conversation.Turn{
		{At: now.Add(-time.Hour), Scope: "netco", Action: "GSC geprüft", App: "chrome"},
		{At: now.Add(-time.Minute), Scope: "private", Action: "Property Rückenwind geprüft", App: "chrome"},
	}
	notes := &intention.Store{}
	notes.Add("Rechnung schicken", "morgen", now)
	profiles := &chromeprofile.Store{}
	profiles.Learn("notamsign", chromeprofile.Profile{Dir: "Profile 1", Label: "Arbeit"})
	st := Build(turns, &conversation.Goal{Text: "Property wechseln", Scope: "private", UpdatedAt: now},
		notes, profiles, "private", "notamsign", now)
	txt := st.Text(now)
	for _, want := range []string{"Rückenwind", "Rechnung", "Arbeit", "Offenes Ziel"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("Stand fehlt %q:\n%s", want, txt)
		}
	}
	if strings.Contains(txt, "GSC geprüft") {
		t.Fatalf("Scope-Isolation verletzt:\n%s", txt)
	}
	if st.AskBeforeUse {
		t.Fatal("frischer Stand darf fortgesetzt werden")
	}
}

func TestStaleStandAsks(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.Local)
	turns := []conversation.Turn{{At: now.Add(-time.Hour), Scope: "private", Action: "Excel geöffnet"}}
	st := Build(turns, nil, nil, nil, "private", "", now)
	if !st.Stale || !st.AskBeforeUse {
		t.Fatalf("alter Stand = erfragen statt fortsetzen, got %+v", st)
	}
}
