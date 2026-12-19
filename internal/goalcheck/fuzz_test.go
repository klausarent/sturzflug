package goalcheck

import "testing"

// Property: Reached darf nie bei leerer Sicht oder leerem Ziel
// herauskommen, und ein hartes Live-Ziel blockiert nur bei
// nachweislich falschem Prozess — nie bei Unknown.
func FuzzEvaluateNeverReachedOnEmpty(f *testing.F) {
	f.Add("excel.exe", "Excel", "Mappe1")
	f.Add("", "", "")
	f.Add("chrome.exe", "Excel-Vorlagen", "")
	f.Fuzz(func(t *testing.T, proc, title, elem string) {
		g := OpenApp("Excel", "excel.exe")
		r := Evaluate(g, View{Process: proc, WindowTitle: title,
			Elements: []Elem{{Name: elem}}})
		if proc == "" && title == "" && elem == "" && r.Status == Reached {
			t.Fatal("leere Sicht darf nie Reached sein")
		}
		if r.Status == Reached && proc != "excel.exe" && proc != "EXCEL.EXE" && proc != "excel" {
			// Prozess-Vergleich ist gefaltet + ohne .exe; alles andere
			// darf nicht als erreicht zählen.
			if fold(proc) != "excel" && fold(proc) != "excel.exe" {
				t.Fatalf("Reached bei falschem Prozess %q", proc)
			}
		}
		if BlocksSuccess(r, true) && r.Status != NotReached {
			t.Fatal("BlocksSuccess nur bei NotReached")
		}
		// Leeres Ziel ist immer Unknown.
		if Evaluate(Goal{}, View{Process: proc, WindowTitle: title}).Status != Unknown {
			t.Fatal("leeres Ziel muss Unknown sein")
		}
	})
}
