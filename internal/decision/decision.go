// Package decision ist die Decision-Lane vor jeder Ausführung: ein
// typisiertes, deterministisches Urteil aus vorhandenen Signalen —
// fertig, veraltet, blockiert, mehrdeutig, riskant oder los.
//
// Kein Modellaufruf, keine GUI, keine Seiteneffekte. Die Engine füttert
// Signale aus Referenzauflösung (conversation), Tier-0-Router (router),
// Privacy-Guard (privacy) und Schleifenwächter (loopguard); das Urteil
// entscheidet, ob ausgeführt, gefragt, bestätigt oder gestoppt wird.
// Statt bei Mehrdeutigkeit zu raten oder abzubrechen, liefert Clarify
// eine kurze deutsche Rückfrage (Clarification-Gate).
package decision

import (
	"net/url"
	"strings"
	"time"

	"github.com/klausarent/sturzflug/internal/conversation"
	"github.com/klausarent/sturzflug/internal/loopguard"
	"github.com/klausarent/sturzflug/internal/privacy"
	"github.com/klausarent/sturzflug/internal/router"
)

// Verdict ist das typisierte Urteil der Decision-Lane.
type Verdict int

const (
	// Proceed: eindeutig und nicht riskant, ausführen.
	Proceed Verdict = iota
	// Clarify: mehrdeutig, erst die Rückfrage stellen, nichts ausführen.
	Clarify
	// Confirm: riskant (Löschen/Senden/Kaufen ...), erst Bestätigung holen.
	Confirm
	// AbortStale: Grundlage veraltet (Snapshot/Fingerprint), neu beobachten.
	AbortStale
	// Abort: hart blockiert (Privacy, festgefahrene Schleife, Budget).
	Abort
	// Done: Ziel erreicht, nichts mehr ausführen.
	Done
)

func (v Verdict) String() string {
	switch v {
	case Proceed:
		return "proceed"
	case Clarify:
		return "clarify"
	case Confirm:
		return "confirm"
	case AbortStale:
		return "abort_stale"
	case Abort:
		return "abort"
	case Done:
		return "done"
	default:
		return "unknown"
	}
}

// Signals sind die Eingaben der Decision-Lane. Alle Felder optional;
// der Nullwert bedeutet „kein Einwand“ und führt zu Proceed.
type Signals struct {
	// Resolution aus conversation.ResolveReference (Mehrdeutigkeit).
	Resolution conversation.Resolution
	// Destructive/RiskyLabel: riskante Aktion aus Router bzw. UI-Label.
	Destructive bool
	RiskyLabel  string
	// Confirmed: Nutzer hat diese Aktion bereits bestätigt.
	Confirmed bool
	// Privacy aus privacy.Check (Screenshot-/Fenster-Schutz).
	Privacy privacy.Verdict
	// Loop aus loopguard (Stuck/Oszillation/Budget), nur wenn HasLoop.
	Loop    loopguard.Verdict
	HasLoop bool
	// GoalReached: Zielprüfung sagt fertig.
	GoalReached bool
	// Snapshot-Alter und Fingerprints für die Veraltet-Prüfung.
	// SnapshotMaxAge <= 0 schaltet die Altersprüfung ab; leere
	// Fingerprints schalten den Abgleich ab.
	SnapshotAge        time.Duration
	SnapshotMaxAge     time.Duration
	PlannedFingerprint string
	CurrentFingerprint string
	// WindowChanged: Das aktive Fenster ist nicht mehr das des
	// Snapshots (Engine vergleicht HWNDs; unbekannt/0 zählt nicht
	// als Wechsel, sonst False Blocks bei flakiger Abfrage).
	WindowChanged bool
	// TargetGone/TargetMovedPx aus der Element-Revalidierung kurz
	// vor Mouse-Down: Ziel im frischen Snapshot weg oder um so viele
	// Pixel gewandert. TargetMaxMovePx <= 0 heißt Default (400).
	TargetName      string
	TargetGone      bool
	TargetMovedPx   int
	TargetMaxMovePx int
	// SpeakerUncertain: Das Sprecher-Gate (lokaler Sprachpfad) hat
	// die Stimme nicht sicher als Nutzer erkannt (Zone „mark“).
	// Wirkung: Riskante Aktionen brauchen eine Bestätigung, normale
	// laufen weiter — das Gate darf Befehle nie hart verlieren.
	SpeakerUncertain bool
}

