package speakergate

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestZoneForThresholds(t *testing.T) {
	th := Thresholds{Pass: 0.35, Drop: 0.15}
	cases := []struct {
		score float64
		want  Zone
	}{
		{0.52, ZonePass},  // Klaus-Fenster aus der Messung
		{0.35, ZonePass},  // Grenze inklusive
		{0.25, ZoneMark},  // Graubereich
		{0.15, ZoneMark},  // Drop-Grenze exklusiv
		{0.03, ZoneDrop},  // Fremdstimme aus der Messung
		{-0.05, ZoneDrop}, // take1-Anfang, fremd wirkend
	}
	for _, c := range cases {
		if got := ZoneFor(c.score, th); got != c.want {
			t.Errorf("ZoneFor(%.2f) = %s, want %s", c.score, got, c.want)
		}
	}
}

func TestNeedsConfirmationPolicy(t *testing.T) {
	pass := Assessment{Zone: ZonePass, Enrolled: true}
	mark := Assessment{Zone: ZoneMark, Enrolled: true}
	drop := Assessment{Zone: ZoneDrop, Enrolled: true}
	none := Assessment{Zone: ZonePass, Enrolled: false}
	if NeedsConfirmation(pass, true) {
		t.Error("sichere Stimme + riskant darf keine Extra-Bestätigung brauchen")
	}
	if !NeedsConfirmation(mark, true) {
		t.Error("unsichere Stimme + riskant muss Bestätigung brauchen")
	}
	if !NeedsConfirmation(drop, true) {
		t.Error("Drop + riskant muss Bestätigung brauchen (falls doch ausgeführt)")
	}
	if NeedsConfirmation(mark, false) {
		t.Error("unsichere Stimme + harmlos darf keine Bestätigung brauchen")
	}
	if NeedsConfirmation(mark, true) == false {
		t.Error("Policy-Fall verloren")
	}
	if NeedsConfirmation(none, true) {
		t.Error("ohne Enrollment keine Gate-Reibung (Enrollment ist optional)")
	}
}

func TestDisabledGate(t *testing.T) {
	a, err := DisabledGate{}.Assess(context.Background(), make([]byte, 100))
	if err != nil || a.Zone != ZonePass || a.Enrolled {
		t.Fatalf("DisabledGate: %+v %v", a, err)
	}
}

func TestHTTPGate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/assess" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"score":0.48,"enrolled":true}`)
	}))
	defer srv.Close()
	g := NewHTTPGate(HTTPOptions{BaseURL: srv.URL, Thresholds: Thresholds{Pass: 0.35, Drop: 0.15}})
	a, err := g.Assess(context.Background(), make([]byte, 100))
	if err != nil {
		t.Fatalf("Assess: %v", err)
	}
	if a.Zone != ZonePass || !a.Enrolled || a.Score != 0.48 {
		t.Fatalf("unerwartete Bewertung: %+v", a)
	}
}

// Codex P0: Pflichtfelder strikt — fehlendes "enrolled" darf nicht
// still zu false werden, fehlender Score bei Enrollment nicht zu 0.
func TestHTTPGateStrictRequiredFields(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"enrolled fehlt", `{"score":0.48}`},
		{"score fehlt trotz Enrollment", `{"enrolled":true}`},
		{"score ausserhalb des Wertebereichs", `{"score":1.7,"enrolled":true}`},
		{"score negativ ausserhalb", `{"score":-2,"enrolled":true}`},
		{"leeres Objekt", `{}`},
	}
	for _, c := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, c.body)
		}))
		g := NewHTTPGate(HTTPOptions{BaseURL: srv.URL})
		if _, err := g.Assess(context.Background(), make([]byte, 100)); err == nil {
			t.Errorf("%s: defekte Antwort %s muss ein Fehler sein, kein stiller Default", c.name, c.body)
		}
		srv.Close()
	}
	// enrolled=false ohne score ist dagegen zulässig (kein Enrollment).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"enrolled":false}`)
	}))
	defer srv.Close()
	a, err := NewHTTPGate(HTTPOptions{BaseURL: srv.URL}).Assess(context.Background(), make([]byte, 100))
	if err != nil || a.Enrolled || a.Zone != ZonePass {
		t.Fatalf("enrolled=false ohne Score muss wirkungslos durchlassen: %+v %v", a, err)
	}
}

func TestHTTPGateNotEnrolled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"score":0.0,"enrolled":false}`)
	}))
	defer srv.Close()
	g := NewHTTPGate(HTTPOptions{BaseURL: srv.URL})
	a, err := g.Assess(context.Background(), make([]byte, 100))
	if err != nil || a.Enrolled || a.Zone != ZonePass {
		t.Fatalf("ohne Enrollment muss das Gate wirkungslos sein: %+v %v", a, err)
	}
}
