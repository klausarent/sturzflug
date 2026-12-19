package wavtest

import "testing"

// Property: DecodeWAV darf bei beliebigen Bytes nie panicken und
// bei Erfolg immer 16 kHz mono mit Peak ≤ 1 liefern.
func FuzzDecodeWAVNeverPanics(f *testing.F) {
	f.Add(EncodeWAV16kMono([]int16{0, 100, -100, 32000}))
	f.Add([]byte("RIFF....WAVEfmt "))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		a, err := DecodeWAV(data)
		if err != nil {
			return
		}
		if a.Rate != TargetRate || a.Channels != 1 || a.Peak > 1.0 || len(a.Samples) == 0 {
			t.Fatalf("ungültiges Audio: %+v", a)
		}
		// Roundtrip muss wieder dekodierbar sein.
		if _, err := DecodeWAV(EncodeWAV16kMono(a.Samples)); err != nil {
			t.Fatalf("Roundtrip fehlgeschlagen: %v", err)
		}
	})
}
