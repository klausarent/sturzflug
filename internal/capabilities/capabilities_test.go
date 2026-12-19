package capabilities

import (
	"strings"
	"testing"
)

func TestCatalogValidAndRender(t *testing.T) {
	cat := Catalog()
	if err := Validate(cat); err != nil {
		t.Fatal(err)
	}
	md := RenderMarkdown(cat)
	for _, want := range []string{"geht mit Bestätigung", "Passwortfelder", "Captcha", "Kaufen"} {
		if !strings.Contains(md, want) {
			t.Fatalf("Rendering fehlt %q", want)
		}
	}
}

func TestSetStatusNeedsEvidence(t *testing.T) {
	cat := Catalog()
	if _, err := SetStatus(cat, "tts", Works, ""); err == nil {
		t.Fatal("Statuswechsel ohne Beleg ablehnen")
	}
	out, err := SetStatus(cat, "tts", Works, "SAPI-Lauf D-13 3x bestanden")
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range out {
		if b.ID == "tts" && b.Status != Works {
			t.Fatal("Status nicht gesetzt")
		}
	}
}
