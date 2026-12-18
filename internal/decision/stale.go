package decision

import (
	"errors"
	"fmt"
	"strings"
)

// DefaultTargetMaxMovePx ist die Wanderungsgrenze für ein Klickziel
// zwischen Snapshot und Ausführung. Kleine Verschiebungen (Layout,
// Scroll-Animation) sind normal und werden mit den frischen
// Koordinaten geklickt; darüber ist es vermutlich ein anderes
// Element mit gleichem Namen. Wert aus der bisherigen
// revalidateClickTarget-Logik übernommen, nicht neu gemessen.
const DefaultTargetMaxMovePx = 400

// staleJudgment prüft die Veraltet-Signale. Reihenfolge: das
// konkreteste Signal zuerst (Fenster gewechselt macht alle
// Zielangaben aus dem alten Fenster wertlos, Ziel weg ist
// aussagekräftiger als Snapshot-Alter). Der Whole-Screen-Fingerprint
// steht bewusst hinten und wird von der Engine nicht als hartes Gate
// gefüttert: Fokus-, Badge- oder Listenänderungen ändern ihn, ohne
// dass das Ziel falsch wäre (False Blocks). Die feinere Prüfung ist
// die Element-Revalidierung (TargetGone/TargetMovedPx).
func staleJudgment(s Signals) (Judgment, bool) {
	switch {
	case s.WindowChanged:
		return Judgment{
			Verdict: AbortStale, Reason: "window_changed",
			Message: "Das aktive Fenster hat gewechselt, seit ich den Bildschirm gesehen habe – der Plan passt nicht mehr dazu, ich habe nichts ausgeführt.",
		}, true
	case s.TargetGone:
		return Judgment{
			Verdict: AbortStale, Reason: "target_gone",
			Message: fmt.Sprintf("Das Ziel %sist auf dem aktuellen Bildschirm nicht mehr da – ich habe nicht geklickt.", targetPrefix(s.TargetName)),
		}, true
	case s.TargetMovedPx > targetMaxMovePx(s):
		return Judgment{
			Verdict: AbortStale, Reason: "target_moved",
			Message: fmt.Sprintf("Das Ziel %sist seit der Planung weit gewandert – ich habe nicht auf Verdacht geklickt.", targetPrefix(s.TargetName)),
		}, true
	case s.SnapshotMaxAge > 0 && s.SnapshotAge > s.SnapshotMaxAge:
		return Judgment{
			Verdict: AbortStale, Reason: "snapshot_too_old",
			Message: "Meine Ansicht des Bildschirms ist zu alt, um darauf sicher zu klicken – ich habe nichts ausgeführt.",
		}, true
	case s.PlannedFingerprint != "" && s.CurrentFingerprint != "" &&
		s.PlannedFingerprint != s.CurrentFingerprint:
		return Judgment{
			Verdict: AbortStale, Reason: "fingerprint_changed",
			Message: "Der Bildschirm hat sich seit der Planung verändert – die Grundlage ist veraltet, ich habe nichts ausgeführt.",
		}, true
	}
	return Judgment{}, false
}

func targetMaxMovePx(s Signals) int {
	if s.TargetMaxMovePx > 0 {
		return s.TargetMaxMovePx
	}
	return DefaultTargetMaxMovePx
}

func targetPrefix(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	return "„" + name + "“ "
}

// StaleError trägt ein AbortStale-Urteil als error durch die Engine,
// damit Aufrufer Grund und Meldung nicht aus Strings parsen müssen.
type StaleError struct {
	Judgment Judgment
}

func (e StaleError) Error() string {
	msg := e.Judgment.Message
	if msg == "" {
		msg = "Die Grundlage ist veraltet, ich habe nichts ausgeführt."
	}
	return fmt.Sprintf("abort_stale (%s): %s", e.Judgment.Reason, msg)
}

// AsStale meldet, ob err ein AbortStale-Abbruch ist, und liefert
// dessen Urteil (auch durch fmt.Errorf-Wrapping hindurch).
func AsStale(err error) (Judgment, bool) {
	var se StaleError
	if errors.As(err, &se) {
		return se.Judgment, true
	}
	return Judgment{}, false
}

// FirstWindowBoundOp meldet die erste Plan-Operation, die an das
// Fenster des Planungs-Snapshots gebunden ist. click_id nutzt die
// Elementtabelle des Snapshots, click_target/type/hotkey/scroll
// wirken auf das gerade aktive Fenster – bei Fensterwechsel seit der
// Planung träfen sie das falsche Fenster. open_app/open_url wechseln
// das Fenster selbst und sind nicht gebunden; sleep/reobserve wirken
// nirgends und werden übersprungen. Unbekannte Ops gelten als nicht
// gebunden (der Planer validiert sie ohnehin weg).
func FirstWindowBoundOp(ops []string) (string, bool) {
	for _, op := range ops {
		switch strings.ToLower(strings.TrimSpace(op)) {
		case "sleep", "reobserve":
			continue
		case "click_id", "click_target", "type", "hotkey", "scroll":
			return op, true
		default:
			return "", false
		}
	}
	return "", false
}
