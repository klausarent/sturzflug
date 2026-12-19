package scenarios

// Katalog-Szenarien der Nachtarbeit 2026-12-19: Kernfälle aus dem
// Luno-Testkatalog (~/workspace/luno-testkatalog.md) gegen die echten
// neuen Pakete dictation, goalcheck, chromeprofile und clipshot.
// Nur die Umgebung ist simuliert; die Logik ist die Produktlogik.

import (
	"strings"
	"time"

	"github.com/klausarent/sturzflug/internal/chromeprofile"
	"github.com/klausarent/sturzflug/internal/clipshot"
	"github.com/klausarent/sturzflug/internal/dictation"
	"github.com/klausarent/sturzflug/internal/goalcheck"
)

func scenarioCatalogNight() []Result {
	var out []Result

	// T-05: Diktat mit Befehlswörtern — alles Text, 0 Aktionen.
	var ses dictation.Session
	ses.Start("Claude")
	evs := ses.Feed("Öffne bitte die Datei und drücke Enter, dann lösche die alte Version")
	onlyText := len(evs) == 1 && evs[0].Kind == dictation.TextAdded && ses.Active()
	out = append(out, check("kat-t05-dictation-no-commands",
		"T-05 Diktat mit Befehlswörtern bleibt Text",
		onlyText && strings.Contains(ses.Text(), "lösche"),
		"0 ausgelöste Aktionen, Text vollständig"))

	// T-06: Stopp + letzten Satz streichen (eigene Sitzung).
	var sesT06 dictation.Session
	sesT06.Start("Claude")
	sesT06.Feed("Erster Satz bleibt.")
	sesT06.Feed("Zweiter Satz ist falsch.")
	evs = sesT06.Feed("Stopp. Den letzten Satz streichen.")
	out = append(out, check("kat-t06-stop-remove-sentence",
		"T-06 Stopp streicht nur den letzten Satz",
		len(evs) == 2 && sesT06.Text() == "Erster Satz bleibt." && !sesT06.Active(),
		sesT06.Text()))

	// T-07: Verwerfen leert alles, ohne Rückfrage-Ereignis.
	var ses2 dictation.Session
	ses2.Start("Codex")
	ses2.Feed("Nur ein Entwurf")
	evs = ses2.Feed("Abbruch, alles verwerfen.")
	out = append(out, check("kat-t07-discard",
		"T-07 Verwerfen wirkt sofort und vollständig",
		len(evs) == 1 && evs[0].Kind == dictation.Discarded && ses2.Text() == "",
		""))

	// C-03/GoalReached: Property gilt erst mit URL + sichtbarem Inhalt.
	half := goalcheck.View{
		Process:  "chrome.exe",
		URL:      "https://search.google.com/search-console?resource_id=rueckenwind",
		Elements: []goalcheck.Elem{{Name: "Übersicht", Role: "Text"}},
	}
	full := half
	full.Elements = append(full.Elements, goalcheck.Elem{Name: "Leistung", Role: "Text"})
	out = append(out, check("kat-c03-property-goal",
		"C-03 Property-Wechsel erst mit Daten sichtbar erreicht",
		goalcheck.Evaluate(goalcheck.PageLoaded("rueckenwind", "Leistung"), half).Status == goalcheck.NotReached &&
			goalcheck.Evaluate(goalcheck.PageLoaded("rueckenwind", "Leistung"), full).Status == goalcheck.Reached,
		""))

	// GoalReached: Chrome-Tab „Excel-Vorlagen“ ist nicht Excel.
	tabView := goalcheck.View{Process: "chrome.exe", WindowTitle: "Excel-Vorlagen - Google Chrome"}
	out = append(out, check("kat-goal-process-before-title",
		"Zielprüfung: Prozess schlägt Titel (Excel-Tab ≠ Excel)",
		goalcheck.Evaluate(goalcheck.OpenApp("Excel", "EXCEL.EXE"), tabView).Status == goalcheck.NotReached,
		""))

	// C-01/C-02/N-01: Profil-Zuordnung exakt, unbekannt ohne Raten,
	// Konflikt bei falschem aktivem Profil.
	store, _ := chromeprofile.Load("")
	if store == nil {
		store = &chromeprofile.Store{}
	}
	store.Learn("notamsign", chromeprofile.Profile{Dir: "Profile 1", Label: "Arbeit"})
	exact := store.Resolve("notamsign")
	unknown := store.Resolve("gibtsnicht")
	conflict := store.Conflict("notamsign", "Profile 3")
	out = append(out, check("kat-c01-c02-n01-profiles",
		"C-01/C-02/N-01 Profil: exakt, unbekannt ohne Raten, Konflikt erkannt",
		exact.Resolution == chromeprofile.Exact &&
			unknown.Resolution == chromeprofile.Unknown && unknown.Mapping == nil &&
			conflict != nil,
		""))

	// K-02/K-03: Einfügen nur bei eigenem frischem Screenshot; der
	// Fluss endet ohne Senden.
	var led clipshot.Ledger
	now := time.Date(2026, 12, 19, 3, 0, 0, 0, time.Local)
	led.Record(now, "Code.exe", "Fehler in main.go", "hash1")
	fresh, _ := led.DecidePaste(now.Add(time.Minute), "hash1")
	foreign, _ := led.DecidePaste(now.Add(time.Minute), "hash2")
	steps := clipshot.Plan{TargetApp: "Codex", PasteImage: true, TypeText: "Was ist falsch?"}.Steps()
	noSend := true
	for _, s := range steps {
		if strings.Contains(s, "send") || strings.Contains(s, "enter") {
			noSend = false
		}
	}
	out = append(out, check("kat-k02-k03-clipshot",
		"K-02/K-03 Screenshot: frisch/eigen ok, fremd blockiert, kein Senden im Fluss",
		fresh == clipshot.PasteOK && foreign == clipshot.AskForeign && noSend,
		""))
	return out
}
