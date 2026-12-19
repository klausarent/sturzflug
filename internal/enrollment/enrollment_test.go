package enrollment

import (
	"math"
	"testing"
)

func TestCatalog100(t *testing.T) {
	cat := Catalog([]string{"notamsign", "Meoluna"})
	if len(cat) != 100 {
		t.Fatalf("5-Minuten-Liste = 100 Sätze, got %d", len(cat))
	}
	counts := map[Block]int{}
	for _, s := range cat {
		counts[s.Block]++
		if s.Text == "" {
			t.Fatal("leerer Satz")
		}
	}
	if counts[BlockA] != 40 || counts[BlockB] != 30 || counts[BlockC] != 30 {
		t.Fatalf("Blockgrößen A40/B30/C30, got %v", counts)
	}
}

func sine(n int, amp float64) []int16 {
	out := make([]int16, n)
	for i := range out {
		out[i] = int16(amp * 32767 * math.Sin(2*math.Pi*220*float64(i)/16000))
	}
	return out
}

func TestQuality(t *testing.T) {
	good := AnalyzePCM(sine(16000*2, 0.3), 16000, 8)
	if !good.OK {
		t.Fatalf("gute Aufnahme muss ok sein: %+v", good)
	}
	quiet := AnalyzePCM(sine(16000*2, 0.001), 16000, 8)
	if quiet.OK {
		t.Fatalf("zu leise muss auffallen: %+v", quiet)
	}
	hard := make([]int16, 32000)
	for i := range hard {
		hard[i] = 32767
	}
	if AnalyzePCM(hard, 16000, 8).OK {
		t.Fatal("Übersteuerung muss auffallen")
	}
	silence := AnalyzePCM(make([]int16, 32000), 16000, 8)
	if silence.OK {
		t.Fatal("Stille muss auffallen")
	}
}

func TestSessionAndSelfTest(t *testing.T) {
	s := NewSession(nil)
	next, ok := s.Next()
	if !ok || next.ID != 1 {
		t.Fatalf("Start bei Satz 1, got %+v", next)
	}
	if s.Record(1, Quality{OK: false}) {
		t.Fatal("schlechte Qualität zählt nicht")
	}
	if !s.Record(1, Quality{OK: true}) {
		t.Fatal("gute Qualität zählt")
	}
	if done, total := s.Progress(); done != 1 || total != 100 {
		t.Fatalf("Fortschritt %d/%d", done, total)
	}
	okTest, _ := SelfTest(0.5, 0.03, 0.25, 0.35, 0.15)
	if !okTest {
		t.Fatal("Selbsttest mit guten Scores muss bestehen")
	}
	okTest, reasons := SelfTest(0.5, 0.3, 0.25, 0.35, 0.15)
	if okTest || len(reasons) == 0 {
		t.Fatal("fremde Stimme über Drop-Schwelle = Selbsttest fehlgeschlagen")
	}
	if len(RecalibrationPlan()) != 10 {
		t.Fatal("Nachkalibrierung nur Text B, 10 Sätze")
	}
	if !MicChanged("Headset", 1, 16000, "Webcam Mic", 2, 48000) {
		t.Fatal("Mikrofonwechsel erkennen")
	}
}
