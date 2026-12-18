# Sturzflug

Sprachsteuerung für Windows 11 auf Deutsch als einzelne Go-Datei (`sturzflug.exe`, `7,6 MB`, `CGO_ENABLED=0`). Kein Python, kein CUDA, keine 3-GB-Modelle auf der Platte.

Sag **„Luno, öffne Chrome“** oder zuerst **„Luno“** und dann deinen Befehl (optional geht weiterhin `F9` gedrückt halten). Einfache Befehle wie App-Wechsel, Webseiten, Suche, Scrollen, Diktat und *„rückgängig“* laufen in unter `5 ms` lokal ab. Visuelle Klickziele löst Sturzflug über Win32-Controls oder ein zweistufiges Koordinatenraster mit Cloudflare `@cf/cloudflare/clef-2` auf. Das greift auch in Electron- und Dark-Mode-Apps ohne Windows-UIA-Baum.

> English version: [README.en.md](README.en.md)

## Was Sturzflug anders macht

- **Eine Datei, sofort startklar:** Herunterladen, entpacken, einmal `sturzflug setup` ausführen, fertig. Läuft auch auf Notebooks ohne dedizierte Grafikkarte.
- **Ein einziger API-Token reicht:** Über Cloudflare Workers AI laufen deutsche Spracherkennung (`@cf/deepgram/nova-3`, Fallback `@cf/openai/whisper-large-v3-turbo`), visuelles Grounding (`@cf/cloudflare/clef-2`) und der Cloud-Planer (`@cf/meta/llama-3.3-70b-instruct-fp8-fast`) mit demselben Token. Wer lokal ein Ollama-Modell (`qwen2.5:3b`) oder einen OpenAI-kompatiblen Whisper-Server betreibt, kann beides direkt einbinden.
- **Deutsch von Grund auf:** Gesprochene Domains (*„geh auf heise punkt de“*), Direktsuchen (*„such auf YouTube nach …“*), Umlaut-sicheres Tippen (`ä, ö, ü, ß`), Ortsbezüge am Mauszeiger (*„klick hier“*, *„dort drüben“*, *„das da“*) und *„rückgängig“* mit Aktionsprotokoll.
- **Zweistufiges `Clef-2`-Raster für Electron-Apps:** Wo klassische Windows-Accessibility-Bäume leer bleiben (etwa in VS Code, Antigravity oder Browser-Canvas-Oberflächen), legt Sturzflug zuerst ein `8×5`-Grobraster über den Screenshot und zoomt danach mit einem `5×5`-Feinraster auf den Original-Ausschnitt.
- **Privat-Schutz ab Werk:** Sobald ein Passwortmanager (`1Password`, `Bitwarden`, `KeePass`, `KeePassXC`), Windows-Sicherheit, ein Inkognito-Fenster oder ein Win32-Passwortfeld (`ES_PASSWORD`) im Vordergrund steht, blockiert Sturzflug den Screenshot-Upload automatisch.
- **Sofortige Übernahme:** Ein globales `WH_KEYBOARD_LL`-Hook schluckt `F9`, damit die Taste keine Ziel-App stört. Sobald du während eines mehrstufigen Plans selbst die Maus bewegst oder `Esc`/`Pause` drückst, bricht der Plan sofort ab.

## Gemessene Werte auf Windows 11

Gemessen auf einem Windows-11-Laptop (`3200×2000`, 200 % DPI, HDR aktiv) mit `sturzflug.exe` v0.1.0:

| Schritt | Messwert | Bemerkung |
|---|---|---|
| Binary-Größe | `7,6 MB` | Pure Go `1.27.5`, `CGO_ENABLED=0`, keine externen DLLs |
| Tier-0-Befehl (App, URL, Suche, Hotkey, Scroll) | `< 5 ms` | Komplett lokal, 0 API-Aufrufe |
| Bildschirm-Capture (`3200×2000` HDR) | `68–86 ms` | DWM SDR-Tonemapping, kein HDR-Auswaschen |
| Spracherkennung (`@cf/deepgram/nova-3`, DE) | `225–263 ms` | Warm über HTTP/2 Keep-Alive |
| 2-Stufen-Grounding (`@cf/cloudflare/clef-2`) | `538–659 ms` | Stufe 1 (`8×5`) + Stufe 2 (`5×5`) auf Electron Dark-UI |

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
| `F9` gedrückt halten | Optionales Push-to-Talk (ohne Startwort; Taste wird abgefangen) |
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
