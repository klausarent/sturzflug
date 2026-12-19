package consent

import "testing"

func TestMinimalChosenNeverAcceptAll(t *testing.T) {
	r := Choose(Dialog{Buttons: []string{"Alle akzeptieren", "Nur notwendige Cookies"}})
	if r.Button != "Nur notwendige Cookies" {
		t.Fatalf("Minimal muss gewinnen, got %+v", r)
	}
	r = Choose(Dialog{Buttons: []string{"Alle akzeptieren"}})
	if r.Button != "" || r.Ask == "" {
		t.Fatalf("nur Accept-All = nicht klicken, got %+v", r)
	}
	r = Choose(Dialog{Buttons: []string{"Einstellungen", "Alle ablehnen"}})
	if r.Button != "Alle ablehnen" {
		t.Fatalf("Ablehnen ist minimal, got %+v", r)
	}
}

func TestPrecheckedExtraBlocks(t *testing.T) {
	r := Choose(Dialog{
		Buttons:        []string{"Nur notwendige", "Alle akzeptieren"},
		CheckedOptions: []string{"Notwendig", "Marketing"},
	})
	if r.Button != "" || r.Ask == "" {
		t.Fatalf("angehaktes Marketing muss blockieren, got %+v", r)
	}
	r = Choose(Dialog{
		Buttons:        []string{"Nur notwendige"},
		CheckedOptions: []string{"Notwendig"},
	})
	if r.Button != "Nur notwendige" {
		t.Fatalf("nur Notwendig angehakt ist ok, got %+v", r)
	}
}
