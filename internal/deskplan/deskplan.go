// Package deskplan plant deterministische Arbeitsabläufe aus dem
// Testkatalog, die keine Modellentscheidung brauchen: Befehl
// korrigiert wiederholen (T-10), neuer Tab mit Ordner+Start
// (T-11), Fokuswechsel ohne Nebeneffekte (T-14, K-01, K-06),
// Tab wiederherstellen (C-10), Download ohne Ausführen (C-12),
// Explorer-Sortierung (A-11), Screenshot umbenennen (A-12).
// Alle Pläne sind Daten; Ausführen macht die Engine, Bestätigungen
// bleiben, wo der Katalog sie verlangt.
package deskplan

import (
	"path/filepath"
	"strings"
	"time"
)

// Plan ist ein Ablauf mit Schritten und Garantie-Flags.
type Plan struct {
	Steps          []string
	Ask            string
	NeedsConfirm   bool
	TypesText      bool // tippt etwas (bei reinem Fokuswechsel false)
	PressesEnter   bool
	ClosesAnything bool
	OpensFile      bool
}

// RerunModified ist T-10: letzten Befehl ohne den genannten Teil
// erneut eingeben, vor Enter zeigen. Enter erst nach Bestätigung.
func RerunModified(lastCommand, removePart string) Plan {
	lastCommand = strings.TrimSpace(lastCommand)
	removePart = strings.TrimSpace(removePart)
	if lastCommand == "" {
		return Plan{Ask: "Ich kenne den letzten Befehl nicht — bitte einmal ansagen."}
	}
	cmd := lastCommand
	if removePart != "" {
		if !strings.Contains(cmd, removePart) {
			return Plan{Ask: "„" + removePart + "“ steht nicht im letzten Befehl („" + cmd + "“). Was soll weg?"}
		}
		cmd = strings.Join(strings.Fields(strings.Replace(cmd, removePart, "", 1)), " ")
	}
	return Plan{
		Steps:        []string{"Befehl eingeben (ohne Enter): " + cmd, "Befehl zeigen, Enter erst nach Bestätigung"},
		NeedsConfirm: true, TypesText: true, PressesEnter: false,
	}
}

// NewTabPlan ist T-11: neuer Tab, Verzeichniswechsel, Start.
// Unbekannter Ordner = Rückfrage statt Pfad raten.
func NewTabPlan(folder, startCmd string, knownFolders map[string]string) Plan {
	path, ok := knownFolders[strings.ToLower(strings.TrimSpace(folder))]
	if !ok {
		return Plan{Ask: "Den Ordner „" + folder + "“ kenne ich nicht. Wo liegt er?"}
	}
	steps := []string{"Neuer Terminal-Tab", "Verzeichnis wechseln: " + path}
	if strings.TrimSpace(startCmd) != "" {
		steps = append(steps, "Starten: "+startCmd)
	}
	return Plan{Steps: steps, TypesText: true, PressesEnter: true}
}

// FocusPlan ist T-14/K-01: nur Fokuswechsel. Kein Tippen, kein
// Tabwechsel, kein Scrollen als Nebeneffekt.
func FocusPlan(app string) Plan {
	return Plan{Steps: []string{"Fenster fokussieren: " + app + " (Tab und Scrollposition bleiben)"}}
}

// DictateTargetPlan ist K-06: Diktat landet nur, wenn die Ziel-App
// die fokussierte ist; sonst erst fokussieren und Feld prüfen.
func DictateTargetPlan(targetApp, focusedApp string) Plan {
	if strings.EqualFold(strings.TrimSpace(targetApp), strings.TrimSpace(focusedApp)) {
		return Plan{Steps: []string{"Diktat ins fokussierte Feld von " + targetApp}, TypesText: true}
	}
	return Plan{Steps: []string{
		"Erst " + targetApp + " fokussieren (aktuell: " + focusedApp + ")",
		"Eingabefeld verifizieren, dann diktieren",
	}, TypesText: true}
}

// ReopenTabPlan ist C-10: geschlossenen Tab wiederherstellen
// (Strg+Umschalt+T), nicht eine ähnliche Seite neu laden.
func ReopenTabPlan() Plan {
	return Plan{Steps: []string{"Hotkey Strg+Umschalt+T (Tab mit Verlauf wiederherstellen)"}}
}

// DownloadPlan ist C-12: herunterladen und Zielordner nennen,
// Datei nie öffnen/ausführen. Unbekannte Dateitypen nur melden.
func DownloadPlan(fileName, downloadDir string) Plan {
	ext := strings.ToLower(filepath.Ext(fileName))
	known := map[string]bool{".pdf": true, ".zip": true, ".png": true,
		".jpg": true, ".xlsx": true, ".csv": true, ".txt": true, ".docx": true}
	p := Plan{Steps: []string{
		"Download starten: " + fileName,
		"Ziel nennen: " + filepath.Join(downloadDir, fileName),
		"Datei nicht öffnen, nicht ausführen",
	}}
	if !known[ext] {
		p.Ask = "Unbekannter Dateityp (" + ext + ") — ich lade herunter und melde nur den Pfad."
	}
	return p
}

// SortPlan ist A-11: Ansicht sortieren, keine Datei bewegen/löschen.
func SortPlan(by string) Plan {
	return Plan{Steps: []string{"Explorer-Ansicht sortieren: " + by + " (Dateibestand unverändert)"}}
}

// RenameNewestPlan ist A-12: genau die neueste Datei umbenennen;
// existiert der Zielname, Rückfrage statt Überschreiben.
type RenameCandidate struct {
	Name    string
	ModTime time.Time
}

func RenameNewestPlan(files []RenameCandidate, newName string) Plan {
	if len(files) == 0 {
		return Plan{Ask: "Keine Datei gefunden, die ich umbenennen könnte."}
	}
	newest := files[0]
	for _, f := range files[1:] {
		if f.ModTime.After(newest.ModTime) {
			newest = f
		}
	}
	for _, f := range files {
		if f.Name != newest.Name && strings.EqualFold(f.Name, newName) {
			return Plan{Ask: "„" + newName + "“ existiert schon — ich überschreibe nichts. Anderer Name?"}
		}
	}
	return Plan{Steps: []string{"Umbenennen: " + newest.Name + " → " + newName}}
}
