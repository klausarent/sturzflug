// Package goalcheck prüft deterministisch, ob das Ziel einer Aufgabe
// auf dem Bildschirm erreicht ist — ohne Modell-Einschätzung.
//
// Hintergrund: Bisher entscheidet allein das Planer-Modell per
// Prompt-Hinweis („Ist das Ziel wirklich erreicht, antworte []“), ob
// eine Aufgabe fertig ist. Das ist genau die Stelle, an der Luno in
// Denebola-Läufen Erfolg behauptet hat, bevor das Fenster überhaupt im
// Vordergrund war. goalcheck ersetzt die Einschätzung dort, wo der
// Zielzustand maschinell prüfbar ist: Vordergrund-Prozess, Fenstertitel,
// sichtbare Elemente, exakter Text, aktive Registerkarte, URL.
//
// Das Paket ist reine Logik ohne GUI-Abhängigkeit. Die Engine baut aus
// ihrem UIA-Snapshot eine View und wertet die Erwartungen des Ziels aus.
// Drei Verdikte statt zwei: Unknown bedeutet „nicht prüfbar“ (z. B.
// Snapshot leer wegen UIPI oder abgeschnitten) — dann darf weder Erfolg
// noch Misserfolg behauptet werden.
package goalcheck

import "strings"

// Elem ist ein sichtbares Element der Bildschirm-Sicht.
type Elem struct {
	Name         string
	Role         string // UIA-Rollenname, z. B. "Edit", "Button", "TabItem"
	AutomationID string
	Selected     bool // z. B. aktive Registerkarte / gewählte Property
}

// View ist die maschinell prüfbare Sicht auf den aktuellen Bildschirm.
type View struct {
	Process     string // Vordergrund-Prozess, z. B. "EXCEL.EXE" (Prozess zählt, nicht der Titel)
	WindowTitle string
	URL         string // Adresszeilen-Wert, falls bekannt, sonst ""
	Elements    []Elem
	FocusedName string // Name des fokussierten Elements, "" wenn unbekannt
	Truncated   bool   // Snapshot wurde abgeschnitten: Abwesenheit ist nicht beweisbar
}

// Empty meldet, ob die Sicht keinerlei verwertbare Information trägt
// (0 Elemente, kein Titel, kein Prozess) — typisch für geschützte
// Fenster (UIPI), in denen UIA nichts sieht.
func (v View) Empty() bool {
	return len(v.Elements) == 0 && strings.TrimSpace(v.WindowTitle) == "" && strings.TrimSpace(v.Process) == ""
}

// Kind bezeichnet die Art einer einzelnen Erwartung.
type Kind int

const (
	// AppForeground: Der Vordergrund-Prozess ist die Ziel-App.
	AppForeground Kind = iota
	// TitleContains: Der Fenstertitel enthält den Wert.
	TitleContains
	// ElementVisible: Ein Element mit dem Wert im Namen ist sichtbar.
	ElementVisible
	// ElementGone: Kein Element mit dem Wert im Namen ist mehr sichtbar
	// (z. B. Dialog geschlossen). Bei abgeschnittenem Snapshot nicht prüfbar.
	ElementGone
	// TextExactVisible: Ein Element trägt exakt diesen Text. Bewusst kein
	// Teilwort-Treffer: „Projekt Nord“ ist nicht durch „Projektarchiv“ bewiesen.
	TextExactVisible
	// TabActive: Eine Registerkarte mit dem Wert im Namen ist die aktive.
	TabActive
	// URLContains: Die Adresszeile enthält den Wert.
	URLContains
	// FocusOn: Das fokussierte Element trägt den Wert im Namen.
	FocusOn
)

// Expect ist eine einzelne prüfbare Erwartung an den Endzustand.
type Expect struct {
	Kind  Kind
	Value string
	Role  string // optional: Element muss zusätzlich diese Rolle haben
}

