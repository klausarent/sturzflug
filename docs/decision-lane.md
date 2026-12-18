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
  Schleifenwächter (`loopguard`), Zielprüfung, Snapshot-Alter,
  Fensterwechsel, Ziel-Revalidierung und Bildschirm-Fingerprints.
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
  Kein TTS vorhanden; die Antwort kommt als nächste Äußerung und
  wird über den Pending-Clarification-Zustand mit der ursprünglichen
  Absicht verbunden (siehe unten).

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

## Pending-Clarification-Zustand

Die Rückfrage merkt sich Absicht, Kandidaten, Frage, Scope und
Ablaufzeit (Default 2 Minuten, `conversation_clarify_ttl_seconds`
bzw. `STURZFLUG_CONVERSATION_CLARIFY_TTL_SECONDS`). Der Zustand liegt
im Gesprächsgedächtnis (`internal/conversation/pending.go`, gleiche
Datei, Scope-Trennung, Redaction, `Clear()` vergisst ihn mit), nicht
in einer eigenen Datei: Neustart innerhalb der TTL setzt die Frage
fort, danach wird sie verworfen statt gegen veraltete Absicht
beantwortet. Höchstens eine offene Frage pro Scope.

Die Engine prüft Pending vor jedem normalen Routing, deterministisch
und ohne Modellaufruf:

- Name („Excel“, „ich meine Excel“), Ordinal („das erste“, „zwei“,
  „das letzte“), „das andere“ (nur bei genau zwei Kandidaten) und
  „ja“ (nur bei einem Kandidaten) wählen aus. Daraus wird die
  verbundene Absicht („schließ das“ + Excel = „schließ Excel“) als
  ausführbare Entscheidung (`decision.ClarifiedDecision`): Schließen
  geht als destruktiver Plan durchs Confirm-Gate, Öffnen/Klick/Suche
  direkt, unbekannte Verben als Plan mit dem verbundenen Satz.
- „nein“/„keins davon“/„abbrechen“ bricht sauber ab, nichts läuft.
- Eine neue vollständige Äußerung („öffne Chrome“) ersetzt die
  Frage und routet normal; eine abgelaufene Frage ebenso.
- Kurze Nicht-Treffer („ja“ bei mehreren Kandidaten, Füller) lassen
  die Frage offen und wiederholen sie, statt zu raten.
- Scope-Trennung ist strikt: Eine NetCo-Frage wird nicht aus dem
  privaten Scope beantwortet und umgekehrt.

Tests: `internal/conversation/pending_test.go` (Name, Ordinale,
ja/nein, Abbruch, Ersatz, Ablauf, Scope, Persistenz/Reload/Clear)
und `internal/decision/clarified_test.go` (Excel/Outlook Ende-zu-Ende
auf Logikebene, Verb-Abbildung, riskantes Ziel bleibt
bestätigungspflichtig).

## abort_stale-Gate in der Engine

Verdrahtet, deterministisch, ohne Modellaufruf für das Urteil selbst.
Signale: Fensterwechsel seit Snapshot (HWND-Vergleich, unbekannt/0
zählt nicht als Wechsel), Snapshot-Alter, Ziel weg/gewandert aus der
Element-Revalidierung. Gründe: `window_changed`, `target_gone`,
`target_moved`, `snapshot_too_old`, `fingerprint_changed`, jeweils
mit deutscher Meldung (`Judgment.Message`, als `decision.StaleError`
durch die Engine getragen).

- Planer (`runPlannedTask`): Vor der Ausführung eines Plans, dessen
  erste wirkende Operation fenstergebunden ist (`click_id`,
  `click_target`, `type`, `hotkey`, `scroll`), prüft das Gate
  Fensterwechsel und Snapshot-Alter (Grenze 20 s). Das schützt
  erstmals auch `type`/`hotkey`/`scroll`, die `applyClick` nicht
  absichert. Pläne, die mit `open_app`/`open_url` selbst das Fenster
  wechseln, sind nicht gebunden. Bei `abort_stale` wird begrenzt neu
  beobachtet und neu geplant (max. 2-mal, mit Hinweis im
  Planer-Prompt), danach ehrlicher Abbruch mit Meldung statt
  Token-Loop.
- Element-Revalidierung (`revalidateClickTarget`, Planer und Live):
  Ziel weg oder > 400 px gewandert heißt jetzt `abort_stale` über
  `Judge` statt Ad-hoc-String; kleine Wanderung klickt weiter mit
  frischen Koordinaten. Mitten im Plan wird abgebrochen statt neu
  geplant, damit frühere Schritte (z. B. `type`) nicht doppelt laufen.
- Live-Modus (`click_id`): Snapshot-Alter (Grenze 60 s) und
  Fensterwechsel werden vor der Revalidierung geprüft; bei
  `abort_stale` werden die Element-IDs verworfen und das Modell muss
  `observe_screen` neu aufrufen (Antwort trägt `verdict`/`reason`).
  Vorher war `observe_screen` -> `click_id` zeitlich unbegrenzt.
- `applyClick`: Fensterwechsel während der Zielsuche meldet jetzt
  ebenfalls `abort_stale (window_changed)` statt eigenem Fehlertext.

Bewusste Abgrenzungen:

- Der Whole-Screen-Fingerprint ist kein hartes Ausführungs-Gate:
  Fokus-, Badge- oder Listenänderungen ändern ihn, ohne dass das Ziel
  falsch wäre. Die feinere Prüfung ist die Element-Revalidierung.
  `fingerprint_changed` bleibt API-Signal für künftige, weichere
  Nutzung (z. B. nur als Prompt-Hinweis).
- Altersgrenzen 20 s (Planer, Sanity über dem 6-s-Plan-Timeout) und
  60 s (Live) sowie 400 px Wanderung sind Annahmen, nicht gemessen.
- Schlägt die UIA-Revalidierung fehl oder ist leer, bleibt es beim
  bisherigen Fail-Open (Snapshot-Koordinaten): keine Evidenz in
  irgendeine Richtung, und jeder Klick an einer flakigen Abfrage zu
  blockieren wäre der schlimmere False Block. Alters-/Fenster-Gate
  begrenzen das Risiko davor.

Tests: `internal/decision/stale_test.go` – Eval mit 14 frischen
Fällen (Planer/Live-Alter inkl. Grenzwerte, Wanderung bis 400 px)
alle `proceed`, 0 False Blocks; 8 stale Fälle alle `abort_stale` mit
Grund und Meldung. Dazu Prioritäten, `StaleError`-Roundtrip und
`FirstWindowBoundOp`-Tabelle. Die Engine-Verdrahtung selbst ist
Windows-only und hier nur per Cross-Vet/Build geprüft.

## Offen / nächste Schritte

1. Zielprüfung deterministisch füttern: `GoalReached` aus
   `conversation`-Ziel plus Bildschirmzustand setzen, statt nur über
   den leeren Plan. Braucht ein Abschluss-Kriterium pro Zieltyp.
2. Rückfrage per TTS ausgeben, sobald es eine Sprachausgabe gibt.
3. Windows-Echttest auf Denebola: „schließ das“ mit zwei offenen Apps
   plus Antwort „Excel“, „nochmal“ nach Suche/App/Klick,
   Confirm-Gate mit „Archivieren“, dazu abort_stale: während der
   Planung das Fenster wechseln (Planer muss neu beobachten, nichts
   ins falsche Fenster tippen/klicken), Live-`click_id` nach
   Fensterwechsel und nach > 60 s (Modell muss neu beobachten),
   Klickziel zwischen observe und Klick schließen/verschieben.
