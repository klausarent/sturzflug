package feedback

import "testing"

func TestChannels(t *testing.T) {
	if o, tts := Channels(Both, EventQuestion); !o || !tts {
		t.Fatal("Standard: Overlay immer, Ton bei Rückfrage")
	}
	if o, tts := Channels(Both, EventInfo); !o || tts {
		t.Fatal("Info ohne Ton im Standard")
	}
	if o, tts := Channels(OverlayOnly, EventQuestion); !o || tts {
		t.Fatal("nur Overlay heißt kein TTS")
	}
	if o, tts := Channels(TTSOnly, EventDone); o || !tts {
		t.Fatal("nur TTS heißt kein Overlay")
	}
	if ParseMode("quatsch") != Both {
		t.Fatal("unbekannt = Standard both")
	}
}
