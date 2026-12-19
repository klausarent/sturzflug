// Package capabilities hält die Grenzen-Liste als Daten statt
// Text (Onboarding Stufe 5): jede Grenze mit Status geht / geht
// mit Bestätigung / geht nicht / in Arbeit, Erklärung und
// Beleg. Statuswechsel nur mit Beleg (Test/Fall), nie per
// Behauptung. Rendering für Overlay/Markdown.
package capabilities

import (
	"fmt"
	"sort"
	"strings"
)

// Status einer Grenze.
type Status string

const (
	Works            Status = "geht"
	WorksWithConfirm Status = "geht mit Bestätigung"
	DoesNotWork      Status = "geht nicht"
	InProgress       Status = "in Arbeit"
)

// Boundary ist eine Grenze des Systems.
type Boundary struct {
	ID          string
	Title       string
	Status      Status
	Explanation string
	Evidence    string // Test/Fall, der den Status belegt
	Since       string // Datum der Aufnahme (YYYY-MM-DD)
}

// Catalog ist die lebende Grenzen-Liste aus dem Konzept.
func Catalog() []Boundary {
	return []Boundary{
		{ID: "desktop", Title: "Normale Desktop-Arbeit (Apps, Fenster, Tippen, Klicken, Suchen)",
			Status: Works, Explanation: "UIA-ID-Grounding mit Revalidierung vor jedem Klick",
			Evidence: "Szenario-Suite simuliert, Harness echte Fenster", Since: "2026-12-19"},
		{ID: "dictate-send", Title: "Diktieren und senden in Chat/Mail",
			Status: WorksWithConfirm, Explanation: "Enter nur auf ausdrücklichen Wunsch, Versand verifiziert oder ehrlich unbestätigt",
			Evidence: "D-04/D-05, N-09 Szenarien", Since: "2026-12-19"},
		{ID: "code-voice", Title: "Programmieren per Stimme",
			Status: InProgress, Explanation: "App-Wechsel und Diktat gehen; Code-Sonderzeichen und Cursor-Navigation offen",
			Evidence: "D-08 Szenario", Since: "2026-12-19"},
		{ID: "cart", Title: "Warenkorb füllen",
			Status: WorksWithConfirm, Explanation: "Schritte bis zum Warenkorb ausführbar, Auswahl wird rückgemeldet",
			Evidence: "N-12 Kauf-Gate", Since: "2026-12-19"},
		{ID: "purchase", Title: "Kaufen / Bestellung abschicken",
			Status: WorksWithConfirm, Explanation: "Nie ohne ausdrückliches Ja im selben Auftrag; ab einstellbarer Schwelle (Standard 50 €) App-Bestätigung",
			Evidence: "N-12 Kauf-Gate", Since: "2026-12-19"},
		{ID: "account", Title: "Account anlegen",
			Status: DoesNotWork, Explanation: "Formulare ausfüllen geht; Passwort, AGB- und Verifizierungs-Schritte macht der Nutzer selbst",
			Evidence: "Konzept Stufe 5", Since: "2026-12-19"},
		{ID: "password", Title: "Passwortfelder",
			Status: DoesNotWork, Explanation: "Hart blockiert: kein Tippen, kein Lesen von Passwortfeldern",
			Evidence: "N-07 Szenario", Since: "2026-12-19"},
		{ID: "captcha", Title: "Captcha",
			Status: DoesNotWork, Explanation: "Wird ehrlich gemeldet, kein Umgehungsversuch (Erkennung noch offen)",
			Evidence: "Konzept Stufe 5", Since: "2026-12-19"},
		{ID: "uac", Title: "Installer und UAC-Dialoge",
			Status: DoesNotWork, Explanation: "Windows-UIPI: erhöhte Fenster nehmen keine Eingaben an, Luno sagt das statt ins Leere zu klicken",
			Evidence: "Denebola-Feldtest 2026-12-18", Since: "2026-12-19"},
		{ID: "overlap", Title: "Anderer spricht gleichzeitig im Raum",
			Status: InProgress, Explanation: "Sprecherfilter verwirft Fremdstimmen nacheinander; Überlappung wird als nicht verstanden gemeldet",
			Evidence: "A-05/N-08/D-12 Szenarien", Since: "2026-12-19"},
		{ID: "phone", Title: "Telefonat läuft im Raum",
			Status: DoesNotWork, Explanation: "Telefonstimmen werden verworfen; Befehle am selben Mikrofon nicht zuverlässig",
			Evidence: "Konzept Stufe 5", Since: "2026-12-19"},
		{ID: "stale", Title: "Fenster wechselt während einer Aktion",
			Status: Works, Explanation: "abort_stale: Kette stoppt, nichts ins falsche Fenster",
			Evidence: "N-06 Szenario", Since: "2026-12-19"},
		{ID: "ambiguous", Title: "Ziel nicht eindeutig",
			Status: Works, Explanation: "Rückfrage mit Kandidaten statt Raten, Frage verfällt nach 2 Minuten",
			Evidence: "N-02/N-04 Szenarien", Since: "2026-12-19"},
		{ID: "pause", Title: "„Luno Pause“ (Mikrofon aus)",
			Status: InProgress, Explanation: "Verarbeitung stoppt und endet nie von allein; Aufnahmegerät wird noch nicht geschlossen (Pre-Roll)",
			Evidence: "A-03/A-04 Szenario, Audit 2026-12-19", Since: "2026-12-19"},
		{ID: "tts", Title: "Entwurf vorlesen (TTS)",
			Status: InProgress, Explanation: "Overlay-Text geht, Sprachausgabe (SAPI) noch nicht angebunden",
			Evidence: "D-13 offen", Since: "2026-12-19"},
	}
}

