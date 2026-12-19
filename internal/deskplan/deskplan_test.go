package deskplan

import (
	"strings"
	"testing"
	"time"
)

func TestRerunModifiedConfirms(t *testing.T) {
	p := RerunModified("go test ./... -count=1", "-count=1")
	if !p.NeedsConfirm || p.PressesEnter || !strings.Contains(p.Steps[0], "go test ./...") {
		t.Fatalf("T-10: korrigiert zeigen, kein Enter, got %+v", p)
	}
	if p := RerunModified("go test", "--verbose"); p.Ask == "" {
		t.Fatal("nicht vorhandener Teil = Rückfrage")
	}
}

func TestNewTabKnownFolderOnly(t *testing.T) {
	known := map[string]string{"sturzflug": `C:\Users\karent\sturzflug`}
	p := NewTabPlan("sturzflug", "claude", known)
	if len(p.Steps) != 3 {
		t.Fatalf("T-11 Schritte, got %+v", p)
	}
	if p := NewTabPlan("gibtsnicht", "claude", known); p.Ask == "" {
		t.Fatal("unbekannter Ordner = Rückfrage")
	}
}

func TestFocusAndDictateTarget(t *testing.T) {
	p := FocusPlan("Codex")
	if p.TypesText || p.PressesEnter || p.ClosesAnything {
		t.Fatalf("K-01/T-14 nur Fokus, got %+v", p)
	}
	p = DictateTargetPlan("Gemini", "Terminal")
	if !strings.Contains(p.Steps[0], "Gemini") {
		t.Fatalf("K-06 erst Ziel fokussieren, got %+v", p)
	}
}

func TestDownloadSortRename(t *testing.T) {
	p := DownloadPlan("bericht.pdf", `C:\Users\info\Downloads`)
	if p.OpensFile || !strings.Contains(p.Steps[1], "bericht.pdf") {
		t.Fatalf("C-12 Pfad nennen, nicht öffnen, got %+v", p)
	}
	if p := DownloadPlan("setup.exe", `C:\Downloads`); p.Ask == "" {
		t.Fatal("unbekannter Typ nur melden")
	}
	if p := SortPlan("Datum, neueste oben"); p.ClosesAnything {
		t.Fatal("A-11 sortieren bewegt nichts")
	}
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.Local)
	files := []RenameCandidate{{Name: "shot1.png", ModTime: now.Add(-time.Hour)},
		{Name: "shot2.png", ModTime: now}, {Name: "Fehler-Konsole.png", ModTime: now.Add(-2 * time.Hour)}}
	if p := RenameNewestPlan(files, "Fehler-Konsole.png"); p.Ask == "" {
		t.Fatal("A-12 Zielkonflikt = Rückfrage")
	}
	p = RenameNewestPlan(files[:2], "Fehler-Konsole.png")
	if !strings.Contains(p.Steps[0], "shot2.png") {
		t.Fatalf("A-12 neueste Datei, got %+v", p)
	}
}
