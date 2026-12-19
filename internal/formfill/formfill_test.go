package formfill

import "testing"

func TestAssignCatalogC07(t *testing.T) {
	fields := []Field{{Label: "Name"}, {Label: "E-Mail"}, {Label: "Nachricht"}, {Label: "Absenden"}}
	r := Assign(fields, map[string]string{"Name": "Klaus Arent", "E-Mail": "info@klaus-arent.de"})
	if r.Submit {
		t.Fatal("Absenden ist nie Teil des Plans")
	}
	if len(r.Assignments) != 2 || len(r.Problems) != 0 {
		t.Fatalf("beide Werte eindeutig zuordnen, got %+v", r)
	}
	byLabel := map[string]string{}
	for _, a := range r.Assignments {
		byLabel[a.Label] = a.Value
	}
	if byLabel["Name"] != "Klaus Arent" || byLabel["E-Mail"] != "info@klaus-arent.de" {
		t.Fatalf("falsche Zuordnung: %v", byLabel)
	}
}

func TestAmbiguousAndPasswordAndMissing(t *testing.T) {
	fields := []Field{{Label: "Vorname"}, {Label: "Nachname"}, {Label: "Passwort", Password: true}}
	r := Assign(fields, map[string]string{"Name": "Klaus", "Passwort": "x", "Telefon": "123"})
	if len(r.Assignments) != 0 {
		t.Fatalf("nichts davon darf gefüllt werden, got %+v", r.Assignments)
	}
	if len(r.Problems) != 3 {
		t.Fatalf("drei Probleme erwartet (mehrdeutig/Passwort/fehlt), got %v", r.Problems)
	}
}
