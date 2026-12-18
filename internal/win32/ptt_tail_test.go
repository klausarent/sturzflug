//go:build windows

package win32

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestEndPTTTiming(t *testing.T) {
	for _, c := range []struct {
		name             string
		amplitude, tail  int16
		fresh, replace   bool
		configured, want int
	}{
		{"quiet and fresh", 3000, 10, true, false, 250, 80},
		{"trailing speech", 3000, 600, true, false, 250, 250},
		{"last block missing", 3000, 10, false, false, 250, 250},
		{"quiet speaker", 400, 5, true, false, 250, 250},
		{"custom short tail", 3000, 10, true, false, 55, 55},
		{"new PTT session", 3000, 10, true, true, 250, 250},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := NewAudioRecorder(-1)
				id := a.BeginPTT()
				pcm := make([]int16, 16000)
				for i := 0; i < 12000; i += 2 {
					pcm[i] = c.amplitude
				}
				a.ingestSamples(pcm)
				if c.fresh {
					time.AfterFunc(30*time.Millisecond, func() {
						if c.replace {
							a.BeginPTT()
						}
						buf := make([]int16, 640)
						buf[350] = c.tail
						a.ingestSamples(buf)
					})
				}
				start := time.Now()
				wav, _, _, err := a.EndPTT(id, c.configured)
				if elapsed := time.Since(start); elapsed != time.Duration(c.want)*time.Millisecond {
					t.Errorf("want %d ms, got %v", c.want, elapsed)
				}
				if c.replace {
					if err == nil || !a.recording {
						t.Fatal("overrode a newer recording")
					}
				} else if err != nil || len(wav) <= 44 {
					t.Fatalf("no audio: %v", err)
				}
			})
		})
	}
}
