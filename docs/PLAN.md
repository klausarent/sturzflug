# Sturzflug — Architektur- & Umsetzungsplan (v0.1.0, Go 1.27.5, Windows 11, Deutsch-First)

## 1. Produktziel & USP
**Sturzflug** (`github.com/klausarent/sturzflug`, Apache-2.0) ist ein 100 % eigenständig geschriebener (**Clean-Room Go, `CGO_ENABLED=0`, ~12 MB Single-Binary `sturzflug.exe`**) Echtzeit-Sprach-Desktop-Assistent für **Windows 11 — Deutsch-First**.

- **Zero-Friction-Start:** 1 Binary (`sturzflug.exe`), kein Python, kein CUDA, kein 3-GB-Download. Mit **einem einzigen Cloudflare Workers AI Token** laufen STT (`@cf/deepgram/nova-3`), Grounding (`@cf/cloudflare/clef-2`) und optional Multi-Step-Planung (`@cf/meta/llama-3.3-70b-instruct-fp8-fast`) out-of-the-box auf jedem Windows-11-Rechner (auch ohne NVIDIA-GPU). Power-User können lokal Ollama (Planer) und/oder lokalen OpenAI-kompatiblen Whisper-Server (STT ~120 ms) zuschalten.
- **Deutsch-First:** Deutsches Tier-0-Befehlssystem (`< 5 ms`, offline, `$0`), deutsches Deictic-Grounding (*„hier / dort / dort drüben / das da“*), deutsche UI/HUD/CLI/Fehlermeldungen und Umlaut-sicheres Unicode-Tippen (`ä, ö, ü, ß`).
- **Electron-/Dark-UI-Durchbruch:** Hybrid-Grounding kombiniert schnellen Win32-Child-Fast-Path (`< 5 ms`) mit unserem **2-stufigen Cloudflare-`Clef-2`-Koordinatenraster (`8×5` → `5×5`)** für UIA-freie Apps (Antigravity, VS Code, Electron, Web-UIs).

## 2. Gemessene Basisdaten auf Zielhardware (`DENEBOLA`, Windows 11, 3200×2000 HDR 200% DPI)
- `go version go1.27.5 windows/amd64` (verifiziert).
- Cloudflare `@cf/deepgram/nova-3` (Deutsch): `721–945 ms` kalt (mit HTTP/2 Keep-Alive im Go-Binary schneller); `@cf/openai/whisper-large-v3-turbo` als Fallback.
- Cloudflare `@cf/cloudflare/clef-2`: `149–308 ms` pro Pass, `~340 ms` warm für 2-Stufen-Zoom-Raster (5/5 Treffer auf Antigravity-Dark-UI inkl. unbeschrifteter Chatbox).
- Lokales Ollama `qwen2.5:3b`: `316–664 ms` für Multi-Step-Pläne; Cloudflare `@cf/meta/llama-3.3-70b-instruct-fp8-fast` als Cloud-Fallback wenn Ollama nicht läuft.

## 3. Paketstruktur (Single-Binary Clean-Room Go)
```text
cmd/sturzflug/
  main.go                # CLI: run (Default), doctor, test-shot, setup, version
internal/
  config/
    config.go            # JSON-Config (%APPDATA%\Sturzflug\config.json) + .env-Reader + Flags
  win32/
    dpi.go               # Per-Monitor-DPI-v2 + Virtual-Desktop-Koordinaten (inkl. negativer Origins)
    capture.go           # Primär: DXGI Desktop Duplication + 64-KB FP16->sRGB HDR-LUT; Fallback: GDI BitBlt
    audio.go             # WinMM waveIn (16kHz Mono PCM16, Pre-Roll, PTT-Post-Roll, Auto-Gain, WAV-Encoder)
    hooks.go             # WH_KEYBOARD_LL (schluckt F9 PTT, Esc/Pause Panic, Hotkeys) + WH_MOUSE_LL (User-Takeover <15ms)
    input.go             # SendInput 64-Bit ABI (absoluter VirtualDesk-Klick, Doppelklick, Rechtsklick, Scroll, UTF-16 Unicode-Tippen, Hotkeys)
    apps.go              # EnumWindows + AttachThreadInput SetForegroundWindow + Start bekannter Windows-Apps + ShellExecute URL
    ax.go                # Read-only EnumChildWindows (Win32 Fast-Path + ES_PASSWORD-Erkennung)
    overlay.go           # Natives Win32 Layered HUD (UpdateLayeredWindow ARGB, WDA_EXCLUDEFROMCAPTURE, niemals Fullscreen, Top-Right Pill + Ziel-Ring)
  privacy/
    guard.go             # Schlanker Passwortmanager- & ES_PASSWORD-Schutz (blockiert Screenshot-Upload bei 1Password/Bitwarden/KeePass/UAC/ES_PASSWORD)
  stt/
    stt.go               # HTTP/2 Keep-Alive Client: Cloudflare Deepgram Nova-3 (Default), CF Whisper Turbo, OpenAI-kompatibler lokaler Whisper-Server
  router/
    tier0.go             # Deterministischer deutscher Tier-0-Router (<5ms): Apps, Webseiten ("heise punkt de"), Suche (Google/YouTube/Amazon/Wiki/GitHub), Diktat, Scroll, Hotkeys, Rückgängig, Stopp
    deictic.go           # Deutsches Deictic-Matching ("hier", "dort", "dort drüben", "da", "das da", "diesen/diese/dieses") -> Cursor-Anker
  grounding/
    hybrid.go            # Stufe A: Win32 Fast-Path (<5ms) -> Stufe B: Cloudflare Clef-2 2-Stufen-Raster (8x5 -> 5x5 Zoom)
    clef2.go             # Go-Implementierung des 2-Stufen-Clef-2-Rasters (mit Go image/draw + JPEG-Encoding + Persistent HTTP/2)
  planner/
    planner.go           # Multi-Step-Planer (Ollama lokal oder Cloudflare LLM Fallback) mit strikter JSON-Action-Ausgabe & URL-Whitelist
  journal/
    journal.go           # Ring-Buffer ausgeführter Aktionen + "rückgängig" (Ctrl+Z + Protokoll)
  engine/
    engine.go            # Zustandsmaschine (Epoch/Barge-In, Dry-Run/Live Toggle, Confirm-Gate nur für Löschen/Senden, Latenz-Telemetrie)
```

