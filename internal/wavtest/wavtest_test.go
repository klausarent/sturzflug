package wavtest

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func makeWAV(rate, channels int, frames [][2]int16) []byte {
	dataLen := len(frames) * channels * 2
	out := make([]byte, 44+dataLen)
	copy(out[0:], "RIFF")
	binary.LittleEndian.PutUint32(out[4:], uint32(36+dataLen))
	copy(out[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(out[16:], 16)
	binary.LittleEndian.PutUint16(out[20:], 1)
	binary.LittleEndian.PutUint16(out[22:], uint16(channels))
	binary.LittleEndian.PutUint32(out[24:], uint32(rate))
	binary.LittleEndian.PutUint32(out[28:], uint32(rate*channels*2))
	binary.LittleEndian.PutUint16(out[32:], uint16(channels*2))
	binary.LittleEndian.PutUint16(out[34:], 16)
	copy(out[36:], "data")
	binary.LittleEndian.PutUint32(out[40:], uint32(dataLen))
	for i, f := range frames {
		for c := 0; c < channels; c++ {
			binary.LittleEndian.PutUint16(out[44+(i*channels+c)*2:], uint16(f[c]))
		}
	}
	return out
}

func TestDecode16kMonoRoundtrip(t *testing.T) {
	samples := []int16{0, 1000, -1000, 16000, -16000}
	a, err := DecodeWAV(EncodeWAV16kMono(samples))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Samples) != len(samples) || a.Rate != 16000 || a.Channels != 1 {
		t.Fatalf("Roundtrip falsch: %+v", a)
	}
	for i, s := range samples {
		if a.Samples[i] != s {
			t.Fatalf("Sample %d: %d statt %d", i, a.Samples[i], s)
		}
	}
	if math.Abs(a.Peak-16000.0/32768.0) > 0.001 {
		t.Fatalf("Peak falsch: %f", a.Peak)
	}
}

func TestDecodeStereo48kResamples(t *testing.T) {
	frames := make([][2]int16, 48000) // 1 s stereo 48 kHz
	for i := range frames {
		frames[i] = [2]int16{2000, 4000}
	}
	a, err := DecodeWAV(makeWAV(48000, 2, frames))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Samples) != 16000 {
		t.Fatalf("1 s muss 16000 Samples geben, got %d", len(a.Samples))
	}
	if a.Samples[100] != 3000 { // Mittel aus L/R
		t.Fatalf("Stereo-Mittel falsch: %d", a.Samples[100])
	}
	if math.Abs(a.DurSec-1.0) > 0.001 {
		t.Fatalf("Dauer falsch: %f", a.DurSec)
	}
}

func TestDecodeRejectsNonPCM16(t *testing.T) {
	wav := makeWAV(16000, 1, [][2]int16{{1, 0}})
	binary.LittleEndian.PutUint16(wav[34:], 8) // 8 Bit
	if _, err := DecodeWAV(wav); err == nil {
		t.Fatal("8-Bit muss ehrlich abgelehnt werden")
	}
	if _, err := DecodeWAV([]byte("kein wav")); err == nil {
		t.Fatal("Nicht-WAV muss abgelehnt werden")
	}
}

func TestLoadCasesAndPlanRuns(t *testing.T) {
	dir := t.TempDir()
	for _, id := range []string{"T-06", "T-05"} {
		if err := os.WriteFile(filepath.Join(dir, id+".wav"), EncodeWAV16kMono([]int16{1}), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "T-05.txt"), []byte("Luno, öffne das Terminal."), 0o644); err != nil {
		t.Fatal(err)
	}
	cases, err := LoadCases(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) != 2 || cases[0].ID != "T-05" || cases[0].Expected != "Luno, öffne das Terminal." || cases[1].Expected != "" {
		t.Fatalf("Cases falsch: %+v", cases)
	}
	runs := PlanRuns(cases, 3)
	if len(runs) != 6 || runs[0].Index != 1 || runs[2].Index != 3 || runs[3].Case.ID != "T-06" {
		t.Fatalf("3×-Plan falsch: %+v", runs)
	}
	if _, err := LoadCases(t.TempDir()); err == nil {
		t.Fatal("leerer Ordner muss Fehler sein")
	}
}

func TestWordErrorRate(t *testing.T) {
	if wer := WordErrorRate("Luno, öffne das Terminal.", "luno öffne das terminal"); wer != 0 {
		t.Fatalf("gefaltet gleich muss WER 0 sein: %f", wer)
	}
	if wer := WordErrorRate("öffne das Terminal", "öffne den Terminal"); math.Abs(wer-1.0/3.0) > 0.001 {
		t.Fatalf("1 von 3 falsch muss WER 0.33 sein: %f", wer)
	}
	if wer := WordErrorRate("", "irgendwas"); wer != 0 {
		t.Fatalf("ohne Soll kein WER: %f", wer)
	}
}
