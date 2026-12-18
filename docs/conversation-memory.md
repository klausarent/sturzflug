# Gesprächsgedächtnis (Kontext-Verständnis)

Stufe 1, Branch `feat/loop-verify-minesweeper`. Ziel: Die KI ordnet eine
Äußerung gegen den bisherigen Verlauf ein („das“, „dort“, „nochmal“,
offenes Ziel), statt jede Äußerung als Kaltstart zu behandeln.

## Was gebaut ist

- `internal/conversation`: lokaler Speicher, eine JSON-Datei neben
  `config.json` (`conversation.json`, 0600, atomares Schreiben, kein Sync).
- Turn = Zeit, Scope, Äußerung, Aktion, Ergebnis, App/Fenster, Ziel, URL,
  Suchbegriff. Diktat-Inhalte werden von der Engine nicht aufgezeichnet,
  Passwort-/Token-Formen werden vor dem Speichern redigiert.
- Verdichtung: über 200 Turns werden ältere deterministisch zu einer
  Zusammenfassung gefaltet (pro Scope/App: Anzahl + letzte Aktion),
  neueste 24 bleiben wörtlich. Kein Modellaufruf, keine Kosten.
- Zielverfolgung: ein offenes Ziel pro Scope mit Abschlussbedingung und
  Fortschrittsnotizen; Abschluss wird als Turn protokolliert.
- Prompt-Rendering mit harter Zeichengrenze (Default 1200 ≈ 300 Token):
  offenes Ziel, verdichteter Verlauf, neueste Turns, die ins Budget passen.
  Scope-Filter trennt privat/NetCo im Prompt.
- Referenzauflösung (`ResolveReference`): „nochmal“ → letzte Aktion,
  Pronomen/Ort → bekanntes Ziel, mehrere Kandidaten → eine kurze
  Rückfrage statt Abbruch oder Raten. Frische Befehle mit „das“ werden
  nicht gekapert (Verb- oder Kürze-Regel), Altersgrenze einstellbar.
- Anbindung: Engine zeichnet jede bestätigte Aktion auf;
  Planner-Prompt und Gemini-Live-Systemanweisung bekommen den
  Kontextblock. Abschaltbar per `conversation_memory: false` oder
  `STURZFLUG_CONVERSATION_MEMORY=off`; `Clear()` löscht Datei und Speicher.

## Architektur-Entscheidungen

- Deterministische Verdichtung statt LLM-Zusammenfassung: Token-Lage ist
  knapp, und eine falsche Zusammenfassung ist schlimmer als eine grobe.
- Budget in Zeichen statt Token: modellunabhängig, hart durchgesetzt,
  getestet.
- Ein Ziel pro Scope statt Zielliste: Sprachsteuerung hat genau einen
  laufenden Faden; mehr wäre Scheingenauigkeit.
- Live-Kontext nur beim Start in der Systemanweisung: Gemini Live hält
  den Sitzungskontext selbst; der Block gibt ihm die Vorgeschichte.

## Offen / nächste Stufen

1. Referenzauflösung in den Tier-0-Router einhängen („nochmal“ ohne
   Modellaufruf ausführen, Rückfrage als gesprochene Antwort).
2. Ziel aus Äußerungen automatisch setzen/abschließen (heute API, noch
   kein Aufrufer außer Tests) – z. B. bei Planer-Aufgaben mit
   Abschlussbedingung aus dem Plan.
3. „Vergiss alles“ als Sprachbefehl auf `Clear()` legen, mit Bestätigung.
4. Scope-Wechsel per Stimme („Arbeitskontext“ / „privat“) statt nur Config.
5. Live-Kontext bei Reconnect aktualisieren statt nur beim Start.
6. Windows-Echttest: Verlauf über Neustart, Referenzfälle im Alltag,
   Prompt-Budget gegen echte Planner-Latenz messen.
