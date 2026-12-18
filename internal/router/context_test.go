package router

import "testing"

func TestSplitClausesDE(t *testing.T) {
	got := SplitClausesDE("öffne Chrome und dann geh zu Amazon und such nach Jevdrive")
	want := []string{"öffne Chrome", "geh zu Amazon", "such nach Jevdrive"}
	if len(got) != len(want) {
		t.Fatalf("got %d clauses %v, want %v", len(got), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("clause[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	// Dictation must NOT split
	dict := SplitClausesDE("schreib Hallo und dann bis morgen")
	if len(dict) != 1 {
		t.Fatalf("dictation should not split, got %v", dict)
	}
}

func TestCorrectionFlowDE(t *testing.T) {
	// Exact scenario from Klaus's live test: "Such mal nach Jeff Drive." -> "Nee JEV drive"
	d1 := RouteGerman("Such mal nach Jeff Drive.", mockKnownApp)
	if d1.Kind != ActionOpenURL || d1.SearchQuery != "jeff drive" {
		t.Fatalf("d1 = %+v, want google search for 'jeff drive'", d1)
	}
	prev := LastActionContext{
		Utterance:    "Such mal nach Jeff Drive.",
		Kind:         d1.Kind,
		URL:          d1.URL,
		SearchEngine: d1.SearchEngine,
		SearchQuery:  d1.SearchQuery,
	}

	corr := ParseCorrectionDE("Nee JEV drive")
	if !corr.IsCorrection || corr.Replacement != "JEV drive" {
		t.Fatalf("ParseCorrectionDE('Nee JEV drive') = %+v", corr)
	}
	d2, ok := ResolveCorrection(corr, prev, mockKnownApp)
	if !ok || d2.Kind != ActionOpenURL || d2.URL != "https://www.google.de/search?q=JEV+drive" {
		t.Fatalf("ResolveCorrection = (%+v, %v)", d2, ok)
	}

	// Engine switch follow-up: "Lieber auf YouTube"
	corrYT := ParseCorrectionDE("Lieber auf YouTube")
	d3, ok := ResolveCorrection(corrYT, prev, mockKnownApp)
	if !ok || d3.Kind != ActionOpenURL || d3.URL != "https://www.youtube.com/results?search_query=jeff+drive" {
		t.Fatalf("ResolveCorrection(YouTube) = (%+v, %v)", d3, ok)
	}
}
