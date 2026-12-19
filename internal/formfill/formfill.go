// Package formfill ordnet diktierte Werte Formularfeldern zu
// (Testkatalog C-07): Feld-Verwechslung ist der Fehlermodus, also
// wird nur bei eindeutiger Zuordnung gefüllt. Absenden ist nie
// Teil des Plans (eigener, bestätigter Schritt), Passwortfelder
// werden hart verweigert (N-07). Reine Logik.
package formfill

import "strings"

// Field ist ein sichtbares Formularfeld.
type Field struct {
	Label    string
	Password bool
}

// Assignment ist eine eindeutige Wert→Feld-Zuordnung.
type Assignment struct {
	FieldIndex int
	Label      string
	Value      string
}

// Result: Assignments füllen, Problems vorher rückfragen.
// Submit ist immer false — Absenden entscheidet die Engine mit
// Bestätigung, nie dieses Paket.
type Result struct {
	Assignments []Assignment
	Problems    []string
	Submit      bool
}

func fold(s string) string {
	r := strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss",
		"-", " ", "_", " ")
	return strings.Join(strings.Fields(r.Replace(strings.ToLower(s))), " ")
}

// synonyms: diktierter Schlüssel → Label-Teile, die als Treffer zählen.
var synonyms = map[string][]string{
	"name":      {"name"},
	"vorname":   {"vorname", "first name"},
	"nachname":  {"nachname", "last name", "familienname"},
	"email":     {"e mail", "email", "mail"},
	"telefon":   {"telefon", "phone", "handy", "mobil"},
	"firma":     {"firma", "unternehmen", "company"},
	"strasse":   {"strasse", "straße", "adresse", "address"},
	"plz":       {"plz", "postleitzahl", "zip"},
	"ort":       {"ort", "stadt", "city"},
	"nachricht": {"nachricht", "message", "kommentar", "anliegen"},
	"betreff":   {"betreff", "subject", "thema"},
}

// Assign ordnet Werte (Schlüssel wie diktiert, z. B. „E-Mail“)
// den Feldern zu. Mehrdeutig oder nicht gefunden = Problem,
// keine Zuordnung. Ein Feld bekommt höchstens einen Wert.
func Assign(fields []Field, values map[string]string) Result {
	res := Result{Submit: false}
	used := map[int]bool{}
	// Stabile Reihenfolge der Schlüssel für reproduzierbare Pläne.
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sortStrings(keys)
	for _, key := range keys {
		value := values[key]
		fk := fold(key)
		needles := synonyms[strings.ReplaceAll(fk, " ", "")]
		if needles == nil {
			needles = []string{fk}
		}
		var matches []int
		for i, f := range fields {
			if used[i] {
				continue
			}
			fl := fold(f.Label)
			for _, n := range needles {
				if strings.Contains(fl, fold(n)) {
					matches = append(matches, i)
					break
				}
			}
		}
		switch {
		case len(matches) == 0:
			res.Problems = append(res.Problems,
				"Kein Feld für „"+key+"“ gefunden — Wert nicht eingetragen.")
		case len(matches) > 1:
			var labels []string
			for _, i := range matches {
				labels = append(labels, fields[i].Label)
			}
			res.Problems = append(res.Problems,
				"„"+key+"“ passt auf mehrere Felder ("+strings.Join(labels, ", ")+
					") — bitte sagen, welches.")
		case fields[matches[0]].Password:
			res.Problems = append(res.Problems,
				"„"+fields[matches[0]].Label+"“ ist ein Passwortfeld — das fülle ich nicht aus.")
		default:
			used[matches[0]] = true
			res.Assignments = append(res.Assignments, Assignment{
				FieldIndex: matches[0], Label: fields[matches[0]].Label, Value: value})
		}
	}
	return res
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
