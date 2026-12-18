package conversation

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func testStore(t *testing.T, opts Options) *Store {
	t.Helper()
	if opts.Now == nil {
		base := time.Date(2026, 12, 18, 19, 0, 0, 0, time.Local)
		opts.Now = func() time.Time { return base }
	}
	opts.Enabled = true
	s, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRecordPersistReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "conversation.json")
	s := testStore(t, Options{Path: path})
	s.Record(Turn{Utterance: "Öffne Outlook", Action: "App geöffnet", App: "Outlook", Target: "Outlook"})
	s.SetGoal(Goal{Text: "Minesweeper gewinnen", Completion: "Brett gelöst"})

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows kennt keine Unix-Dateimodi; Go meldet dort 0666.
	// Die 0600-Absicherung gilt auf Unix, auf Windows tragen ACLs.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %o, want 600", info.Mode().Perm())
	}

	s2 := testStore(t, Options{Path: path})
	if got := s2.Turns(""); len(got) != 1 || got[0].App != "Outlook" {
		t.Fatalf("reloaded turns = %+v", got)
	}
	if g, ok := s2.OpenGoal("private"); !ok || g.Text != "Minesweeper gewinnen" {
		t.Fatalf("reloaded goal = %+v ok=%v", g, ok)
	}
}

func TestDisabledRecordsNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conversation.json")
	s, err := New(Options{Path: path, Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	s.Record(Turn{Utterance: "Öffne Outlook"})
	s.SetGoal(Goal{Text: "x"})
	if len(s.Turns("")) != 0 {
		t.Fatal("disabled store recorded a turn")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("disabled store wrote a file")
	}
	if s.Prompt("", 0) != "" {
		t.Fatal("disabled store rendered a prompt")
	}
}

func TestClearErases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conversation.json")
	s := testStore(t, Options{Path: path})
	s.Record(Turn{Utterance: "Öffne Outlook"})
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if len(s.Turns("")) != 0 || s.Summary() != "" {
		t.Fatal("clear left state")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("clear left file")
	}
}

func TestCompactionBoundsGrowth(t *testing.T) {
	s := testStore(t, Options{MaxTurns: 30, KeepRecent: 10})
	for i := 0; i < 90; i++ {
		s.Record(Turn{
			Utterance: fmt.Sprintf("Befehl %d", i),
			App:       fmt.Sprintf("App%d", i%3),
			Target:    fmt.Sprintf("Ziel %d", i),
		})
	}
	if got := len(s.Turns("")); got > 30 {
		t.Fatalf("turns = %d, want <= 30 after compaction", got)
	}
	if s.Summary() == "" {
		t.Fatal("compaction produced no summary")
	}
	// Newest turn survives verbatim.
	turns := s.Turns("")
	if turns[len(turns)-1].Utterance != "Befehl 89" {
		t.Fatalf("newest turn = %q", turns[len(turns)-1].Utterance)
	}
}

func TestPromptBudgetIsHardCap(t *testing.T) {
	s := testStore(t, Options{})
	s.SetGoal(Goal{Text: strings.Repeat("Ziel ", 40), Completion: "fertig"})
	for i := 0; i < 50; i++ {
		s.Record(Turn{Utterance: strings.Repeat("langer Befehl ", 20), App: "Outlook"})
	}
	for _, budget := range []int{200, 600, DefaultBudgetChars} {
		p := s.Prompt("", budget)
		if len([]rune(p)) > budget {
			t.Fatalf("budget %d: prompt %d runes", budget, len([]rune(p)))
		}
		if !strings.Contains(p, "Offenes Ziel") {
			t.Fatalf("budget %d: goal missing from prompt", budget)
		}
	}
}

func TestScopeSeparation(t *testing.T) {
	s := testStore(t, Options{})
	s.Record(Turn{Scope: "private", Utterance: "Öffne Fotos", App: "Fotos"})
	s.Record(Turn{Scope: "netco", Utterance: "Öffne BauTV Dashboard", App: "Browser"})
	s.SetGoal(Goal{Scope: "netco", Text: "Kampagne prüfen"})

	priv := s.Prompt("private", 0)
	if strings.Contains(priv, "BauTV") || strings.Contains(priv, "Kampagne") {
		t.Fatalf("netco content leaked into private prompt: %s", priv)
	}
	work := s.Prompt("netco", 0)
	if strings.Contains(work, "Fotos") {
		t.Fatalf("private content leaked into netco prompt: %s", work)
	}
	if !strings.Contains(work, "Kampagne prüfen") {
		t.Fatalf("netco goal missing: %s", work)
	}
}

