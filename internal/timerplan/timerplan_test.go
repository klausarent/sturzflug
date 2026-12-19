package timerplan

import (
	"testing"
	"time"
)

func TestParseDuration(t *testing.T) {
	cases := map[string]time.Duration{
		"Timer auf 25 Minuten":        25 * time.Minute,
		"1 Stunde 30 Minuten":         90 * time.Minute,
		"anderthalb Stunden":          90 * time.Minute,
		"eine halbe Stunde":           30 * time.Minute,
		"erinnere mich in 10 Minuten": 10 * time.Minute,
		"Timer auf 1,5 Stunden":       90 * time.Minute,
	}
	for in, want := range cases {
		got, ok := ParseDurationDE(in)
		if !ok || got != want {
			t.Fatalf("%q: got %v ok=%v want %v", in, got, ok, want)
		}
	}
	if _, ok := ParseDurationDE("mach mal was"); ok {
		t.Fatal("keine Dauer genannt")
	}
}

func TestReminderNextOccurrence(t *testing.T) {
	now := time.Date(2026, 12, 19, 15, 0, 0, 0, time.Local)
	r, ok := PlanReminder("erinner mich um 16 Uhr an den Anruf", now)
	if !ok || r.At.Hour() != 16 || r.At.Day() != 19 || r.Text != "den Anruf" {
		t.Fatalf("A-10 heute 16 Uhr, got %+v ok=%v", r, ok)
	}
	late := time.Date(2026, 12, 19, 17, 0, 0, 0, time.Local)
	r, _ = PlanReminder("erinner mich um 16 Uhr an den Anruf", late)
	if r.At.Day() != 20 {
		t.Fatalf("16 Uhr vorbei = morgen, got %+v", r)
	}
	r, ok = PlanReminder("um 16:30 an den Anruf erinnern", now)
	if !ok || r.At.Minute() != 30 {
		t.Fatalf("16:30 parsen, got %+v", r)
	}
}
