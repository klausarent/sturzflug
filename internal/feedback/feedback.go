// Package feedback ist die Kanal-Policy für Rückmeldungen
// (Onboarding-Entscheidung: TTS optional, Overlay und Sprache
// beide angeboten). Standard: Overlay immer, Ton bei Rückfragen.
// Die SAPI-Anbindung selbst ist Windows-Seite; hier entscheidet
// nur die Policy, welcher Kanal ein Ereignis bekommt.
package feedback

import "strings"

// Mode ist die Nutzereinstellung.
type Mode string

const (
	OverlayOnly Mode = "overlay"
	TTSOnly     Mode = "tts"
	Both        Mode = "both" // Standard: Overlay immer, Ton bei Rückfragen
)

// ParseMode normalisiert Config-Werte; unbekannt = Both (Standard).
func ParseMode(s string) Mode {
	switch Mode(strings.ToLower(strings.TrimSpace(s))) {
	case OverlayOnly, TTSOnly, Both:
		return Mode(strings.ToLower(strings.TrimSpace(s)))
	}
	return Both
}

// Event ist eine Rückmeldung an den Nutzer.
type Event string

const (
	EventInfo     Event = "info"
	EventQuestion Event = "question" // Rückfrage, braucht Antwort
	EventConfirm  Event = "confirm"  // Bestätigung nötig
	EventError    Event = "error"
	EventDone     Event = "done"
)

// Channels entscheidet Overlay/TTS für ein Ereignis.
func Channels(mode Mode, ev Event) (overlay, tts bool) {
	switch mode {
	case OverlayOnly:
		return true, false
	case TTSOnly:
		return false, true
	default: // Both
		// Ton nur, wo Klaus reagieren muss oder etwas schiefging,
		// damit Rückfragen auch ohne Blick auf den Bildschirm gehen.
		return true, ev == EventQuestion || ev == EventConfirm || ev == EventError
	}
}
