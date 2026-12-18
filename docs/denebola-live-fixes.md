# Denebola-Live-Fixes (Feldtest 2026-12-18, Gemini Live)

Gut lief: Excel + neue Arbeitsmappe als 2-Klick-Kette, „noch mal“
per Ctrl+N, Chrome/Google, Search Console, Leistung. Klicks
84–248 ms, observe 24–80 ms, abort_stale und Maus-Übernahme griffen.

## Fehlerbilder und Fixes

1. **GSC Property-Suche (Endlosschleife).** Suchfeld (Edit,
   384,362) und Property-Toggle (Button, 388,362) waren für das
   Modell nicht unterscheidbar: Die Elementliste zeigte weder
   Koordinaten noch Eingabefeld-Semantik. `replace_previous`
   löschte nur den zuletzt getippten Text per Backspace („Ru“
   blieb stehen), getippt wurde auch bei Button-Fokus in die
   geschlossene Liste.
   - Snapshot zeigt jetzt Rolle, Koordinaten und
     `[EINGABEFELD: hier hineinklicken, dann type_text]`, plus
     `ACHTUNG nahe Ziele` für Rollenpaare ≤16 px Abstand.
   - `type_text replace_all=true` (Alias `replace_previous`) leert
     per Strg+A+Entf. Button/Link/Tab-Fokus → Fehler statt Tippen
     ins Leere.
   - Nach dem Tippen automatisches Re-Observe: frischer Snapshot
     und Ergebnis-Kandidaten im Tool-Ergebnis.
   - Wiederholungs-Guard (`internal/liveguard`): dritter Klick auf
     denselben Spot (Koordinaten-Bucket) wird als `stuck` mit
     konkreter Recovery-Anweisung verweigert.
2. **click_id „nicht gefunden“.** Jetzt frischer Snapshot im
   Fehler-Ergebnis, als gültige ID-Tabelle gespeichert. Kein Raten.
3. **Installer/UIPI.** 0 UIA-Elemente → ausdrückliche Warnung im
   Tool-Ergebnis. Klicks melden `screen_changed`; zwei wirkungslose
   Wiederholungen → Stuck-Abbruch mit ehrlicher Meldung statt
   Fortschritts-Behauptung.
4. **Alt+F4.** War still blockiert, das Modell wich auf den
   Schließen-Button aus. Jetzt Policy: erlaubt + protokolliert bei
   ausdrücklichem Schließen in der Äußerung, sonst
   confirm-required mit Begründung. Win+R / Ctrl+Alt+Del bleiben
   hart blockiert.
5. **open_app.** Vordergrund wird verifiziert (Prozess/Titel),
   ein Retry, sonst ehrlicher Fehler mit aktivem Fenster statt
   Erfolgs-Behauptung. „Öffne Notepad“ brauchte vier Anläufe.

## Tests

- `internal/liveguard`: 8 Tests (Toggle-Loop, Nah-Koordinaten,
  wirkungslose Klicks, Reset pro Äußerung, 0-Elemente, Alt+F4,
  Vordergrund-Match, Kandidaten).
- Szenarien simuliert: 33/33 (6 neue Denebola-Szenarien).
- `go test ./... -count=1`: alle Pakete grün (83 Tests),
  `go vet` + `GOOS=windows go vet` sauber, Windows-Cross-Build ok.

## Offen / Modell-Verhalten

- Ob Gemini die Stuck-Anweisung befolgt und das Edit-Feld wählt,
  zeigt erst der nächste Denebola-Lauf. Der Guard verhindert die
  Schleife, er ersetzt keine gute Entscheidung.
- Feldwert-Verifikation nach dem Leeren ist indirekt
  (Bildschirmänderung + Kandidaten), kein UIA-ValuePattern-Read.
- Echte Fenster-Tests auf strategiert-1 wurden für diese Fixes
  nicht gefahren (kein Installer, keine echten Accounts nötig);
  Logik ist simuliert abgedeckt.
