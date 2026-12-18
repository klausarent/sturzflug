//go:build windows

package win32

import "testing"

func TestToVirtualDesktopNormalizedNegativeOrigin(t *testing.T) {
	// Secondary monitor left of primary: [-1920, 0]..[3200, 2000]
	vdesk := Rect{Left: -1920, Top: 0, Right: 3200, Bottom: 2000}

	nx, ny := ToVirtualDesktopNormalized(-1920, 0, vdesk)
	if nx != 0 || ny != 0 {
		t.Fatalf("top-left of negative virtual desktop = (%d,%d), want (0,0)", nx, ny)
	}
	nx2, ny2 := ToVirtualDesktopNormalized(3199, 1999, vdesk)
	if nx2 != 65535 || ny2 != 65535 {
		t.Fatalf("bottom-right = (%d,%d), want (65535,65535)", nx2, ny2)
	}
	// Out-of-bounds clamp must never wrap around.
	nx3, ny3 := ToVirtualDesktopNormalized(-5000, 99999, vdesk)
	if nx3 != 0 || ny3 != 65535 {
		t.Fatalf("clamped OOB = (%d,%d), want (0,65535)", nx3, ny3)
	}
}

func TestWAVEncodingAndResample(t *testing.T) {
	// 48 kHz stereo -> 16 kHz mono should produce 1/3 frame count
	nFrames := 480
	raw := make([]byte, nFrames*4)
	out := convertTo16kMono(raw, 48000, 2)
	if len(out) != 160 {
		t.Fatalf("expected 160 samples after 48k->16k resample, got %d", len(out))
	}
	wav := EncodeWAV16kMono(out)
	if len(wav) != 44+len(out)*2 || string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		t.Fatalf("invalid WAV header/length: len=%d", len(wav))
	}

	// TrimSilencePCM16 should strip leading/trailing zeros while keeping padding around speech.
	padded := make([]int16, 4000)
	for i := 1800; i < 2200; i++ {
		padded[i] = 10000
	}
	trimmed := TrimSilencePCM16(padded, 0.05, 100)
	if len(trimmed) >= 1000 || len(trimmed) < 500 {
		t.Fatalf("unexpected trimmed length: %d", len(trimmed))
	}
}
