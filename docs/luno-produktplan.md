# Luno Produktplan — lokaler Sprachpfad

Stand: 2026-12-19. Grundlage sind die Messungen vom 18./19.12.2026
(Modellvergleich nach 03-Vertrag, STT-Messung Transcribe 2,
Sprecher-Isolation). Klaus' Entscheidungen: Enrollment optional und
wiederholt angeboten, Freihand und Push-to-Talk beide, Kaufschwelle
einstellbar, TTS optional beides anbieten, Modell-Standard erst nach
Tests. Regel: bauen, testen, mergen, melden.

## Zielbild

Luno ist die physische Schicht vor Klaus' System (kaprek, Paperclip-
Agenten, Memory): ein echter Assistent auf dem eigenen PC, nur per
Sprache bedient, der die Intention versteht und ausführt. Gemini Live
bleibt als funktionierende Vergleichsbasis bestehen; der lokale Pfad
wächst daneben und übernimmt, wenn er in den Messungen besser ist.

## Architektur des lokalen Sprachpfads

```
Mikrofon
  → VAD / End-of-Turn (PTT loslassen oder Sprechpause)
  → Sprecher-Gate (optional, nur mit Enrollment)
      ECAPA-Embedding als externer Dienst, Drei-Zonen-Ergebnis:
      Pass (sicher Klaus) / Mark (unsicher, durchlassen + markieren) /
      Drop (sicher fremd, verwerfen) — nie hart löschen ohne Zone
  → STT: Cohere Transcribe 2 Nano (lokaler Dienst, Loopback)
      Messwerte: WER 3,3 %, p50 0,41 s, 909 MiB VRAM (strategiert-1)
  → Eigennamen-Fuzzy-Korrektur (bekannte Begriffe aus Config/App-Namen,
      konservativ, Original bleibt im Log)
  → Decision-Lane (deterministisch: Referenzauflösung, Verneinungen,
      Pending-Clarification; Gate-Zone als Metadatum: riskante Aktion
      bei Zone != Pass nur mit Rückfrage/Bestätigung)
  → Decider/Planner (per Config: lokal auf dem Laptop oder
      Heimserver-Gateway; Kandidaten Gemma 4 12B / Qwen3.5-9B)
  → Ausführung (UIA-ID-Grounding, Revalidierung, abort_stale,
      Stuck-Schutz) mit GoalReached-Prüfung nach der letzten Aktion
  → Rückmeldung: Overlay immer, TTS optional (beides wählbar)
```

Jede Stufe ist ein eigener Dienst oder eine eigene Komponente mit
schmaler Schnittstelle. Kein ML-Code in Go: STT und Sprecher-Gate
laufen als Python-Dienste auf Loopback, Go spricht HTTP mit ihnen.

## Komponenten

| Komponente | Ort | Schnittstelle |
|---|---|---|
| `internal/voicepath` | Go | Kette Gate → STT → Fuzzy → Entscheidung vorbereiten; Pause-Zustand |
| `internal/stt` Transcribe2Client | Go | `Transcriber`-Interface, HTTP-Adapter (`POST /transcribe`) und Prozess-Adapter (Kommando, WAV über stdin) |
| `tools/stt-server/` | Python-Vorlage | Transcribe 2 Nano auf Loopback 18490, `GET /health`, `POST /transcribe` |
| `internal/speakergate` | Go | `Gate`-Interface, HTTP-Adapter zum ECAPA-Dienst (`POST /assess`), Drei-Zonen-Policy |
| `internal/namefix` | Go | Konservative Fuzzy-Korrektur bekannter Begriffe |
| Decider/Planner | Go (vorhanden) | `decider_ollama_*` / `planner_ollama_*` bzw. Vertrag-Adapter `modelcmp` |
| Gemini Live | Go (vorhanden) | Unverändert, Vergleichsbasis |

## Config-Flächen (neu in M1)

- `voice_stt_provider`: `"gemini"` (Default) | `"local"` — schaltet
  PTT- und Freihand-Eingang zwischen Gemini-/Cloud-Pfad und lokaler
  Kette um. (Das bestehende `stt_provider` der klassischen Pipeline
  bleibt unberührt.)
- `local_stt_base_url` (Default `http://127.0.0.1:18490`),
  `local_stt_model` (Default `cohere-transcribe-2-nano`),
  `local_stt_command` (optionaler Prozess-Adapter statt HTTP).
