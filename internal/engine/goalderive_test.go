package engine

import (
	"testing"

	"github.com/klausarent/sturzflug/internal/goalcheck"
	"github.com/klausarent/sturzflug/internal/planner"
	"github.com/klausarent/sturzflug/internal/win32"
)

func TestDeriveGoalOpenAppKnown(t *testing.T) {
	dg, ok := deriveGoal([]planner.Step{
		{Op: "click_id", ID: 3},
		{Op: "open_app", App: "excel"},
	})
	if !ok || !dg.hard {
		t.Fatalf("ok=%v hard=%v, want hartes Ziel", ok, dg.hard)
	}
	// Excel im Vordergrund: erreicht.
	v := goalcheck.View{Process: "EXCEL.EXE", WindowTitle: "Mappe1"}
	if r := goalcheck.Evaluate(dg.goal, v); r.Status != goalcheck.Reached {
		t.Fatalf("Excel vorne: %v (%s)", r.Status, r.Reason)
	}
	// Chrome mit Excel-Tab ist nicht Excel (Codex-Befund).
	v = goalcheck.View{Process: "chrome.exe", WindowTitle: "Excel-Vorlagen"}
	if r := goalcheck.Evaluate(dg.goal, v); r.Status != goalcheck.NotReached {
		t.Fatalf("Chrome-Tab: %v, want not_reached", r.Status)
	}
}

func TestDeriveGoalOpenAppUnknown(t *testing.T) {
	if _, ok := deriveGoal([]planner.Step{{Op: "open_app", App: "irgendeine-app"}}); ok {
		t.Fatal("unbekannte App darf kein Prüfziel ergeben")
	}
}

func TestDeriveGoalTypeIsSoft(t *testing.T) {
	dg, ok := deriveGoal([]planner.Step{{Op: "type", Text: "Hallo Welt"}})
	if !ok || dg.hard {
		t.Fatalf("ok=%v hard=%v, want weiches Ziel", ok, dg.hard)
	}
}

func TestDeriveGoalLastStepWins(t *testing.T) {
	dg, ok := deriveGoal([]planner.Step{
		{Op: "open_app", App: "excel"},
		{Op: "type", Text: "Bericht"},
	})
	if !ok || dg.hard {
		t.Fatalf("letzter prüfbarer Schritt (type) muss gewinnen: ok=%v hard=%v", ok, dg.hard)
	}
}

func TestDeriveGoalNone(t *testing.T) {
	if _, ok := deriveGoal([]planner.Step{{Op: "scroll", Notches: 3}, {Op: "hotkey", Keys: []string{"ctrl", "s"}}}); ok {
		t.Fatal("scroll/hotkey ergeben kein Prüfziel")
	}
}

func TestGoalViewFromScreen(t *testing.T) {
	screen := plannerScreenState{
		procName: "EXCEL.EXE",
		title:    "Mappe1 - Excel",
		idMap: map[int]win32.UIAElement{
			1: {Name: "Neu", ControlType: 50000},
			2: {Name: "Suchfeld", ControlType: 50004},
		},
	}
	v := goalView(screen)
	if v.Process != "EXCEL.EXE" || v.WindowTitle != "Mappe1 - Excel" || len(v.Elements) != 2 {
		t.Fatalf("View = %+v", v)
	}
	roles := map[string]bool{}
	for _, el := range v.Elements {
		roles[el.Role] = true
	}
	if !roles["Button"] || !roles["Edit"] {
		t.Fatalf("Rollen fehlen: %v", roles)
	}
}