// Judgment ist Urteil plus maschinenlesbarer Grund und, wo nötig,
// die fertige deutsche Rückfrage an den Nutzer.
type Judgment struct {
	Verdict  Verdict
	Reason   string // stabiler Code, z. B. "ambiguous_reference"
	Question string // nur bei Clarify/Confirm gesetzt
	Message  string // deutsche Meldung an den Nutzer, bei AbortStale gesetzt
}

// Judge bildet das Urteil. Reihenfolge ist Absicht:
//  1. Done schlägt alles — ist das Ziel erreicht, wird nichts ausgeführt,
//     auch keine riskante oder mehrdeutige Restaktion.
//  2. AbortStale vor Clarify/Confirm: Eine Rückfrage oder Bestätigung auf
//     veralteter Grundlage wäre selbst falsch; erst neu beobachten.
//  3. Abort (Privacy/Schleife) vor Fragen: Blockiertes wird nicht erfragt.
//  4. Clarify vor Confirm: Erst klären, was gemeint ist, dann bestätigen
//     lassen, was es tut.
//  5. Confirm nur für Riskantes ohne vorliegende Bestätigung.
func Judge(s Signals) Judgment {
	if s.GoalReached {
		return Judgment{Verdict: Done, Reason: "goal_reached"}
	}
	if j, stale := staleJudgment(s); stale {
		return j
	}
	if s.Privacy.Blocked {
		return Judgment{Verdict: Abort, Reason: "privacy_blocked"}
	}
	if s.HasLoop {
		switch s.Loop {
		case loopguard.Stuck:
			return Judgment{Verdict: Abort, Reason: "loop_stuck"}
		case loopguard.Oscillation:
			return Judgment{Verdict: Abort, Reason: "loop_oscillation"}
		case loopguard.BudgetExhausted:
			return Judgment{Verdict: Abort, Reason: "loop_budget_exhausted"}
		}
	}
	if s.Resolution.Kind == conversation.ResolutionAmbiguous {
		q := strings.TrimSpace(s.Resolution.Question)
		if q == "" {
			q = "Was genau meinst du?"
		}
		return Judgment{Verdict: Clarify, Reason: "ambiguous_reference", Question: q}
	}
	if s.SpeakerUncertain && (s.Destructive || RiskyLabel(s.RiskyLabel)) && !s.Confirmed {
		return Judgment{
			Verdict:  Confirm,
			Reason:   "speaker_uncertain_risky",
			Question: "Ich bin nicht sicher, dass du das warst. Sag „ja“ zum Ausführen.",
		}
	}
	if (s.Destructive || RiskyLabel(s.RiskyLabel)) && !s.Confirmed {
		return Judgment{
			Verdict:  Confirm,
			Reason:   "risky_action",
			Question: "Das ist eine kritische Aktion. Sag „ja“ zum Ausführen.",
		}
	}
	return Judgment{Verdict: Proceed, Reason: "clear"}
}

// FromDecision übernimmt die Risiko-Signale einer Tier-0-Entscheidung.
func FromDecision(dec router.Decision) Signals {
	return Signals{
		Destructive: dec.Destructive,
		RiskyLabel:  dec.VisualTarget,
		Confirmed:   dec.Confirmed,
	}
}

// JudgeEmptyPlan übersetzt loopguard.EmptyPlanAfterAction: Der erste
// leere Plan nach Aktionen heißt Zielprüfung (Proceed), erst der
// zweite wird als Done akzeptiert.
func JudgeEmptyPlan(retry bool) Judgment {
	if retry {
		return Judgment{Verdict: Proceed, Reason: "goal_check_required"}
	}
	return Judgment{Verdict: Done, Reason: "goal_reached_after_check"}
}

// Verbformen statt Stämme, damit Labels wie „Sender“ oder „Kaufhaus“
// keine Bestätigung auslösen.
var riskyLabelHints = []string{
	"löschen", "lösche", "entfernen", "entferne", "formatieren",
	"deinstallieren", "senden", "absenden", "abschicken", "überweisen",
	"kaufen", "bestellen", "kündigen", "herunterfahren", "ausschalten",
	"archivieren", "delete", "remove", "buy now", "archive",
}

