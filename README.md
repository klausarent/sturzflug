# Sturzflug

Sprachsteuerung für Windows 11 auf Deutsch als einzelne Go-Datei (`sturzflug.exe`, `~7,8 MB`, `CGO_ENABLED=0`). Kein Python, kein CUDA, keine 3-GB-Modelle auf der Platte.

Sag **„Luno, öffne Chrome“** oder zuerst **„Luno“** und dann deinen Befehl (optional geht weiterhin `F9` gedrückt halten). Einfache Befehle wie App-Wechsel, Webseiten, Suche, Scrollen, Diktat und *„rückgängig“* laufen in unter `5 ms` lokal ab. Visuelle Klickziele löst Sturzflug dreistufig auf: zuerst lokal per Win32 (`< 1 ms`) und Windows UI-Automation (`58–70 ms`, offline), erst bei mehrdeutigen oder unbeschrifteten Zielen per zweistufigem Koordinatenraster über Cloudflare `@cf/cloudflare/clef-2`.

> English version: [README.en.md](README.en.md)

## Was Sturzflug anders macht

- **Eine Datei, sofort startklar:** Herunterladen, entpacken, einmal `sturzflug setup` ausführen, fertig. Läuft auch auf Notebooks ohne dedizierte Grafikkarte.
- **Multimodaler `Gemini Live`-Modus + 1-Token-Cloudflare-Modus:** Liegt ein `GEMINI_API_KEY` vor, streamt Sturzflug Audio direkt in **Gemini 4 Live** (`--live auto`), der live UIA-Elemente + Bildschirmfoto abruft und direkt Desktop-Tools (`click_id`, `open_app`, `type_text`, `hotkey`, `scroll`) ausführt — ganz ohne Regex-Sonderfälle. Ohne Gemini-Key läuft alles über einen einzigen Cloudflare Workers AI Token (`@cf/openai/whisper-large-v3-turbo`, `@cf/cloudflare/clef-2`, `@cf/meta/llama-3.3-70b-instruct-fp8-fast`). Wer lokal ein Ollama-Modell (`qwen2.5:3b`) oder einen OpenAI-kompatiblen Whisper-Server betreibt, kann beides direkt einbinden.
- **Deutsch von Grund auf:** Gesprochene Domains (*„geh auf heise punkt de“*), Direktsuchen (*„such auf YouTube nach …“*), Umlaut-sicheres Tippen (`ä, ö, ü, ß`), Ortsbezüge am Mauszeiger (*„klick hier“*, *„dort drüben“*, *„das da“*) und *„rückgängig“* mit Aktionsprotokoll.
- **Dreistufiges Grounding (`Win32` → `UIA` → `Clef-2`) & Live-UIA-Planer:** Standard-Controls und beschriftete Electron-/Browser-Felder findet Sturzflug direkt lokal per Win32 oder Windows UI-Automation (`58–70 ms`, 0 Cloud-Tokens). Bei freien oder mehrstufigen Aufträgen sieht der Planer die durchnummerierten UIA-Elemente des aktiven Fensters plus die offenen Apps und klickt direkt per Element-ID (`click_id`) oder beobachtet nach einem App-Wechsel einmalig neu (`reobserve`). Erst bei unbeschrifteten Icons oder Canvas-Flächen greift das zweistufige `Clef-2`-Raster (`8×5` grob, `5×5` fein).
- **Privat-Schutz ab Werk:** Sobald ein Passwortmanager (`1Password`, `Bitwarden`, `KeePass`, `KeePassXC`), Windows-Sicherheit, ein Inkognito-Fenster, ein Win32-Passwortfeld (`ES_PASSWORD`) oder ein UIA-Passwortfeld im Vordergrund steht, blockiert Sturzflug den Screenshot-Upload automatisch.
- **Sofortige Übernahme:** Ein globales `WH_KEYBOARD_LL`-Hook schluckt `F9`, damit die Taste keine Ziel-App stört. Sobald du während eines mehrstufigen Plans selbst die Maus bewegst oder `Esc`/`Pause` drückst, bricht der Plan sofort ab.

## Gemessene Werte auf Windows 11

Gemessen auf einem Windows-11-Laptop (`3200×2000`, 200 % DPI, HDR aktiv) mit `sturzflug.exe` v0.1.0:

| Schritt | Messwert | Bemerkung |
|---|---|---|
| Binary-Größe | `~7,8 MB` | Pure Go `1.27.5`, `CGO_ENABLED=0`, keine externen DLLs |
| Tier-0-Befehl (App, URL, Suche, Hotkey, Scroll) | `< 5 ms` | Komplett lokal, 0 API-Aufrufe |
| Lokale Zielsuche (Windows UI-Automation) | `58–70 ms` | Offline, 0 Tokens, auch in Electron/Chrome/Antigravity |
| Lokaler Qwen-Entscheider (`qwen2.5:3b` + Veto) | `64–97 ms` | Warm auf RTX 5070, schattenseitig oder aktiv zuschaltbar |
| Adaptiver `F9`-Nachlauf bei klarem Sprachende | `80 ms` | Verkürzt 250 ms automatisch bei sauberer Stille |
| 2-Stufen-Grounding (`@cf/cloudflare/clef-2`) | `517–659 ms` | Fallback bei mehrdeutigen oder unbeschrifteten Zielen |

