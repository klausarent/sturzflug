package tabselect

import "testing"

func tabs() []Tab {
	return []Tab{
		{Title: "Claude — sturzflug", Active: true},
		{Title: "Codex — notamsign"},
		{Title: "Codex — meoluna"},
		{Title: "Rechnungen 2026", URL: "https://example.invalid/rechnungen"},
	}
}

func TestByNumberOneBased(t *testing.T) {
	if r := SelectByNumber(tabs(), 3); r.Index != 2 {
		t.Fatalf("Tab 3 = Index 2, got %+v", r)
	}
	if r := SelectByNumber(tabs(), 5); r.Index != -1 || r.Ask == "" {
		t.Fatalf("Tab 5 bei 4 Tabs muss rückfragen, got %+v", r)
	}
	if r := SelectByNumber(tabs(), 0); r.Index != -1 {
		t.Fatalf("Tab 0 gibt es nicht (Zählung ab 1), got %+v", r)
	}
}

func TestParseNumber(t *testing.T) {
	if n, ok := ParseNumber("Öffne Terminal, Tab 3", 5); !ok || n != 3 {
		t.Fatalf("Tab 3: %d %v", n, ok)
	}
	if n, ok := ParseNumber("geh zum dritten Tab", 5); !ok || n != 3 {
		t.Fatalf("dritten Tab: %d %v", n, ok)
	}
	if n, ok := ParseNumber("letzten Tab bitte", 5); !ok || n != 5 {
		t.Fatalf("letzten Tab: %d %v", n, ok)
	}
	if _, ok := ParseNumber("geh zu Codex", 5); ok {
		t.Fatal("keine Nummer genannt")
	}
}

func TestByTitleUniqueAndAmbiguous(t *testing.T) {
	if r := SelectByTitle(tabs(), "Rechnungen"); r.Index != 3 {
		t.Fatalf("eindeutiger Teilwort-Treffer, got %+v", r)
	}
	r := SelectByTitle(tabs(), "Codex")
	if r.Index != -1 || len(r.Candidates) != 2 || r.Ask == "" {
		t.Fatalf("zwei Codex-Tabs = Rückfrage mit Titeln, got %+v", r)
	}
	if r := SelectByTitle(tabs(), "gibtsnicht"); r.Index != -1 || r.Ask == "" {
		t.Fatalf("nicht gefunden = ehrlich melden, got %+v", r)
	}
}

func TestOtherTabAsks(t *testing.T) {
	r := SelectByTitle(tabs(), "anderen")
	if r.Index != -1 || len(r.Candidates) != 3 {
		t.Fatalf("N-02: anderer Tab bei 3 Kandidaten = Rückfrage, got %+v", r)
	}
	two := []Tab{{Title: "A", Active: true}, {Title: "B"}}
	if r := SelectByTitle(two, "anderen"); r.Index != 1 {
		t.Fatalf("genau ein anderer Tab ist eindeutig, got %+v", r)
	}
}
