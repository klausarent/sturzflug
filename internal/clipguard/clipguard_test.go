package clipguard

import "testing"

func TestSecretFormsNotReadAloud(t *testing.T) {
	secrets := []string{
		"Bearer abcdefghijklmnopqrstuvwxyz0123456789",
		"token=abcdef0123456789abcdef0123456789",
		"ghp_0123456789abcdefghij0123456789abcd",
		"-----BEGIN PRIVATE KEY-----",
	}
	for _, s := range secrets {
		if Classify(s) != Secret {
			t.Fatalf("Secret-Form nicht erkannt: %q", s)
		}
		if ok, _ := ReadAloud(s); ok {
			t.Fatalf("Secret darf nicht vorgelesen werden: %q", s)
		}
		if ok, ask := TypeExact(s); ok || ask == "" {
			t.Fatalf("Secret nur nach Rückfrage tippen: %q", s)
		}
	}
}

func TestIDExactAndNormal(t *testing.T) {
	id := "ORD-2026-8842-XYZ"
	if Classify(id) != ID {
		t.Fatalf("ID-Form erwartet, got %v", Classify(id))
	}
	if ok, _ := TypeExact(id); !ok {
		t.Fatal("ID darf zeichenexakt getippt werden (A-08)")
	}
	if Classify("Hallo Klaus, der Termin ist morgen um zehn.") != Normal {
		t.Fatal("Normaltext falsch eingeordnet")
	}
	if ok, _ := ReadAloud("Einkaufsliste: Milch und Brot"); !ok {
		t.Fatal("Normaltext darf vorgelesen werden (A-07)")
	}
}
