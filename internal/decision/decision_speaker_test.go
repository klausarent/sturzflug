package decision

import "testing"

// Sprecher-Gate als Metadatum: riskant + unsichere Stimme heißt
// Confirm mit eigenem Grund; harmlos oder sichere Stimme bleibt frei.
func TestJudgeSpeakerUncertain(t *testing.T) {
	risky := Signals{Destructive: true, SpeakerUncertain: true}
	if j := Judge(risky); j.Verdict != Confirm || j.Reason != "speaker_uncertain_risky" {
		t.Fatalf("riskant+unsicher: %+v", j)
	}
	harmless := Signals{SpeakerUncertain: true}
	if j := Judge(harmless); j.Verdict != Proceed {
		t.Fatalf("harmlos+unsicher muss frei laufen: %+v", j)
	}
	sure := Signals{Destructive: true}
	if j := Judge(sure); j.Verdict != Confirm || j.Reason != "risky_action" {
		t.Fatalf("riskant ohne Gate-Signal bleibt risky_action: %+v", j)
	}
	confirmed := Signals{Destructive: true, SpeakerUncertain: true, Confirmed: true}
	if j := Judge(confirmed); j.Verdict != Proceed {
		t.Fatalf("bestätigt bleibt frei: %+v", j)
	}
	label := Signals{RiskyLabel: "Löschen", SpeakerUncertain: true}
	if j := Judge(label); j.Verdict != Confirm || j.Reason != "speaker_uncertain_risky" {
		t.Fatalf("riskantes Label+unsicher: %+v", j)
	}
}