- `speaker_gate_enabled` (Default aus; an nur mit Enrollment),
  `speaker_gate_url` (Default `http://127.0.0.1:18491`),
  `speaker_gate_pass_threshold` (Default 0,35),
  `speaker_gate_drop_threshold` (Default 0,15).
- `known_terms`: zusätzliche Eigennamen für die Fuzzy-Korrektur
  (Standardliste: notamsign, NetCo, Antigravity, Rückenwind,
  KlausOS, Meoluna, Landorya).
- `purchase_threshold_eur`: Kaufschwelle, einstellbar (aus dem
  Onboarding-Konzept übernommen, Gate-Verhalten folgt in M3).
- Env-Overrides: `STURZFLUG_VOICE_STT_PROVIDER`,
  `STURZFLUG_LOCAL_STT_BASE_URL`, `STURZFLUG_SPEAKER_GATE_ENABLED`,
  `STURZFLUG_SPEAKER_GATE_URL`.

## „Luno Pause“

Sprachbefehl „Luno Pause“ (wird noch mit aktivem Mikrofon erkannt)
oder Hotkey Strg+Umschalt+P schaltet den Mikrofonzugriff aus; das
Overlay zeigt dauerhaft **PAUSE**. Wichtig und so umgesetzt: Ist das
Mikrofon aus, kann kein Sprachbefehl mehr reaktivieren — das ist
Absicht (Meeting-Schutz). Reaktivierung nur physisch: Hotkey
Strg+Umschalt+P oder Tray/Overlay-Klick. Kein Timer, kein
Auto-Resume.

## Meilensteine

### M1 — Lokale Kette als Modus (dieser Stand)
- STT-Schnittstelle + Transcribe-2-Adapter (HTTP und Prozess),
  Python-Dienstvorlage, Umschaltung per Config, Default `gemini`.
- Sprecher-Gate-Schnittstelle + Drei-Zonen-Policy + HTTP-Adapter
  (ECAPA-Dienst extern, Stub-tauglich), Zone als Metadatum an die
  Decision-Lane: riskant + Zone ≠ Pass → Confirm.
- Fuzzy-Korrektur der Eigennamen vor der Decision-Lane.
- „Luno Pause“ (Befehl + Hotkey), Overlay PAUSE.
- Akzeptanztests: Unit-/Szenario-Tests für Umschaltung, Pause,
  Gate-Zonen, Fuzzy (keine Fehlkorrektur bei echten Wörtern),
  `go test ./...` grün, Windows-Build grün. Keine echten
  Desktop-/Mikrofon-Aktionen in Tests.

### M2 — Zielprüfung und Streaming
- GoalReached deterministisch ausbauen (Zielzustand nach letzter
  Aktion maschinell prüfen statt Modell-Einschätzung).
- Streaming-/Sofortausführung sicherer Schritte (Plan-Schritte nach
  Validierung ausführen, statt Gesamtplan abzuwarten).
- Akzeptanz: Szenario-Suite + reale Fenster-Tests auf strategiert-1,
  0 unerwünschte Aktionen, Latenz Klick→Wirkung im Median < 300 ms.

### M3 — Onboarding und Produktreife-Teile
- Geführtes Onboarding nach `luno-onboarding-konzept.md`
  (Installation, Enrollment optional/5-Minuten-Liste, Übungen,
  Grenzen), Kaufschwelle wirkt im Confirm-Gate.
- Sprecher-Gate Stufe 2: Freihand-Hysterese, Härtung an echtem
  Raummaterial.
- Akzeptanz: Frischinstallation auf Denebola nur per Sprache
  durchlaufen, Enrollment-Selbsttest bestanden.

### M4 — Lokaler Standard (nach Messung)
- Lokaler Pfad wird Standard, wenn er Gemini Live im Vergleich
  (Trefferquote, unerwünschte Aktionen, p50/p95) schlägt;
  Voxtral-Biasing als Referenzdecke für Eigennamen.
- Akzeptanz: Abschlusstest (40 eingefrorene Fälle) + Sprachtest mit
  Klaus' Stimme, Entscheidung dokumentiert.

## Bewusst NICHT in M1

- Target Speaker Extraction für gleichzeitiges Sprechen
  (Forschungsniveau, Gate bricht bei Überlappung prinzipbedingt ein).
- Cloud-STT (Voxtral-API) als Pfad — nur als Messreferenz in M4.
- TTS-Einbau (nur Config-/Design-Vorbereitung; Overlay bleibt M1-
  Rückmeldung).
- Kein Wechsel des Standard-Modus: Default bleibt `gemini`, bis M4
  die Messung entscheidet.
