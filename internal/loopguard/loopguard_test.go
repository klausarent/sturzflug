package loopguard

import "testing"

func TestFingerprintStableAndDistinct(t *testing.T) {
	a := Fingerprint("Aktives Fenster: Minesweeper\n[1] Button \"Feld\"")
	b := Fingerprint("Aktives   Fenster: Minesweeper [1] Button \"Feld\"")
	c := Fingerprint("Aktives Fenster: Minesweeper [2] Button \"Feld\"")
	if a != b {
		t.Fatalf("Whitespace-Normalisierung kaputt: %s != %s", a, b)
	}
	if a == c {
		t.Fatal("unterschiedliche Zustände, gleicher Fingerprint")
	}
}

func TestBudget(t *testing.T) {
	tr := &Tracker{MaxPasses: 2}
	if v := tr.BeginPass("a"); v != Continue {
		t.Fatalf("Pass 1: %v", v)
	}
	if v := tr.BeginPass("b"); v != Continue {
		t.Fatalf("Pass 2: %v", v)
	}
	if v := tr.BeginPass("c"); v != BudgetExhausted {
		t.Fatalf("Pass 3 muss Budget sprengen, bekam %v", v)
	}
}

func TestStuckSamePlanSameScreen(t *testing.T) {
	tr := &Tracker{}
	tr.BeginPass("screen1")
	if v := tr.RecordPlan("click_id(4)"); v != Continue {
		t.Fatalf("erster Plan: %v", v)
	}
	tr.BeginPass("screen1") // Klick hat nichts verändert
	if v := tr.RecordPlan("click_id(4)"); v != Stuck {
		t.Fatalf("gleicher Plan auf gleichem Bildschirm muss Stuck sein, bekam %v", v)
	}
}

func TestSamePlanNewScreenIsProgress(t *testing.T) {
	tr := &Tracker{}
	tr.BeginPass("screen1")
	tr.RecordPlan("click_id(4)")
	tr.BeginPass("screen2") // Zustand hat sich geändert, z. B. nächstes Minesweeper-Feld
	if v := tr.RecordPlan("click_id(4)"); v != Continue {
		t.Fatalf("gleicher Plan auf neuem Bildschirm ist Fortschritt, bekam %v", v)
	}
}

func TestOscillation(t *testing.T) {
	tr := &Tracker{}
	for i, sig := range []string{"open(a)", "open(b)", "open(a)", "open(b)"} {
		tr.BeginPass(string(rune('a' + i)))
		v := tr.RecordPlan(sig)
		if i < 3 && v != Continue {
			t.Fatalf("Pass %d: %v", i, v)
		}
		if i == 3 && v != Oscillation {
			t.Fatalf("A-B-A-B muss Oscillation sein, bekam %v", v)
		}
	}
}

func TestUnchangedOutcomeStuck(t *testing.T) {
	tr := &Tracker{}
	if v := tr.RecordOutcome(false); v != Continue {
		t.Fatalf("1x unverändert: %v", v)
	}
	if v := tr.RecordOutcome(true); v != Continue {
		t.Fatalf("Änderung setzt zurück: %v", v)
	}
	tr.RecordOutcome(false)
	if v := tr.RecordOutcome(false); v != Stuck {
		t.Fatalf("2x unverändert in Folge muss Stuck sein, bekam %v", v)
	}
}

func TestEmptyPlanAfterActionRetriesOnce(t *testing.T) {
	tr := &Tracker{}
	if !tr.EmptyPlanAfterAction() {
		t.Fatal("erster leerer Plan nach Aktion muss Zielprüfung auslösen")
	}
	if tr.EmptyPlanAfterAction() {
		t.Fatal("zweiter leerer Plan wird als Ende akzeptiert")
	}
}