// Goal ist ein Zielzustand aus Erwartungen. Alle All-Erwartungen müssen
// erfüllt sein; steht Any nicht leer, muss mindestens eine davon erfüllt
// sein. Ein Goal ohne Erwartungen ist nie „erreicht“, sondern Unknown.
type Goal struct {
	Desc string // menschenlesbar, für Log und Rückmeldung
	All  []Expect
	Any  []Expect
}

// Status ist das Verdikt der Zielprüfung.
type Status int

const (
	// Unknown: Zielzustand nicht prüfbar (zu wenig oder abgeschnittene Sicht).
	Unknown Status = iota
	// Reached: Alle Erwartungen erfüllt.
	Reached
	// NotReached: Mindestens eine Erwartung nachweislich nicht erfüllt.
	NotReached
)

func (s Status) String() string {
	switch s {
	case Reached:
		return "reached"
	case NotReached:
		return "not_reached"
	default:
		return "unknown"
	}
}

// Result ist das Ergebnis einer Zielprüfung mit Begründung je Erwartung.
type Result struct {
	Status Status
	Met    []string // erfüllte Erwartungen, menschenlesbar
	Unmet  []string // nachweislich unerfüllte Erwartungen
	Reason string   // Kurzfassung für Log/Rückmeldung
}

func fold(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func (e Expect) describe() string {
	switch e.Kind {
	case AppForeground:
		return "App im Vordergrund: " + e.Value
	case TitleContains:
		return "Titel enthält: " + e.Value
	case ElementVisible:
		return "Element sichtbar: " + e.Value
	case ElementGone:
		return "Element verschwunden: " + e.Value
	case TextExactVisible:
		return "Text exakt sichtbar: " + e.Value
	case TabActive:
		return "Tab aktiv: " + e.Value
	case URLContains:
		return "URL enthält: " + e.Value
	case FocusOn:
		return "Fokus auf: " + e.Value
	default:
		return e.Value
	}
}

// check wertet eine Erwartung aus: met, provable.
// provable=false heißt: Die Sicht reicht für einen Beweis nicht aus.
func (e Expect) check(v View) (met bool, provable bool) {
	want := fold(e.Value)
	switch e.Kind {
	case AppForeground:
		if strings.TrimSpace(v.Process) == "" {
			return false, false
		}
		got := fold(v.Process)
		got = strings.TrimSuffix(got, ".exe")
		w := strings.TrimSuffix(want, ".exe")
		return got == w, true
	case TitleContains:
		if strings.TrimSpace(v.WindowTitle) == "" {
			return false, false
		}
		return strings.Contains(fold(v.WindowTitle), want), true
	case ElementVisible, TextExactVisible, TabActive:
		for _, el := range v.Elements {
			if e.Role != "" && !strings.EqualFold(el.Role, e.Role) {
				continue
			}
			name := fold(el.Name)
			switch e.Kind {
			case ElementVisible:
				if strings.Contains(name, want) {
					return true, true
				}
			case TextExactVisible:
				if name == want {
					return true, true
				}
			case TabActive:
				if el.Selected && strings.Contains(name, want) {
					return true, true
				}
			}
		}
		// Abwesenheit ist nur ohne abgeschnittenen Snapshot ein Beweis.
		return false, !v.Truncated
	case ElementGone:
		for _, el := range v.Elements {
			if e.Role != "" && !strings.EqualFold(el.Role, e.Role) {
				continue
			}
			if strings.Contains(fold(el.Name), want) {
				return false, true // noch da: nachweislich nicht erfüllt
			}
		}
		return true, !v.Truncated
	case URLContains:
		if strings.TrimSpace(v.URL) == "" {
			return false, false
		}
		return strings.Contains(fold(v.URL), want), true
	case FocusOn:
		if strings.TrimSpace(v.FocusedName) == "" {
			return false, false
		}
		return strings.Contains(fold(v.FocusedName), want), true
	}
	return false, false
}

// Evaluate prüft ein Ziel gegen eine Bildschirm-Sicht.
func Evaluate(g Goal, v View) Result {
	if len(g.All) == 0 && len(g.Any) == 0 {
		return Result{Status: Unknown, Reason: "kein prüfbares Ziel hinterlegt"}
	}
	if v.Empty() {
		return Result{Status: Unknown, Reason: "Bildschirm nicht einsehbar (leere Sicht, z. B. geschütztes Fenster)"}
	}
	var r Result
	for _, e := range g.All {
		met, provable := e.check(v)
		switch {
		case met && provable:
			r.Met = append(r.Met, e.describe())
		case provable:
			r.Unmet = append(r.Unmet, e.describe())
		default:
			// Auch ein scheinbarer Treffer zählt ohne Beweisbarkeit
			// nicht als erfüllt (z. B. „weg“ bei abgeschnittenem Snapshot).
			r.Unmet = append(r.Unmet, e.describe()+" (nicht prüfbar)")
		}
	}
	if len(g.Any) > 0 {
		anyMet, anyProvable := false, false
		for _, e := range g.Any {
			met, provable := e.check(v)
			if met && provable {
				anyMet = true
				r.Met = append(r.Met, e.describe())
			}
			if provable {
				anyProvable = true
			}
		}
		if !anyMet {
			if anyProvable {
				r.Unmet = append(r.Unmet, "keine der Alternativ-Erwartungen erfüllt")
			} else {
				r.Unmet = append(r.Unmet, "Alternativ-Erwartungen nicht prüfbar")
			}
		}
	}
	switch {
	case len(r.Unmet) == 0:
		r.Status = Reached
		r.Reason = "alle Ziel-Erwartungen erfüllt"
	case hasProvableUnmet(r.Unmet):
		r.Status = NotReached
		r.Reason = "nicht erfüllt: " + strings.Join(provableOnly(r.Unmet), "; ")
	default:
		r.Status = Unknown
		r.Reason = "Zielzustand nicht sicher prüfbar"
	}
	return r
}

func hasProvableUnmet(unmet []string) bool {
	for _, u := range unmet {
		if !strings.Contains(u, "nicht prüfbar") && !strings.HasPrefix(u, "Alternativ-Erwartungen nicht") {
			return true
		}
	}
	return false
}

func provableOnly(unmet []string) []string {
	var out []string
	for _, u := range unmet {
		if !strings.Contains(u, "nicht prüfbar") {
			out = append(out, u)
		}
	}
	return out
}

// --- Ziel-Konstruktoren für Klaus' Alltagsaufgaben ---

// OpenApp: Eine App wurde geöffnet und ist im Vordergrund.
// Prozess zählt vor Titel — ein Chrome-Tab „Excel-Vorlagen“ ist nicht Excel.
func OpenApp(appName, process string) Goal {
	return Goal{
		Desc: appName + " geöffnet und im Vordergrund",
		All:  []Expect{{Kind: AppForeground, Value: process}},
	}
}

// TypedText: Getippter Text steht exakt sichtbar im Ziel (z. B. im Eingabefeld).
func TypedText(text string) Goal {
	return Goal{
		Desc: "Text steht im Feld: " + text,
		All:  []Expect{{Kind: TextExactVisible, Value: text}},
	}
}

// DialogClosed: Ein Dialog/Element ist verschwunden.
func DialogClosed(name string) Goal {
	return Goal{
		Desc: "Dialog geschlossen: " + name,
		All:  []Expect{{Kind: ElementGone, Value: name}},
	}
}

// TabSelected: Die Registerkarte mit dem Namen ist aktiv.
func TabSelected(name string) Goal {
	return Goal{
		Desc: "Tab aktiv: " + name,
		All:  []Expect{{Kind: TabActive, Value: name}},
	}
}

// PageLoaded: Eine Seite mit der URL ist geladen und ein Element der
// Seite ist sichtbar (gegen den bekannten GSC-Fehlermodus: Property
// gewählt gilt erst, wenn ihre Daten sichtbar sind).
func PageLoaded(urlPart, visibleText string) Goal {
	return Goal{
		Desc: "Seite geladen: " + urlPart,
		All: []Expect{
			{Kind: URLContains, Value: urlPart},
			{Kind: ElementVisible, Value: visibleText},
		},
	}
}