## 4. Kern-Entscheidungen (bewusst pragmatisch für Release HEUTE)
1. **WinMM `waveIn` statt WASAPI-COM für Audio v0.1:**
   - Reines `winmm.dll` (`waveInOpen`, `waveInPrepareHeader`, `waveInAddBuffer`, `waveInStart`) braucht ~180 Zeilen Go, funktioniert auf jedem Windows-11-Standardmikrofon (inkl. Intel Smart Sound 4-ch, da Windows Audio Session automatisch 16 kHz Mono heruntermsicht!) und vermeidet fragile WASAPI-COM-vtable-Offsets am Release-Tag.
2. **Capture-Strategie (DXGI + HDR-LUT mit sofortigem GDI-Fallback):**
   - Primär DXGI `IDXGIOutputDuplication` mit 64-KB FP16→sRGB-Tone-Mapping-LUT für HDR-Displays.
   - Falls DXGI `WAIT_TIMEOUT` (kein neues Frame weil Desktop statisch!) oder `DXGI_ERROR_UNSUPPORTED` liefert: sofortiges Wiederverwenden des letzten gecachten DXGI-Frames bzw. Fallback auf `BitBlt` (GDI) — **niemals ein Absturz oder Schwarzbild**.
3. **Natives Win32 Overlay statt externer GUI-Bibliothek:**
   - Kompakte Status-Pille oben rechts (`280×42` @ 100% DPI, skaliert nach Monitor-DPI) via `CreateWindowExW` + `UpdateLayeredWindow` + `WDA_EXCLUDEFROMCAPTURE`.
   - Kein Fullscreen-Fenster, kein Colorkey (HDR-sicher!).
   - Ziel-Ring (`72×72`) erscheint für 450 ms exakt über der Zielkoordinate (klick-durchlässig via `WS_EX_TRANSPARENT`).
4. **Live-Modus vs. Dry-Run:**
   - Standardstart: **`--live` opt-in oder direkter Live-Modus per Hotkey `Strg+Umschalt+F9`** (Standard: Live-Modus aktiv für sofortiges Skydive-Gefühl beim Testen, mit `--dry-run` Flag zum gefahrlosen Üben; nur explizit destruktive Befehle wie „löschen / formatieren / senden“ verlangen Bestätigung „ja“).
5. **Konfiguration & Secrets:**
   - Liest beim Start in Reihenfolge: CLI-Flags → Umgebungsvariablen (`STURZFLUG_CF_TOKEN` / `CLOUDFLARE_WINDIVE_AI_TOKEN`, `STURZFLUG_CF_ACCOUNT_ID` / `CLOUDFLARE_WINDIVE_ACCOUNT_ID`) → `%APPDATA%\Sturzflug\config.json` → optional `.env` im Nutzerprofil (nur wenn vorhanden, ohne Secrets zu loggen).
   - `sturzflug setup` führt interaktiv in 30 Sekunden durch Token-Eingabe & Mikrofontest.

## 5. Verifikation & Release-Kriterien für heute
1. `go test -race ./...` grün (Unit-Tests für Tier-0 Deutsch, Deictic, Clef-2-Grid-Geometrie & Parser, Privacy-Guard, Action-Journal, DPI/VirtualDesk-Mathematik, Planner-JSON-Parser).
2. `go build -trimpath -ldflags="-s -w" -o dist/sturzflug.exe ./cmd/sturzflug` mit `CGO_ENABLED=0`.
3. Echter Live-E2E-Test auf `DENEBOLA`:
   - `sturzflug doctor` (Hardware, Mikrofon, Display/HDR, Cloudflare STT + Clef-2 Ping).
   - `sturzflug test-shot --target "Chatbox"` gegen echtes Antigravity-Fenster → prüft Treffer + Overlay-Bild (ohne Schwarzbild, ohne Self-Pollution).
   - Echte Audio-Pipeline-Probe (deutsches WAV → Nova-3 → Tier-0 / Clef-2 → Dry-Run-Koordinate).
4. Council-Diff-Review (`kaprek council --diff`), Anti-Slop-geprüftes deutsches + englisches `README.md`, `LICENSE` (Apache-2.0), fertige `dist/Sturzflug-v0.1.0-windows-amd64.zip`.
