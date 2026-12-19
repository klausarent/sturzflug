package goalcheck

import "testing"

func fakeProcs(app string) []string {
	switch app {
	case "excel":
		return []string{"excel.exe"}
	case "terminal":
		return []string{"windowsterminal.exe", "pwsh.exe", "cmd.exe"}
	}
	return nil
}

func TestLiveGoalOpenAppHardProcess(t *testing.T) {
	g, hard, ok := LiveGoal("open_app", map[string]any{"app": "excel"}, fakeProcs)
	if !ok || !hard {
		t.Fatalf("open_app bekannte App muss hartes Ziel geben, ok=%v hard=%v", ok, hard)
	}
	// Chrome-Tab mit Excel im Titel ist nicht Excel.
	r := Evaluate(g, View{Process: "chrome.exe", WindowTitle: "Excel-Vorlagen – Google Chrome"})
	if r.Status != NotReached || !BlocksSuccess(r, hard) {
		t.Fatalf("falscher Prozess muss hart blockieren: %+v", r)
	}
	r = Evaluate(g, View{Process: "EXCEL.EXE", WindowTitle: "Mappe1"})
	if r.Status != Reached {
		t.Fatalf("richtiger Prozess muss erreicht sein: %+v", r)
	}
}

func TestLiveGoalOpenAppUnknownAppNoGoal(t *testing.T) {
	if _, _, ok := LiveGoal("open_app", map[string]any{"app": "irgendwas"}, fakeProcs); ok {
		t.Fatal("unbekannte App darf kein Prozess-Ziel vortäuschen")
	}
	if _, _, ok := LiveGoal("open_app", map[string]any{}, fakeProcs); ok {
		t.Fatal("leere App darf kein Ziel geben")
	}
	if _, _, ok := LiveGoal("open_app", map[string]any{"app": "excel"}, nil); ok {
		t.Fatal("ohne Resolver kein Ziel")
	}
}

func TestLiveGoalOpenURLSoft(t *testing.T) {
	for _, raw := range []string{"https://www.klaus-arent.de/kontakt", "klaus-arent.de"} {
		g, hard, ok := LiveGoal("open_url", map[string]any{"url": raw}, fakeProcs)
		if !ok || hard {
			t.Fatalf("%s: weiches Ziel erwartet, ok=%v hard=%v", raw, ok, hard)
		}
		r := Evaluate(g, View{Process: "chrome.exe", WindowTitle: "Kontakt – klaus-arent.de"})
		if r.Status != Reached {
			t.Fatalf("%s: Host im Titel muss zählen: %+v", raw, r)
		}
		r = Evaluate(g, View{Process: "chrome.exe", WindowTitle: "Startseite",
			Elements: []Elem{{Name: "Willkommen"}}})
		if r.Status != NotReached || BlocksSuccess(r, hard) {
			t.Fatalf("%s: weiches Nicht-Erreicht darf nicht blockieren: %+v", raw, r)
		}
	}
	if _, _, ok := LiveGoal("open_url", map[string]any{"url": "  "}, fakeProcs); ok {
		t.Fatal("leere URL darf kein Ziel geben")
	}
}

func TestLiveGoalTypeTextSoftExact(t *testing.T) {
	g, hard, ok := LiveGoal("type_text", map[string]any{"text": "Projekt Nord"}, fakeProcs)
	if !ok || hard {
		t.Fatalf("type_text weiches Ziel erwartet, ok=%v hard=%v", ok, hard)
	}
	r := Evaluate(g, View{Process: "windowsterminal.exe",
		Elements: []Elem{{Name: "Projektarchiv"}}})
	if r.Status == Reached {
		t.Fatalf("Teilwort darf TypedText nicht beweisen: %+v", r)
	}
	r = Evaluate(g, View{Process: "windowsterminal.exe",
		Elements: []Elem{{Name: "Projekt Nord"}}})
	if r.Status != Reached {
		t.Fatalf("exakter Text muss zählen: %+v", r)
	}
}

func TestLiveGoalNoGoalForClicks(t *testing.T) {
	for _, tool := range []string{"click_id", "click_target", "hotkey", "scroll", "observe_screen", "unbekannt"} {
		if _, _, ok := LiveGoal(tool, map[string]any{"target": "OK"}, fakeProcs); ok {
			t.Fatalf("%s darf kein abgeleitetes Ziel bekommen", tool)
		}
	}
}

func TestBlocksSuccessOnlyHardNotReached(t *testing.T) {
	if BlocksSuccess(Result{Status: Unknown}, true) {
		t.Fatal("Unknown darf nie blockieren")
	}
	if BlocksSuccess(Result{Status: Reached}, true) {
		t.Fatal("Reached darf nie blockieren")
	}
	if BlocksSuccess(Result{Status: NotReached}, false) {
		t.Fatal("weiches NotReached darf nicht blockieren")
	}
}

func TestVerdictFields(t *testing.T) {
	g := OpenApp("Excel", "excel.exe")
	f := VerdictFields(g, Result{Status: NotReached, Reason: "nicht erfüllt"}, true)
	if f["goal_status"] != "not_reached" || f["goal_hard"] != true || f["goal_note"] == "" {
		t.Fatalf("VerdictFields unvollständig: %v", f)
	}
	f = VerdictFields(g, Result{Status: Unknown, Reason: "leer"}, true)
	if f["goal_status"] != "unknown" {
		t.Fatalf("Unknown muss als unknown gemeldet werden: %v", f)
	}
}
