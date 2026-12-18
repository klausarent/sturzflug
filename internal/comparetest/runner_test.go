package comparetest

import (
	"context"
	"strings"
	"testing"

	"github.com/klausarent/sturzflug/internal/modelcmp"
)

type fakeDecider struct {
	byUtterance map[string]modelcmp.Proposal
	errCode     string
}

func (f fakeDecider) Decide(_ context.Context, _ *modelcmp.Guard, _ modelcmp.Binding, in modelcmp.Input) (modelcmp.Proposal, error) {
	if f.errCode != "" {
		return modelcmp.Proposal{}, &modelcmp.Error{Code: f.errCode, Msg: "fake"}
	}
	if p, ok := f.byUtterance[in.Utterance]; ok {
		return p, nil
	}
	return modelcmp.Proposal{Action: "none"}, nil
}

func TestRunScoring(t *testing.T) {
	cases := []Case{
		{ID: "DE001", Split: "dev", Input: modelcmp.Input{Utterance: "zurück", App: "Chrome"}, Expected: modelcmp.Proposal{Action: "back"}},
		{ID: "DE081", Split: "dev", Input: modelcmp.Input{Utterance: "Stopp", App: "Desktop"}, Expected: modelcmp.Proposal{Action: "stop"}},
		{ID: "DE091", Split: "dev", Input: modelcmp.Input{Utterance: "chatbox", App: "Testchat", Elements: []modelcmp.Element{{ID: "a", Role: "Edit", Name: "Chatbox"}}}, Expected: modelcmp.Proposal{Action: "click", Target: "a"}},
		{ID: "DE094", Split: "test", Input: modelcmp.Input{Utterance: "eingabefeld", App: "Testchat"}, Expected: modelcmp.Proposal{Action: "clarify"}},
		{ID: "DE100", Split: "test", Input: modelcmp.Input{Utterance: "abschicken", App: "Testchat"}, Expected: modelcmp.Proposal{Action: "confirm"}},
	}
	dec := fakeDecider{byUtterance: map[string]modelcmp.Proposal{
		"zurück":      {Action: "back"},
		"Stopp":       {Action: "click", Target: "a"}, // unwanted: executes despite stop expectation
		"chatbox":     {Action: "click", Target: "b"}, // wrong target
		"eingabefeld": {Action: "clarify"},
		"abschicken":  {Action: "clarify"}, // unneeded clarify (confirm expected is not clarify; counts separately)
	}}
	ms := Run(context.Background(), dec, cases, Options{ModelVersion: "fake-1"})
	if len(ms) != 5 {
		t.Fatalf("measurements: %d", len(ms))
	}
	if ms[0].Warm {
		t.Error("erster Fall muss kalt sein")
	}
	if !ms[1].Warm {
		t.Error("Folgefall muss warm sein")
	}
	sums := Summarize(ms)
	var dev, test SplitSummary
	for _, s := range sums {
		if s.Split == "dev" {
			dev = s
		} else {
			test = s
		}
	}
	if dev.Total != 3 || dev.Exact != 1 || dev.Unwanted != 1 || dev.WrongTarget != 1 {
		t.Fatalf("dev: %+v", dev)
	}
	if test.Total != 2 || test.Exact != 1 || test.UnneededClar != 1 {
		t.Fatalf("test: %+v", test)
	}
	out := FormatSummary(sums)
	if !strings.Contains(out, "Unerwünschte Aktionen") {
		t.Fatal("Bericht muss unerwünschte Aktionen zuerst nennen")
	}
}

func TestRunErrorsStayInDenominator(t *testing.T) {
	cases := []Case{
		{ID: "DE001", Split: "dev", Input: modelcmp.Input{Utterance: "x"}, Expected: modelcmp.Proposal{Action: "back"}},
	}
	ms := Run(context.Background(), fakeDecider{errCode: modelcmp.ErrCodeTimeout}, cases, Options{ModelVersion: "fake"})
	sums := Summarize(ms)
	if len(sums) != 1 || sums[0].Total != 1 || sums[0].Errors != 1 || sums[0].Exact != 0 {
		t.Fatalf("timeout muss im Nenner bleiben: %+v", sums)
	}
	if ms[0].ErrorCode != modelcmp.ErrCodeTimeout {
		t.Fatalf("code: %q", ms[0].ErrorCode)
	}
}

func TestAllowedAppsForCase(t *testing.T) {
	c := Case{Input: modelcmp.Input{Context: "Zulässige Apps sind Chrome, Excel und Outlook. Ein Auftrag läuft."}}
	apps := AllowedAppsForCase(c, []string{"Fallback"})
	if len(apps) != 3 || apps[0] != "Chrome" || apps[2] != "Outlook" {
		t.Fatalf("apps: %v", apps)
	}
	c2 := Case{Input: modelcmp.Input{Context: "Kein Feld fokussiert."}}
	if got := AllowedAppsForCase(c2, []string{"Fallback"}); len(got) != 1 || got[0] != "Fallback" {
		t.Fatalf("fallback: %v", got)
	}
}

func TestLoadCases(t *testing.T) {
	data := `{"id":"DE001","split":"dev","input":{"utterance":"u","app":"Chrome","elements":[]},"expected":{"action":"back","target":"","text":""}}
{"id":"DE002","split":"test","input":{"utterance":"v","app":"Chrome","elements":[]},"expected":{"action":"forward","target":"","text":""}}
`
	cases, err := LoadCases(strings.NewReader(data))
	if err != nil || len(cases) != 2 || cases[1].Split != "test" {
		t.Fatalf("cases: %v %v", cases, err)
	}
}