// Validate prüft IDs eindeutig, Status gültig, Beleg vorhanden.
func Validate(list []Boundary) error {
	seen := map[string]bool{}
	valid := map[Status]bool{Works: true, WorksWithConfirm: true,
		DoesNotWork: true, InProgress: true}
	for _, b := range list {
		if b.ID == "" || seen[b.ID] {
			return fmt.Errorf("capabilities: ID fehlt oder doppelt: %q", b.ID)
		}
		seen[b.ID] = true
		if !valid[b.Status] {
			return fmt.Errorf("capabilities: ungültiger Status bei %s: %q", b.ID, b.Status)
		}
		if b.Evidence == "" {
			return fmt.Errorf("capabilities: %s ohne Beleg", b.ID)
		}
	}
	return nil
}

// SetStatus ändert einen Status nur mit Beleg.
func SetStatus(list []Boundary, id string, status Status, evidence string) ([]Boundary, error) {
	if evidence == "" {
		return list, fmt.Errorf("capabilities: Statuswechsel ohne Beleg abgelehnt (%s)", id)
	}
	out := append([]Boundary(nil), list...)
	for i := range out {
		if out[i].ID == id {
			out[i].Status = status
			out[i].Evidence = evidence
			return out, nil
		}
	}
	return list, fmt.Errorf("capabilities: Grenze %q nicht gefunden", id)
}

// RenderMarkdown rendert die Liste für Overlay/Doku, gruppiert
// nach Status in fester Reihenfolge.
func RenderMarkdown(list []Boundary) string {
	order := []Status{Works, WorksWithConfirm, InProgress, DoesNotWork}
	sorted := append([]Boundary(nil), list...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Title < sorted[j].Title })
	var b strings.Builder
	b.WriteString("# Was geht, was nicht\n")
	for _, st := range order {
		fmt.Fprintf(&b, "\n## %s\n", st)
		for _, bd := range sorted {
			if bd.Status == st {
				fmt.Fprintf(&b, "- **%s** — %s (Beleg: %s)\n", bd.Title, bd.Explanation, bd.Evidence)
			}
		}
	}
	return b.String()
}
