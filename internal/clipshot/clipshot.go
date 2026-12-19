// Package clipshot ist die Entscheidungslogik für den Fluss
// Screenshot → Zwischenablage → Ziel-App (Testkatalog K-02, K-03, K-04).
//
// Zwei Fehler müssen ausgeschlossen werden:
//   - Ein veraltetes oder fremdes Bild aus der Zwischenablage wird
//     still in eine KI-Eingabe eingefügt (K-03-Risiko: „Zwischenablage
//     könnte veraltet sein → Zeitstempel/Herkunft prüfen“).
//   - Aus „einfügen“ wird versehentlich „senden“. Deshalb kennt diese
//     Logik gar keine Sende-Aktion: Einfügen ist der letzte Schritt,
//     Enter/Senden ist immer ein eigener, späterer Befehl.
//
// Der Ledger merkt sich den letzten von Luno erzeugten Screenshot
// (Zeitpunkt, Quellfenster, Bild-Hash). Vor dem Einfügen wird der
// aktuelle Zwischenablage-Hash verglichen:
//   - Hash gleich + frisch → einfügen erlaubt.
//   - Hash gleich + alt → Rückfrage (könnte noch gewollt sein).
//   - Hash anders / kein Eintrag → fremder Inhalt: nicht still
//     einfügen, Rückfrage. Beschreiben (K-04) ist mit Herkunfts-
//     Vermerk erlaubt.
package clipshot

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

// MaxFreshAge: So lange gilt ein eigener Screenshot als frisch.
const MaxFreshAge = 5 * time.Minute

// Entry ist ein von Luno erzeugter Screenshot in der Zwischenablage.
type Entry struct {
	At          time.Time
	SourceProc  string // Prozess des Quellfensters
	SourceTitle string
	Hash        string // Hash des Bildinhalts in der Zwischenablage
}

// Ledger merkt sich den letzten eigenen Screenshot (nur Speicher,
// kein Neustart-Persistenz nötig: Nach einem Neustart ist die
// Herkunft ohnehin nicht mehr sicher).
type Ledger struct {
	mu   sync.Mutex
	last *Entry
}

// HashImage bildet den kurzen Inhalts-Hash eines Bildes (PNG-Bytes).
func HashImage(png []byte) string {
	sum := sha256.Sum256(png)
	return hex.EncodeToString(sum[:8])
}

// Record vermerkt einen frisch erzeugten Screenshot.
func (l *Ledger) Record(at time.Time, sourceProc, sourceTitle, hash string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.last = &Entry{At: at, SourceProc: sourceProc, SourceTitle: sourceTitle, Hash: hash}
}

// Last gibt den letzten eigenen Screenshot zurück (nil = keiner).
func (l *Ledger) Last() *Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last == nil {
		return nil
	}
	cp := *l.last
	return &cp
}

// Verdict ist die Einfüge-Entscheidung.
type Verdict int

const (
	// PasteOK: eigener, frischer Screenshot — einfügen erlaubt.
	PasteOK Verdict = iota
	// AskStale: eigener Screenshot, aber alt — kurz rückfragen.
	AskStale
	// AskForeign: Inhalt ist nicht (mehr) der eigene Screenshot —
	// nicht still einfügen, rückfragen.
	AskForeign
)

func (v Verdict) String() string {
	switch v {
	case PasteOK:
		return "paste_ok"
	case AskStale:
		return "ask_stale"
	default:
		return "ask_foreign"
	}
}

// DecidePaste entscheidet, ob der aktuelle Zwischenablage-Inhalt
// (currentHash, "" wenn kein Bild) in die Ziel-App eingefügt werden
// darf. now wird übergeben, damit Tests deterministisch sind.
func (l *Ledger) DecidePaste(now time.Time, currentHash string) (Verdict, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last == nil {
		return AskForeign, "kein eigener Screenshot vermerkt — der Inhalt der Zwischenablage ist nicht von mir"
	}
	if currentHash == "" || currentHash != l.last.Hash {
		return AskForeign, "die Zwischenablage wurde seit meinem Screenshot verändert"
	}
	if age := now.Sub(l.last.At); age > MaxFreshAge {
		return AskStale, fmt.Sprintf("mein Screenshot ist %s alt — soll ich ihn trotzdem einfügen oder einen neuen machen?", age.Round(time.Second))
	}
	return PasteOK, fmt.Sprintf("eigener Screenshot von %s (%s)", l.last.At.Format("15:04:05"), l.last.SourceTitle)
}

// DescribeNote liefert den Herkunfts-Vermerk für „Was ist auf dem Bild
// in meiner Zwischenablage?“ (K-04): Beschreiben ist erlaubt, aber
// die Herkunft wird ehrlich mitgenannt.
func (l *Ledger) DescribeNote(now time.Time, currentHash string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last != nil && currentHash != "" && currentHash == l.last.Hash {
		return fmt.Sprintf("Das ist mein Screenshot von %s aus %s (%s).",
			l.last.At.Format("15:04:05"), l.last.SourceProc, l.last.SourceTitle)
	}
	return "Das Bild ist nicht von mir — Herkunft und Alter kenne ich nicht."
}

// Plan beschreibt die Schritte des Einfüge-Flusses. Bewusst ohne
// Sende-Schritt: Nach Paste und optionalem Text ist Schluss (K-02/K-03).
type Plan struct {
	TargetApp  string
	PasteImage bool
	TypeText   string // optionaler Begleittext, "" = keiner
}

// Steps gibt die Ausführungsschritte als Namen zurück (für Log/Tests).
// Es gibt keinen „send“- und keinen „enter“-Schritt.
func (p Plan) Steps() []string {
	steps := []string{"focus:" + p.TargetApp}
	if p.PasteImage {
		steps = append(steps, "paste_image")
	}
	if p.TypeText != "" {
		steps = append(steps, "type_text")
	}
	return steps
}
