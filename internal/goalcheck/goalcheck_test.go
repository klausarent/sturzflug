package goalcheck

import "testing"

func viewExcel() View {
	return View{
		Process:     "EXCEL.EXE",
		WindowTitle: "Mappe1 - Excel",
		Elements: []Elem{
			{Name: "Neu", Role: "Button"},
			{Name: "Leere Arbeitsmappe", Role: "ListItem"},
		},
	}
}

func TestOpenAppReached(t *testing.T) {
	r := Evaluate(OpenApp("Excel", "EXCEL.EXE"), viewExcel())
	if r.Status != Reached {
		t.Fatalf("Status = %v, want reached (%s)", r.Status, r.Reason)
	}
}

// Codex-Befund: Ein Chrome-Tab „Excel-Vorlagen“ ist nicht Excel —
// der Prozess entscheidet, nicht der Titel.
func TestOpenAppChromeTabIsNotExcel(t *testing.T) {
	v := View{
		Process:     "chrome.exe",
		WindowTitle: "Excel-Vorlagen - Google Chrome",
		Elements:    []Elem{{Name: "Excel-Vorlagen", Role: "TabItem", Selected: true}},
	}
	r := Evaluate(OpenApp("Excel", "EXCEL.EXE"), v)
	if r.Status != NotReached {
		t.Fatalf("Status = %v, want not_reached (%s)", r.Status, r.Reason)
	}
}

// Denebola-Befund: Notepad-Erfolg wurde behauptet, bevor Notepad im
// Vordergrund war. Solange ein anderes Programm vorne ist: not_reached.
func TestOpenAppWrongForeground(t *testing.T) {
	v := viewExcel()
	r := Evaluate(OpenApp("Notepad", "notepad.exe"), v)
	if r.Status != NotReached {
		t.Fatalf("Status = %v, want not_reached", r.Status)
	}
}

// UIPI/geschütztes Fenster: leere Sicht darf weder Erfolg noch
// Misserfolg behaupten.
func TestEmptyViewIsUnknown(t *testing.T) {
	r := Evaluate(OpenApp("Excel", "EXCEL.EXE"), View{})
	if r.Status != Unknown {
		t.Fatalf("Status = %v, want unknown", r.Status)
	}
}

// Codex-Befund: „Projekt Nord“ ist durch das bereits sichtbare
// „Projektarchiv“ nicht bewiesen — exakter Text statt Teilwort.
func TestTypedTextExactNotPartial(t *testing.T) {
	v := View{Process: "code.exe", Elements: []Elem{{Name: "Projektarchiv", Role: "Text"}}}
	if r := Evaluate(TypedText("Projekt Nord"), v); r.Status != NotReached {
		t.Fatalf("Teilwort: Status = %v, want not_reached", r.Status)
	}
	v.Elements = []Elem{{Name: "Projekt Nord", Role: "Text"}}
	if r := Evaluate(TypedText("Projekt Nord"), v); r.Status != Reached {
		t.Fatalf("exakt: Status = %v, want reached", r.Status)
	}
}

func TestDialogClosed(t *testing.T) {
	open := View{Process: "setup.exe", Elements: []Elem{{Name: "Installieren", Role: "Button"}}}
	if r := Evaluate(DialogClosed("Installieren"), open); r.Status != NotReached {
		t.Fatalf("offen: Status = %v, want not_reached", r.Status)
	}
	closed := View{Process: "explorer.exe", Elements: []Elem{{Name: "Desktop", Role: "Pane"}}}
	if r := Evaluate(DialogClosed("Installieren"), closed); r.Status != Reached {
		t.Fatalf("zu: Status = %v, want reached", r.Status)
	}
	// Abgeschnittener Snapshot: Abwesenheit nicht beweisbar.
	trunc := closed
	trunc.Truncated = true
	if r := Evaluate(DialogClosed("Installieren"), trunc); r.Status != Unknown {
		t.Fatalf("truncated: Status = %v, want unknown", r.Status)
	}
}

func TestTabSelected(t *testing.T) {
	v := View{Process: "chrome.exe", Elements: []Elem{
		{Name: "Gmail", Role: "TabItem"},
		{Name: "Search Console", Role: "TabItem", Selected: true},
	}}
	if r := Evaluate(TabSelected("Search Console"), v); r.Status != Reached {
		t.Fatalf("Status = %v, want reached", r.Status)
	}
	if r := Evaluate(TabSelected("Gmail"), v); r.Status != NotReached {
		t.Fatalf("Status = %v, want not_reached (sichtbar, aber nicht aktiv)", r.Status)
	}
}

// GSC-Fall: Property gilt erst als gewechselt, wenn URL und
// sichtbarer Inhalt zur Property passen.
func TestPageLoadedNeedsBoth(t *testing.T) {
	half := View{
		Process: "chrome.exe",
		URL:     "https://search.google.com/search-console/performance?resource_id=rueckenwind",
		Elements: []Elem{
			{Name: "Übersicht", Role: "Text"},
		},
	}
	if r := Evaluate(PageLoaded("rueckenwind", "Leistung"), half); r.Status != NotReached {
		t.Fatalf("nur URL: Status = %v, want not_reached", r.Status)
	}
	full := half
	full.Elements = append(full.Elements, Elem{Name: "Leistung", Role: "Text"})
	if r := Evaluate(PageLoaded("rueckenwind", "Leistung"), full); r.Status != Reached {
		t.Fatalf("beides: Status = %v, want reached", r.Status)
	}
}

func TestNoGoalIsUnknown(t *testing.T) {
	if r := Evaluate(Goal{Desc: "leer"}, viewExcel()); r.Status != Unknown {
		t.Fatalf("Status = %v, want unknown", r.Status)
	}
}

func TestAnyExpectations(t *testing.T) {
	g := Goal{Desc: "Editor offen", Any: []Expect{
		{Kind: AppForeground, Value: "code.exe"},
		{Kind: AppForeground, Value: "notepad.exe"},
	}}
	if r := Evaluate(g, viewExcel()); r.Status != NotReached {
		t.Fatalf("Status = %v, want not_reached", r.Status)
	}
	v := viewExcel()
	v.Process = "Code.exe"
	if r := Evaluate(g, v); r.Status != Reached {
		t.Fatalf("Status = %v, want reached", r.Status)
	}
}

func TestFocusOn(t *testing.T) {
	v := viewExcel()
	v.FocusedName = "Suchfeld Property"
	g := Goal{Desc: "Fokus im Suchfeld", All: []Expect{{Kind: FocusOn, Value: "Suchfeld"}}}
	if r := Evaluate(g, v); r.Status != Reached {
		t.Fatalf("Status = %v, want reached", r.Status)
	}
	v.FocusedName = ""
	if r := Evaluate(g, v); r.Status != Unknown {
		t.Fatalf("ohne Fokusinfo: Status = %v, want unknown", r.Status)
	}
}
