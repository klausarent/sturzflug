package voicepath

import (
	"context"
	"errors"
	"testing"

	"github.com/klausarent/sturzflug/internal/namefix"
	"github.com/klausarent/sturzflug/internal/speakergate"
	"github.com/klausarent/sturzflug/internal/stt"
)

func TestPauseState(t *testing.T) {
	p := &PauseState{}
	if p.Paused() {
		t.Fatal("Start darf nicht pausiert sein")
	}
	p.Pause(true)
	if !p.Paused() || p.Since().IsZero() {
		t.Fatal("Pause muss aktiv sein und einen Zeitpunkt haben")
	}
	p.Resume()
	if p.Paused() || !p.Since().IsZero() {
		t.Fatal("Resume muss die Pause vollständig aufheben")
	}
}

// Codex P0: Pause merkt sich den vorherigen Modus, Resume gibt ihn
// zurück, und jede Transition erhöht die Generation (späte Antworten
// älterer Generationen sind damit erkennbar veraltet).
func TestPauseStateModeAndGeneration(t *testing.T) {
	p := &PauseState{}
	p.PauseWithMode(false, "handsfree")
	if !p.Paused() || p.Mode() != "handsfree" {
		t.Fatalf("Modus muss gespeichert sein: %q", p.Mode())
	}
	g1 := p.Generation()
	if g1 == 0 {
		t.Fatal("Generation muss nach Pause > 0 sein")
	}
	// Erneutes Pausieren darf den ursprünglichen Modus nicht überschreiben.
	p.PauseWithMode(true, "ptt")
	if p.Mode() != "handsfree" {
		t.Fatalf("zweite Pause darf den Modus nicht ersetzen: %q", p.Mode())
	}
	if prev := p.Resume(); prev != "handsfree" {
		t.Fatalf("Resume muss den vorherigen Modus zurückgeben, got %q", prev)
	}
	if p.Generation() <= g1 {
		t.Fatal("Resume muss die Generation erhöhen")
	}
	p.PauseWithMode(true, "ptt")
	if prev := p.Resume(); prev != "ptt" {
		t.Fatalf("neue Pause braucht neuen Modus, got %q", prev)
	}
}

func TestIsPauseCommand(t *testing.T) {
	yes := []string{"Luno Pause", "Pause", "Luno, mach Pause!", "Mikrofon aus", "luno pause"}
	for _, s := range yes {
		if !IsPauseCommand(s, "luno") {
			t.Errorf("IsPauseCommand(%q) = false, want true", s)
		}
	}
	no := []string{
		"Schreib das Wort Pause auf",
		"Diktier: die Pause ist wichtig",
		"Öffne Chrome",
		"Mach eine Pause im Video",
		"",
	}
	for _, s := range no {
		if IsPauseCommand(s, "luno") {
			t.Errorf("IsPauseCommand(%q) = true, want false (Diktat darf nicht gekapert werden)", s)
		}
	}
}

type fakeSTT struct{ text string }

func (f fakeSTT) Transcribe(context.Context, []byte) (stt.Result, error) {
	return stt.Result{Text: f.text, Provider: "fake", LatencyMs: 5}, nil
}

type fakeGate struct {
	a   speakergate.Assessment
	err error
}

func (g fakeGate) Assess(context.Context, []byte) (speakergate.Assessment, error) {
	return g.a, g.err
}

var wav = make([]byte, 100)

func TestChainPassWithCorrection(t *testing.T) {
	ch := &Chain{
		STT:       fakeSTT{text: "Öffne Notam Sain"},
		Gate:      fakeGate{a: speakergate.Assessment{Zone: speakergate.ZonePass, Score: 0.5, Enrolled: true}},
		Corrector: namefix.New(nil),
	}
	out, err := ch.Process(context.Background(), wav)
	if err != nil || out.Dropped {
		t.Fatalf("Process: %+v %v", out, err)
	}
	if out.Text != "Öffne notamsign" || out.OriginalText != "Öffne Notam Sain" {
		t.Fatalf("Korrektur/Original falsch: %+v", out)
	}
}

func TestChainDropSkipsSTT(t *testing.T) {
	ch := &Chain{
		STT:  fakeSTT{text: "darf nie transkribiert werden"},
		Gate: fakeGate{a: speakergate.Assessment{Zone: speakergate.ZoneDrop, Score: 0.02, Enrolled: true}},
	}
	out, err := ch.Process(context.Background(), wav)
	if err != nil || !out.Dropped || out.Text != "" {
		t.Fatalf("Drop muss vor der STT enden: %+v %v", out, err)
	}
}

func TestChainGateErrorBecomesMark(t *testing.T) {
	ch := &Chain{
		STT:  fakeSTT{text: "Öffne Chrome"},
		Gate: fakeGate{err: errors.New("gate down")},
	}
	out, err := ch.Process(context.Background(), wav)
	if err != nil {
		t.Fatalf("Gate-Fehler darf den Befehl nicht verlieren: %v", err)
	}
	if out.Gate.Zone != speakergate.ZoneMark || out.Text != "Öffne Chrome" {
		t.Fatalf("Gate-Fehler muss ZoneMark + Durchlauf ergeben: %+v", out)
	}
	if !out.Gate.Degraded {
		t.Fatal("Gate-Fehler muss als Degraded markiert sein (kein Dienst-Urteil)")
	}
}

func TestChainWithoutGate(t *testing.T) {
	ch := &Chain{STT: fakeSTT{text: "Öffne Chrome"}}
	out, err := ch.Process(context.Background(), wav)
	if err != nil || out.Gate.Enrolled || out.Gate.Zone != speakergate.ZonePass {
		t.Fatalf("ohne Gate: Pass ohne Enrollment erwartet: %+v %v", out, err)
	}
}