## Schnellstart

1. **`Sturzflug-v0.1.0-windows-amd64.zip`** von den Releases herunterladen und entpacken (oder selbst bauen, siehe unten).
2. Einen **Cloudflare Workers AI Token** anlegen (`Workers AI: Read + Write` unter `dash.cloudflare.com`) und die 32-stellige Account-ID kopieren.
3. Einmal einrichten und prüfen:

```powershell
.\sturzflug.exe setup
.\sturzflug.exe doctor
```

4. Starten:

```powershell
# Live-Modus (führt Klicks und Befehle direkt aus)
.\sturzflug.exe

# Simulationsmodus zum risikofreien Testen (zeigt Zielringe, klickt noch nicht)
.\sturzflug.exe --dry-run
```

## Steuerung & Hotkeys

| Auslöser | Funktion |
|---|---|
| **„Luno, …“** sagen | Freihändig direkt ausführen (z. B. *„Luno, öffne Chrome“*) |
| **„Luno“** sagen (Pause) | Luno leuchtet türkis und hört 8 Sekunden aktiv auf den nächsten Befehl |
| `F9` gedrückt halten | Optionales Push-to-Talk (funktioniert auch im Stumm-Modus; Taste wird abgefangen) |
| `Strg + Umschalt + M` | Mikrofon sofort stummschalten / Freihand umschalten (0 Hintergrund-Audio im Stumm-Modus) |
| `Strg + Umschalt + F9` | Zwischen Live-Modus und Dry-Run umschalten |
| `Pause` oder `Esc` | Laufenden Plan sofort abbrechen |
| Eigene Mausbewegung | Bricht mehrstufige Pläne sofort ab (User-Takeover) |
| `Strg + C` im Terminal | Sturzflug sauber beenden |

## Beispielbefehle auf Deutsch

- **Apps & Fenster:** *„öffne Chrome“*, *„wechsel zu Outlook“*, *„starte Rechner“*, *„öffne Terminal“*
- **Web & Suche:** *„geh auf heise punkt de“*, *„such auf YouTube nach Go Tutorial“*, *„google nach Wetter Berlin“*
- **Klicken & Zeiger:** *„klick auf die Chatbox“*, *„doppelklick auf Einstellungen“*, *„klick hier“*, *„rechtsklick da“*, *„klick auf diesen Button dort drüben“*
- **Text & Steuerung:** *„schreib Hallo zusammen“*, *„scroll runter“*, *„neuer Tab“*, *„Tab schließen“*, *„zurück“*, *„rückgängig“*
- **Mehrstufig:** *„klick in die Chatbox und schreib Hallo Welt“*, *„such nach Heise News und klick auf das erste Ergebnis“*

## Selbst bauen (Go 1.27.5, Windows)

```powershell
$env:CGO_ENABLED = "0"
go test ./...
go build -trimpath -ldflags="-s -w" -o dist/sturzflug.exe ./cmd/sturzflug
```

Einzelnes Grounding-Ziel ohne Mikrofon testen:

```powershell
.\dist\sturzflug.exe test-shot --target "Chatbox" --out artifacts\proof.png
```

## Konfiguration & lokale Modelle

Die Konfiguration liegt unter `%APPDATA%\Sturzflug\config.json` und lässt sich per Umgebungsvariablen überschreiben (`STURZFLUG_CF_ACCOUNT_ID`, `STURZFLUG_CF_TOKEN`, `STURZFLUG_STT_PROVIDER`, `STURZFLUG_STT_BASE_URL`, `STURZFLUG_PLANNER_MODE`, `STURZFLUG_OLLAMA_MODEL`).

- **Planer (`planner_mode: "auto"`):** Nutzt automatisch ein laufendes lokales Ollama (`http://127.0.0.1:11434`, Standard `qwen2.5:3b`) und weicht sonst auf Cloudflare `@cf/meta/llama-3.3-70b-instruct-fp8-fast` aus.
- **Lokaler Whisper-Server:** Mit `stt_provider: "openai-compat"` und `stt_base_url: "http://127.0.0.1:8080/v1"` arbeitet Sturzflug direkt mit einem lokalen `whisper.cpp`- oder `faster-whisper`-Server.

## Hinweis & Lizenz

Sturzflug ist eine eigenständige Clean-Room-Implementierung in Go unter der **Apache-2.0-Lizenz** ([LICENSE](LICENSE)). Das Projekt steht in keiner Verbindung zu OpenAI oder Microsoft. Jeder Nutzer lädt und betreibt die Software in eigener Verantwortung auf seinem System; zum gefahrlosen Ausprobieren gibt es `--dry-run`.
