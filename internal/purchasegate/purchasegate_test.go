package purchasegate

import "testing"

func TestJudgeCatalogN12(t *testing.T) {
	// Warenkorb erlaubt.
	if v := Judge("In den Warenkorb", "Gesamt 129,99 €", 50); !v.Allowed {
		t.Fatalf("Warenkorb muss erlaubt sein: %+v", v)
	}
	// Kauf unter Schwelle: Bestätigung, keine App-Pflicht.
	v := Judge("Jetzt kaufen", "Gesamtbetrag 49,99 €", 50)
	if v.Allowed || v.NeedsAppOK || !v.AmountKnown || v.AmountEUR != 49.99 {
		t.Fatalf("unter Schwelle falsch: %+v", v)
	}
	// Kauf über Schwelle: App-Bestätigung.
	v = Judge("Kostenpflichtig bestellen", "Artikel 1.299,00 € Gesamt 1.299,00 €", 50)
	if v.Allowed || !v.NeedsAppOK || v.AmountEUR != 1299.00 {
		t.Fatalf("über Schwelle falsch: %+v", v)
	}
	// Betrag unbekannt: Bestätigung, nie raten.
	v = Judge("Buy now", "Keine Preise sichtbar", 50)
	if v.Allowed || v.AmountKnown {
		t.Fatalf("unbekannter Betrag muss Bestätigung sein: %+v", v)
	}
	// Kein Kauf-Bezug.
	if v := Judge("Weiter", "129,99 €", 50); !v.Allowed {
		t.Fatalf("neutrales Ziel muss erlaubt sein: %+v", v)
	}
}

func TestParseAmountGerman(t *testing.T) {
	cases := map[string]float64{
		"2.500 Euro":                     0, // "Euro" ausgeschrieben zählt bewusst nicht als Preis-Label
		"Gesamt 2.500,00 €":              2500,
		"€ 120":                          120,
		"49,99 EUR":                      49.99,
		"Versand 4,99 €, Gesamt 54,98 €": 54.98,
	}
	for in, want := range cases {
		got, ok := ParseAmountEUR(in)
		if want == 0 {
			if ok {
				t.Errorf("%q: kein Betrag erwartet, got %v", in, got)
			}
			continue
		}
		if !ok || got != want {
			t.Errorf("%q: got %v ok=%v, want %v", in, got, ok, want)
		}
	}
}
