# Decision-Lane und Clarification-Gate

Branch `feat/loop-verify-minesweeper`. Vor jeder Ausführung steht ein
typisiertes Urteil aus vorhandenen Signalen, statt dass Router, Planer
und Engine jeweils eigene Abbruch-/Ratelogik haben. Reine Logik, kein
Modellaufruf, keine Kosten.

## Was gebaut ist

- `internal/decision`: `Judge(Signals) Judgment` mit sechs Urteilen:
  `proceed`, `clarify`, `confirm`, `abort_stale`, `abort`, `done`.
  Jedes Urteil hat einen stabilen Grund-Code (`ambiguous_reference`,
  `risky_action`, `fingerprint_changed`, `privacy_blocked`,
  `loop_stuck`, `goal_reached` ...), `clarify`/`confirm` zusätzlich
  eine fertige deutsche Rückfrage.
- Signale kommen aus dem Bestand, nichts doppelt erfunden:
  Referenzauflösung (`conversation.ResolveReference`), Risiko-Flag und
  Klickziel des Tier-0-Routers, Privacy-Guard (`privacy.Check`),
  Schleifenwächter (`loopguard`), Zielprüfung, Snapshot-Alter und
  Bildschirm-Fingerprints.
- Priorität: `done` vor allem, `abort_stale` vor Rückfrage/Bestätigung
  (eine Frage auf veralteter Grundlage wäre selbst falsch), `abort`
  (Privacy/Schleife) vor Fragen, `clarify` vor `confirm` (erst klären,
  was gemeint ist, dann bestätigen lassen, was es tut).
- Clarification-Gate in der Engine (`routeWithContext`): Kurze
  Folge-Äußerungen („schließ das“, „mach das nochmal“) laufen durch die
  Referenzauflösung. Mehrdeutig heißt neue Router-Aktion
  `ActionClarify` mit Rückfrage („Meinst du Excel oder Outlook?“),
  ausgeführt wird nichts. „Nochmal“ rekonstruiert die letzte Aktion
  (Webseite/Suche, App-Suche, App, Klickziel) ohne Modellaufruf;
  ohne Verlauf bleibt das bisherige Tier-0-Verhalten (Strg+Y).
  Wiederholte riskante Klicks bleiben bestätigungspflichtig.
- Confirm-Gate der Engine läuft jetzt über `Judge`: riskant und
  unbestätigt heißt weiterhin das bestehende 5-Sekunden-„ja“-Gate am
  Vordergrund-HWND. Die Bestätigung setzt `Decision.Confirmed`, statt
  das Risiko-Flag zu löschen. Klickziele wie „Archivieren“ zählen
  jetzt ebenfalls als riskant (`RiskyLabel`, Verbformen statt Stämme,
  damit „Sender“/„Kaufhaus“ nicht auslösen).
- Planer-Schleife nutzt `Judge` für Budget/Stuck/Oszillation und
  `JudgeEmptyPlan` für die Zielprüfung (erster leerer Plan =
  Zielprüfung, zweiter = `done`).
- Router: Destruktiv-Erkennung wortgenau statt Teilstring und mit
  Verbformen („lösche“, „kaufe“, „sende“ ...). Vorher zählte
  „lösche alle Dateien“ im Mehrschritt-Befehl nicht als riskant,
  „Sender“ dagegen schon.

## Abgrenzungen (bewusst so)

- Das Gate greift nur bei kurzen Äußerungen ohne eigenes Zielwort
  (`LooksLikeReference`, max. 4 Wörter, nur Verben/Präpositionen/
  Pronomen/Füller). „Klick auf das Suchfeld“ nennt ein Ziel und läuft
  normal durch; das war ein echter False Block im ersten Eval-Lauf.
- Eindeutige Einzelziele („schließ das“ bei nur einem Kandidaten)
  werden nicht automatisch ausgeführt, weil die Auflösung das Verb
  nicht kennt. Sie laufen weiter in Router/Planer, der den Verlauf
  im Prompt hat. Nur `clarify` und `nochmal` sind verdrahtet.
- Referenz-Altersgrenze in der Engine: 2 Minuten. Annahme: Folge-
  Äußerungen meinen den aktuellen Faden; ältere Aktionen aus fremden
  Kontexten sollen „nochmal“ nicht kapern. Wert ist nicht gemessen.
- Rückfrage-Ausgabe über Konsole/Overlay wie beim Confirm-Gate.
  Kein TTS vorhanden; die Antwort kommt als nächste Äußerung
  (App-Name allein öffnet/fokussiert die App über Tier-0).

## Tests

- `internal/decision`: jedes Urteil, Prioritäten, `JudgeEmptyPlan`,
  `RiskyLabel`, `LooksLikeReference`, Gate-Fälle (mehrdeutig fragt,
  Wiederholung für 5 Aktionstypen, riskanter Repeat bestätigt,
  kein Verlauf = kein Repeat).
- Eval-Liste im Test: 27 normale Befehle, 0 False Blocks; 6 riskante
  Befehle, 6-mal `confirm`. Erster Lauf: 1 False Block
  („klick auf das Suchfeld“) und 1 verpasstes Risiko („lösche ...“),
  beide gefixt und als Fälle aufgenommen.
- Verifiziert mit `go test ./... -count=1`, `go vet ./...`,
  `GOOS=windows go vet ./...` und `GOOS=windows go build ./...`.
  Kein Windows-GUI-Echttest; der steht auf Denebola aus.

## Offen / nächste Schritte

1. Pending-Clarification-Zustand: Antwort auf die Rückfrage („Excel“)
   mit der ursprünglichen Absicht verbinden („schließ das“ → Excel
   schließen), statt sie als frischen Befehl zu behandeln. Größter
   Hebel, weil die Rückfrage sonst nur halb hilft.
2. `abort_stale` im Planer verdrahten: Fingerprint vor der Ausführung
   gegen den Planungs-Snapshot prüfen und bei Wechsel neu beobachten
   statt abzubrechen. Heute ist das Urteil API plus Tests; die Engine
   nutzt weiter `revalidateClickTarget`.
3. Zielprüfung deterministisch füttern: `GoalReached` aus
   `conversation`-Ziel plus Bildschirmzustand setzen, statt nur über
   den leeren Plan. Braucht ein Abschluss-Kriterium pro Zieltyp.
4. Rückfrage per TTS ausgeben, sobald es eine Sprachausgabe gibt.
5. Windows-Echttest: „schließ das“ mit zwei offenen Apps, „nochmal“
   nach Suche/App/Klick, Confirm-Gate mit „Archivieren“.
