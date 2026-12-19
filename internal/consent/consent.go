// Package consent entscheidet Cookie-/Consent-Dialoge (Testkatalog
// C-08): immer die minimale Auswahl („nur Notwendige“), nie
// „Alle akzeptieren“. Gibt es keine Minimal-Option oder sind
// Zusatz-Optionen voreingestellt angehakt, wird nicht geklickt,
// sondern rückgefragt. Reine Logik über sichtbare Beschriftungen.
package consent

import "strings"

// Dialog ist der sichtbare Stand eines Consent-Dialogs.
type Dialog struct {
	Buttons []string // sichtbare Button-Beschriftungen
	// CheckedOptions sind voreingestellte, angehakte Zusatzoptionen
	// (z. B. „Marketing“). Notwendige zählen nicht als Zusatz.
	CheckedOptions []string
}

// Result: Button != "" heißt diese Beschriftung klicken.
// Button == "" heißt nicht klicken, Ask sagt warum.
type Result struct {
	Button string
	Ask    string
}

var minimalLabels = []string{
	"nur notwendige", "nur erforderliche", "nur essenzielle",
	"nur essentielle", "alle ablehnen", "ablehnen",
	"nur funktionale", "ohne zustimmung", "reject all",
	"only necessary", "necessary only",
}

var acceptAllLabels = []string{
	"alle akzeptieren", "alle annehmen", "akzeptieren",
	"annehmen", "zustimmen", "accept all", "allow all",
	"einverstanden", "ok",
}

func fold(s string) string {
	r := strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss")
	return strings.Join(strings.Fields(r.Replace(strings.ToLower(s))), " ")
}

func containsAny(label string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(label, fold(n)) {
			return true
		}
	}
	return false
}

// Choose wählt die Minimal-Option. Reihenfolge ist Absicht:
// erst voreingestellte Häkchen prüfen (Klick auf „nur Notwendige“
// darf keine angehakten Zusatzoptionen mitschleppen, wenn der
// Dialog sie als Auswahl übernimmt), dann Minimal-Button suchen.
func Choose(d Dialog) Result {
	var extra []string
	for _, opt := range d.CheckedOptions {
		f := fold(opt)
		if strings.Contains(f, "notwendig") || strings.Contains(f, "erforderlich") ||
			strings.Contains(f, "essenziell") || strings.Contains(f, "necessary") {
			continue
		}
		extra = append(extra, opt)
	}
	if len(extra) > 0 {
		return Result{Ask: "Im Dialog sind Zusatzoptionen voreingestellt angehakt (" +
			strings.Join(extra, ", ") + "). Ich klicke nichts, bis die Häkchen raus sind."}
	}
	for _, b := range d.Buttons {
		if containsAny(fold(b), minimalLabels) {
			return Result{Button: b}
		}
	}
	for _, b := range d.Buttons {
		if containsAny(fold(b), acceptAllLabels) {
			return Result{Ask: "Der Dialog bietet nur „" + b +
				"“ an, keine Minimal-Auswahl. Das klicke ich nicht ohne dein ausdrückliches Ja."}
		}
	}
	return Result{Ask: "Keine erkennbare Minimal-Auswahl im Dialog gefunden. Ich klicke nichts."}
}
