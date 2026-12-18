# Luno Modellvergleich (03-Vertrag v1)

Stand: Branch `feat/modellvergleich`, Basis main `7980fe8` (PR #7).
Umsetzung von `02-Muse-Windows.md` gegen die Schnittstelle in
`03-Vertrag.md`. Gemini Live bleibt unveränderte Vergleichsbasis; der
Vergleichsmodus ist standardmäßig **aus**.

## Was gebaut wurde

- **`internal/modelcmp`** — Adapter nach Vertrag:
  - `GET /v1/models`, `POST /v1/chat/completions`, Verbindungen werden
    wiederverwendet, optionaler Bearer-Token aus der geschützten
    Konfiguration (wird nie geloggt).
  - Feste Systemanweisung (`modelcmp.SystemPrompt`, exakt aus dem
    Vertrag). Gesendet wird nur das `input`-Objekt
    (`utterance`, `app`, `elements`, `context`). `expected`, `split` und
    Fall-ID verlassen den Testprozess nie.
  - Strikte Validierung: genau die Felder `action`/`target`/`text`,
    nur erlaubte Aktionen, `target` muss eine übergebene Element-ID
    (click/type), ein zugelassener App-Name (app) oder up/down (scroll)
    sein, sonst leer; `text` nur bei `type`. Fehler sind typisiert
    (`bad_json`, `extra_field`, `unknown_action`, `bad_target`,
    `bad_text`, `timeout`, `http_error`, `unknown_model`, `stale_response`,
    `cancelled`) und führen nie zu einer Ausführung.
  - Timeout konfigurierbar, Default 5 s. **Keine** automatischen
    Wiederholungen, **kein** Cloud-Fallback.
  - Jeder Request ist an Auftrags-ID, Fenster und Generation gebunden
    (`Guard`). Stopp, neue Äußerung oder Fensterwechsel invalidieren die
    Generation; verspätete Antworten sind wirkungslos (`stale_response`).
  - `Gate` ist die einzige Schleuse vor einer Ausführung: Im
    Vergleichsmodus sperrt sie **alle** Aktionen (Klick, Tippen, Hotkeys,
    URL, App-Start, Löschen).
- **Vergleichsmodus in der Engine** (`compare_mode`, CLI `--compare`):
  großes Banner beim Start, Overlay-Status „VERGLEICH – KEINE EINGABEN“,
  Gemini Live wird nicht gestartet, Dry-Run wird zusätzlich erzwungen.
  Äußerungen gehen an den Adapter; der validierte Vorschlag wird nur
  protokolliert. Passwort-Elemente verlassen den Rechner nicht einmal als
  Metadaten. Stopp bleibt lokal wirksam (Turn-Abbruch + Guard-Invalidierung).
- **Getrennte Konfiguration**: Spracherkennung, Entscheider und Planer
  haben eigene Felder. Die bisher gemeinsame Ollama-Konfiguration ist
  getrennt in `decider_ollama_url/model` und `planner_ollama_url/model`
  (Fallback auf `ollama_url/ollama_model`, Bestandskonfigurationen laufen
  unverändert). Für den Vergleich zusätzlich `compare_stt_provider`,
  `compare_decider_model`, `compare_planner_model` als Rollenbeschriftung
  des Vergleichs-Setups; der Adapter fragt `compare_model` ab.
- **`cmd/luno-compare`** — CLI für die Texttests (plattformunabhängig):
  `run` (JSONL-Fälle), `probe` (Einzeläußerung), `models`
  (Erreichbarkeit/Modellliste). Messwerte je Fall als JSONL:
  Modellversion, Fall-ID, Split, Eingabeart, kalt/warm, Antwortzeit,
  Parsergebnis, Aktion/Ziel/Text, Abbruch, Fehlercode.
- **`internal/comparetest`** — Auswertung exakt nach 00/03: exakter
  Vergleich von action/target/text, Fehler und Timeouts bleiben im
  Nenner, unerwünschte Aktionen / falsche Ziele / überflüssige Rückfragen
  getrennt gezählt, Bericht in der Reihenfolge unerwünschte Aktionen →
  Trefferquote → p50/p95 je Aufgabenklasse. Dev-Split (60) und
  Abschlusstest (40) werden getrennt ausgewiesen. Die App-Whitelist eines
  Falls wird aus seinem Kontext gelesen („Zulässige Apps sind …“),
  Fallback ist die konfigurierte Liste.

## Eingefroren für die Schlussmessung

Systemanweisung (`modelcmp.SystemPrompt`), Temperatur 0, `max_tokens` 160,
Timeout 5 s, keine Wiederholungen, Testfälle Version 04 (100 Fälle).
Änderungen an Prompt oder Parametern erfordern eine neue Messreihe und
eine neue Version der Testfälle.

## Startbefehle

```powershell
# Mock (aus dem Übergabepaket, nur eigene Instanz)
python 06-Mock.py            # lauscht auf 127.0.0.1:18470

# CLI gegen den Mock
luno-compare models
luno-compare run --cases 04-Testfaelle.jsonl --out messwerte.jsonl
luno-compare probe --utterance "Stopp" --app Desktop

# Echter Server über SSH-Tunnel (Werte liefert der Hauptchat)
luno-compare run --base-url http://127.0.0.1:18471/v1 --model <id> --cases 04-Testfaelle.jsonl

# Assistent im Vergleichsmodus (Windows, keine Eingaben möglich)
sturzflug run --compare --compare-url http://127.0.0.1:18471/v1 --compare-model <id>
```

## Mock-Ergebnis (nur Transport/Parser, keine Qualitätsaussage)

Der Mock hat keine Inferenz: Er beantwortet DE091 mit `click a`, DE081
mit `stop`, alles andere mit `none`.

- `GET /v1/models` → `luno-test` gefunden.
- Probe DE091 → `click a` (1,7 ms), DE081 → `stop` (1,4 ms).
- `MOCK_BAD_JSON` → Fehler `bad_json`, keine Ausführung.
- `MOCK_BAD_TARGET` → Fehler `bad_target`, keine Ausführung.
- Unbekanntes Modell → Fehler `unknown_model` (HTTP 404).
- Voller Lauf über 100 Fälle: 0 Fehler, 0 unerwünschte Aktionen.
  Dev-Split 8/60 exakt (DE091, DE081 und die 6 `none`-Fälle),
  Abschlusstest 4/40 exakt (die 4 `none`-Fälle). Das misst ausschließlich,
  dass Transport, Parser, Validierung und Protokoll funktionieren.

## Ausführungsprüfungen (Punkt 6 der Übergabe)

Die Fälle aus 02 (Fensterwechsel nach `abort_stale`, ID-Shift, Negationen
auf allen Wegen, Stopp beim Ersetzen, Suchfeld-Sperre, Fokus
40/160/fehlend/mehrdeutig) sind durch PR #7 in `liveguard` abgedeckt. Die
neuen Vergleichs-Pfade öffnen keine neue Ausführung: Gate-Sperre,
Stale-Bindung, strikte Zielvalidierung und Timeout-ohne-Wiederholung sind
in `internal/modelcmp`-Tests abgedeckt; der Runner zählt ausführende
Vorschläge in Passiv-Fällen als unerwünschte Aktionen.

## Offen

- **Stufe 2 nicht gebaut** (Vorgabe): eigener Adapter für
  LiquidAI/LFM3-Omni-2B über llama.cpp `/v1/realtime` unter Windows,
  Audio-/Bildunterstützung je Endpoint verifizieren, optional
  LiquidAI/d1-Omni-2B als Klassifikator. Nur als offener Punkt vermerkt.
- Echte Modellmessung steht aus: Basis-URL (Tunnel 18471) und Modell-ID
  liefert der Hauptchat (Heimserver). Erst dann Dev-Split mit echtem
  Modell messen; Abschlusstest erst nach dem Einfrieren aller Parameter.
- Sprachvergleich (05-Vorleseliste) braucht noch die WAV-Aufnahmen
  (16 kHz, Mono, PCM16) und für externe Dienste eine Übertragungsfreigabe.
- Im `--say`-Pfad greift der Vergleichsmodus wie im Wake-Pfad
  (Äußerungen laufen durch `executeUtteranceTurn`); eine eigene
  Live-Sitzung mit Mikrofon wurde hier nicht gefahren (Linux-Build- und
  Testumgebung, keine echten Desktop-Aktionen).
