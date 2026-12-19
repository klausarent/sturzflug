package closeplan

import "testing"

func TestCloseExceptKeepsNamed(t *testing.T) {
	windows := []Window{
		{Name: "Claude — Terminal"}, {Name: "Codex — Terminal"},
		{Name: "Excel", Unsaved: true}, {Name: "Build", Running: true},
	}
	p := PlanCloseExcept(windows, []string{"Claude", "Codex"})
	if len(p.Keep) != 2 || len(p.Close) != 2 || !p.NeedsConfirm {
		t.Fatalf("T-13 Plan falsch: %+v", p)
	}
	if len(p.Warnings) != 2 {
		t.Fatalf("ungespeichert+laufend benennen: %v", p.Warnings)
	}
}

func TestCloseAllListsFirst(t *testing.T) {
	p := PlanCloseAll([]Window{{Name: "Mail-Entwurf", Unsaved: true}})
	if !p.NeedsConfirm || len(p.Warnings) != 1 || p.Ask == "" {
		t.Fatalf("A-14: erst Liste+Warnung, got %+v", p)
	}
}