func TestRedaction(t *testing.T) {
	s := testStore(t, Options{})
	s.Record(Turn{Utterance: "Mein Passwort ist hunter2 und der Token: abcdef0123456789abcdef0123456789"})
	turns := s.Turns("")
	if strings.Contains(turns[0].Utterance, "hunter2") || strings.Contains(turns[0].Utterance, "abcdef0123") {
		t.Fatalf("secret stored: %q", turns[0].Utterance)
	}
}

func TestGoalLifecycle(t *testing.T) {
	s := testStore(t, Options{})
	s.SetGoal(Goal{Text: "Bericht exportieren", Completion: "PDF liegt vor"})
	s.GoalProgress("private", "Bericht geöffnet")
	s.GoalProgress("private", "Exportdialog offen")
	g, ok := s.OpenGoal("private")
	if !ok || len(g.Progress) != 2 {
		t.Fatalf("goal = %+v ok=%v", g, ok)
	}
	s.CompleteGoal("private", "PDF exportiert")
	if _, ok := s.OpenGoal("private"); ok {
		t.Fatal("goal still open after completion")
	}
	found := false
	for _, turn := range s.Turns("") {
		if strings.Contains(turn.Utterance, "Ziel abgeschlossen") {
			found = true
		}
	}
	if !found {
		t.Fatal("completion not recorded as turn")
	}
}

func TestResolveRepeat(t *testing.T) {
	s := testStore(t, Options{})
	s.Record(Turn{Utterance: "Such nach Kopfhörern", Query: "Kopfhörer", URL: "https://example.org", App: "Browser"})
	r := s.ResolveReference("nochmal", "private", time.Hour)
	if r.Kind != ResolutionRepeat || r.Query != "Kopfhörer" {
		t.Fatalf("resolution = %+v", r)
	}
}

func TestResolveSingleTarget(t *testing.T) {
	s := testStore(t, Options{})
	s.Record(Turn{Utterance: "Öffne Outlook", App: "Outlook", Target: "Outlook"})
	r := s.ResolveReference("mach das wieder zu", "private", time.Hour)
	if r.Kind != ResolutionTarget || r.Target != "Outlook" {
		t.Fatalf("resolution = %+v", r)
	}
}

func TestResolveAmbiguousAsks(t *testing.T) {
	s := testStore(t, Options{})
	s.Record(Turn{Utterance: "Öffne Outlook", App: "Outlook", Target: "Outlook"})
	s.Record(Turn{Utterance: "Öffne Excel", App: "Excel", Target: "Excel"})
	r := s.ResolveReference("schließ das", "private", time.Hour)
	if r.Kind != ResolutionAmbiguous {
		t.Fatalf("kind = %v, want ambiguous (%+v)", r.Kind, r)
	}
	if !strings.Contains(r.Question, "Excel") || !strings.Contains(r.Question, "Outlook") {
		t.Fatalf("question = %q", r.Question)
	}
}

func TestResolveFreshCommandNotHijacked(t *testing.T) {
	s := testStore(t, Options{})
	s.Record(Turn{Utterance: "Öffne Outlook", App: "Outlook", Target: "Outlook"})
	r := s.ResolveReference("Öffne das Dokument über die Quartalszahlen im Ordner Berichte", "private", time.Hour)
	if r.Kind != ResolutionNone {
		t.Fatalf("fresh command hijacked: %+v", r)
	}
}

func TestResolveAgeLimit(t *testing.T) {
	base := time.Date(2026, 12, 18, 19, 0, 0, 0, time.Local)
	now := base
	s := testStore(t, Options{Now: func() time.Time { return now }})
	s.Record(Turn{Utterance: "Öffne Outlook", App: "Outlook", Target: "Outlook"})
	now = base.Add(2 * time.Hour)
	r := s.ResolveReference("nochmal", "private", time.Hour)
	if r.Kind != ResolutionNone {
		t.Fatalf("stale reference resolved: %+v", r)
	}
}
