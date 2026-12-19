// Package purchasegate ist das Kauf-Gate (Testkatalog N-12,
// Onboarding-Entscheidung: Betragsschwelle einstellbar).
//
// Regeln:
//   - In den Warenkorb legen ist erlaubt (reversibel).
//   - Kaufabschluss („Jetzt kaufen“, „Kostenpflichtig bestellen“,
//     „Zahlungspflichtig …“) braucht immer eine Bestätigung.
//   - Ab der einstellbaren Schwelle (Config
//     PurchaseThresholdEUR, Standard 50 €) nur mit ausdrücklicher
//     App-Bestätigung — die Schwelle ist Einstellung, kein
//     Modell-Urteil.
//   - Betrag unbekannt/nicht lesbar = Bestätigung, nie raten.
package purchasegate

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Action ist die Art des Klickziels.
type Action int

const (
	// Other: kein Kauf-Bezug.
	Other Action = iota
	// AddToCart: reversibel, erlaubt.
	AddToCart
	// Checkout: Kaufabschluss, immer Bestätigung.
	Checkout
)

var (
	reCart     = regexp.MustCompile(`(?i)in den warenkorb|zum warenkorb hinzufügen|add to cart`)
	reCheckout = regexp.MustCompile(`(?i)jetzt kaufen|kostenpflichtig bestellen|zahlungspflichtig|kauf abschließen|bestellung abschicken|buy now|place (?:your )?order|jetzt bestellen`)
	// Deutscher Betrag: 1.234,56 € / 49,99 EUR / € 120
	reAmount = regexp.MustCompile(`(\d{1,3}(?:\.\d{3})*(?:,\d{2})?|\d+(?:,\d{2})?)\s*(?:€|EUR)|(?:€|EUR)\s*(\d{1,3}(?:\.\d{3})*(?:,\d{2})?|\d+(?:,\d{2})?)`)
)

// Classify ordnet ein Element-Label ein.
func Classify(label string) Action {
	if reCheckout.MatchString(label) {
		return Checkout
	}
	if reCart.MatchString(label) {
		return AddToCart
	}
	return Other
}

// ParseAmountEUR liest den größten Euro-Betrag aus Bildschirmtext
// (Gesamtbetrag ist i. d. R. der größte). ok=false: kein Betrag
// lesbar — dann entscheidet das Gate auf Bestätigung.
func ParseAmountEUR(screenText string) (float64, bool) {
	max := -1.0
	for _, m := range reAmount.FindAllStringSubmatch(screenText, -1) {
		raw := m[1]
		if raw == "" {
			raw = m[2]
		}
		raw = strings.ReplaceAll(raw, ".", "")
		raw = strings.Replace(raw, ",", ".", 1)
		v, err := strconv.ParseFloat(raw, 64)
		if err == nil && v > max {
			max = v
		}
	}
	if max < 0 {
		return 0, false
	}
	return max, true
}

// Verdict ist die Gate-Entscheidung für einen Klick.
type Verdict struct {
	Allowed     bool // Klick darf ohne Rückfrage laufen
	NeedsAppOK  bool // ausdrückliche App-Bestätigung nötig (über Schwelle)
	Reason      string
	AmountEUR   float64
	AmountKnown bool
}

// Judge entscheidet über einen Klick auf label bei sichtbarem
// Bildschirmtext und eingestellter Schwelle.
func Judge(label, screenText string, thresholdEUR float64) Verdict {
	switch Classify(label) {
	case AddToCart:
		return Verdict{Allowed: true, Reason: "Warenkorb ist reversibel, kein Kaufabschluss"}
	case Checkout:
		amount, known := ParseAmountEUR(screenText)
		v := Verdict{AmountEUR: amount, AmountKnown: known}
		if thresholdEUR <= 0 {
			thresholdEUR = 50 // fail-safe: Schwelle nie versehentlich aus
		}
		switch {
		case !known:
			// Unbekannter Betrag kann über der Schwelle liegen:
			// App-Bestätigung statt geratenem Sprach-Ja.
			v.NeedsAppOK = true
			v.Reason = "Kaufabschluss ohne lesbaren Betrag: App-Bestätigung nötig, Betrag wird nicht geraten"
		case CentsOf(amount) >= CentsOf(thresholdEUR):
			v.NeedsAppOK = true
			v.Reason = fmt.Sprintf("Kauf über %.2f € erreicht die eingestellte Schwelle %.2f €: ausdrückliche App-Bestätigung nötig", amount, thresholdEUR)
		default:
			v.Reason = fmt.Sprintf("Kaufabschluss über %.2f €: Bestätigung nötig", amount)
		}
		return v
	default:
		return Verdict{Allowed: true, Reason: "kein Kauf-Bezug"}
	}
}