// RiskyLabel meldet, ob ein UI-Label eine riskante Aktion bezeichnet.
// Bewusst nur für ausführbare Ziele (Klick-Labels), nicht für freie
// Äußerungen: „such nach Löschkonzept“ darf keine Bestätigung auslösen.
func RiskyLabel(label string) bool {
	l := strings.ToLower(strings.TrimSpace(label))
	if l == "" {
		return false
	}
	for _, h := range riskyLabelHints {
		if strings.Contains(l, h) {
			return true
		}
	}
	return false
}

var referenceWords = map[string]bool{
	"nochmal": true, "erneut": true, "wiederholen": true, "dasselbe": true,
	"das": true, "dies": true, "dieses": true, "dort": true, "dahin": true,
	"da": true, "daran": true, "darauf": true,
}

// referenceStopwords: alles, was in einer reinen Folge-Äußerung stehen
// darf, ohne ein eigenes Ziel zu nennen (Verben, Präpositionen, Füller).
// Ein Inhaltswort („Suchfeld“, „Fenster“) heißt: explizites Ziel, kein Gate.
var referenceStopwords = map[string]bool{
	"klick": true, "klicke": true, "drück": true, "drücke": true,
	"schließ": true, "schließe": true, "mach": true, "mache": true,
	"öffne": true, "öffnen": true, "zeig": true, "zeige": true,
	"such": true, "suche": true, "starte": true, "spiel": true,
	"spiele": true, "weiter": true, "zu": true, "auf": true, "in": true,
	"ins": true, "an": true, "noch": true, "einmal": true, "gleiche": true,
	"bitte": true, "mal": true, "jetzt": true, "mir": true, "wieder": true,
}

// LooksLikeReference begrenzt das Clarification-Gate auf kurze
// Folge-Äußerungen („nochmal“, „schließ das“, „mach das nochmal“).
// Lange frische Befehle, die zufällig „das“ enthalten, laufen nie
// durch die Referenzauflösung und werden nicht gekapert.
func LooksLikeReference(utterance string) bool {
	fields := strings.Fields(strings.ToLower(strings.Trim(utterance, ".!?,;:\"'„“")))
	if len(fields) == 0 || len(fields) > 4 {
		return false
	}
	hasReference := false
	for _, f := range fields {
		w := strings.Trim(f, ".!?,;:\"'„“")
		if referenceWords[w] {
			hasReference = true
			continue
		}
		if !referenceStopwords[w] {
			return false // explizites Ziel genannt, kein Gate
		}
	}
	joined := strings.Join(fields, " ")
	return hasReference || strings.Contains(joined, "noch einmal")
}

// RepeatDecision rekonstruiert die letzte Aktion aus einer
// ResolutionRepeat als ausführbare Tier-0-Entscheidung, ohne
// Modellaufruf. ok=false, wenn die letzte Aktion nichts
// Wiederholbares hergibt (dann greift der normale Router, z. B.
// Strg+Y für „nochmal“ im Editor). Eine wiederholte riskante Aktion
// bleibt riskant und läuft erneut durch das Confirm-Gate.
func RepeatDecision(res conversation.Resolution) (router.Decision, bool) {
	if res.Kind != conversation.ResolutionRepeat || res.LastTurn == nil {
		return router.Decision{}, false
	}
	last := res.LastTurn
	switch {
	case res.URL != "":
		return router.Decision{
			Kind: router.ActionOpenURL, URL: res.URL,
			SearchQuery: res.Query, Reason: "Wiederholung: letzte Webseite/Suche",
		}, true
	case res.App != "" && res.Query != "":
		return router.Decision{
			Kind: router.ActionInAppSearch, AppName: res.App,
			SearchQuery: res.Query, Reason: "Wiederholung: letzte App-Suche",
		}, true
	case res.Query != "":
		return router.Decision{
			Kind: router.ActionOpenURL, SearchQuery: res.Query,
			URL:    "https://www.google.de/search?q=" + url.QueryEscape(res.Query),
			Reason: "Wiederholung: letzte Suche",
		}, true
	case res.App != "":
		return router.Decision{
			Kind: router.ActionOpenApp, AppName: res.App,
			Reason: "Wiederholung: letzte App",
		}, true
	case res.Target != "":
		return router.Decision{
			Kind: router.ActionClickTarget, ClickButton: "left",
			VisualTarget: res.Target,
			Destructive:  RiskyLabel(res.Target) || RiskyLabel(last.Utterance),
			Reason:       "Wiederholung: letztes Klickziel",
		}, true
	}
	return router.Decision{}, false
}
