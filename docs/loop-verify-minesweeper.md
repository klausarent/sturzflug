# Loop-Verify und Minesweeper-Solver

Stand: Branch `feat/loop-verify-minesweeper`, nicht gepusht.

## Warum

Minesweeper-Fall: Nach einem Klick wurde abgebrochen, weil das Modell
meinte, nicht weitermachen zu können. Ursache war nicht der Klick,
sondern die Schleife:

- Klassischer Planer (`runPlannedTask`): maximal 2 Durchläufe,
  `reobserve` nur im ersten, leerer Plan nach einer Aktion wurde
  stillschweigend als „fertig" akzeptiert, kein Ziel-Check, keine
  Stuck-Erkennung. Zwei `click_id` in einem Plan nutzten dieselbe
  Elementtabelle von vor dem ersten Klick.
- Gemini Live: Das Modell entschied allein über Turn-Ende. Nach einem
  Klick blieben die UIA-IDs gültig, obwohl der Bildschirm sich
  geändert hatte, und das Tool-Ergebnis enthielt keinen Hinweis,
  das Ergebnis zu prüfen.

## Was geändert wurde

- `internal/loopguard`: reine Logik für Budget (6 Durchläufe),
  Stuck (gleicher Plan auf gleichem Bildschirm / Bildschirm trotz
  Aktion unverändert), Oszillation A-B-A-B und Zielprüfung bei
  leerem Plan nach Aktion.
- `runPlannedTask`: bis zu 6 Observe-Act-Durchläufe, Snapshot
  nachweislich nach der letzten Aktion (Settle), Fingerprint-Vergleich,
  leerer Plan löst einmal ausdrückliche Zielprüfung aus statt stillem
  Ende, `reobserve` in jedem Durchlauf erlaubt.
- Planer-Validierung: zweiter `click_id` im selben Plan wird abgelehnt
  (stale Snapshot), `click_id` + `reobserve` ist die legale Schleifenform.
  Prompt-Regel: bei iterativen Aufgaben mit `reobserve` enden, bis das
  Ziel sichtbar erreicht ist.
- Revalidierung kurz vor Mouse-Down (`revalidateClickTarget`): Element
  wird gegen frischen UIA-Snapshot geprüft, neues Zentrum bei Bewegung,
  `stale_context`-Abbruch, wenn es weg ist oder >400 px gewandert ist.
  Gilt für Planer- und Live-Pfad.
- Live-Pfad: UIA-IDs werden nach Klick/Scroll invalidiert, Tool-Ergebnis
  fordert `observe_screen` + Zielprüfung, System-Prompt verbietet
  „kann nicht weiter" ohne erneutes Beobachten.
- `MoveAndClick`: Down, 14 ms, Up statt Down+Up in einem Batch
  (Hover-Pause von 18 ms existierte schon).

## Minesweeper-Solver

`internal/minesweeper`: exakte Analyse per Frontier-Enumeration mit
globaler Minenzahl-Gewichtung. Wahrscheinlichkeit 0/1 ist ein Beweis,
50/50 wird als Wahrscheinlichkeit ausgewiesen. Simulation in den
Tests: Anfänger 9×9/10 und Fortgeschritten 16×16/40, nur Solver-Züge.

GUI-Anbindung ist bewusst nur Schnittstelle (`BoardReader`, `Clicker`,
`PlayOneMove`). Offen, am echten Fenster zu klären:

- Wie exponiert das konkrete Minesweeper seine Felder? UIA-Elemente
  mit Namen/Zahlen, Canvas, Web-App?
- Feldgeometrie: Raster aus Fensterbounds ableiten oder Elemente
  clustern?
- Rechtsklick für Flaggen, Chord-Klicks später.
- Schleife in der Engine: `PlayOneMove` + loopguard + Abbruch bei
  Niederlage/Sieg-Erkennung aus dem Brettzustand.

## TODO / nicht umgesetzt

- Zielprüfung ist modellbasiert (zweiter leerer Plan wird akzeptiert).
  Echte Ziel-Prädikate pro Aufgabentyp wären der nächste Schritt.
- Kein Frame-Sequenz-Beweis wie bei Linger (Capture-Zeitstempel gegen
  Aktions-Zeitstempel); Settle + Fingerprint ist die kleine Variante.
- Zweistufiges Grounding (Grobpunkt + 1:1-Crop) nicht angefasst.
- Windows-Echttest steht aus: Klick-Ketten und Minesweeper-Lauf auf
  Denebola, Erfolgsrate vorher/nachher messen.
