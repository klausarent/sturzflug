# Sturzflug

German-first voice desktop control for Windows 11 in a single `~7.8 MB` pure-Go executable (`sturzflug.exe`, `CGO_ENABLED=0`). No Python, no CUDA, and no multi-gigabyte local model downloads.

Say **"Luno, öffne Chrome"** (hands-free live WebSocket streaming, with optional `F9` push-to-talk). Common desktop actions (app switching, websites, direct web searches, scrolling, dictation, hotkeys, self-corrections, and *„rückgängig“* undo) execute locally in under `5 ms`. Visual click targets resolve in three stages: Win32 child controls (`< 1 ms`), native Windows UI-Automation (`58–70 ms` offline, zero cloud tokens), and a 2-stage coarse-to-fine coordinate grid powered by Cloudflare `@cf/cloudflare/clef-2` as fallback for unlabeled or ambiguous UI elements.

> Deutsche Version: [README.md](README.md)

## Key Capabilities

- **Single Portable Executable:** `~7.8 MB` Go `1.27.5` binary using native Win32 and COM APIs (`winmm.dll`, `user32.dll`, `gdi32.dll`, `shell32.dll`, `UIAutomationCore.dll`). Runs on standard Windows 11 laptops without a dedicated GPU.
- **Multimodal `Gemini Live` + Single-Token Cloudflare Fallback:** When `GEMINI_API_KEY` is present (`--live auto`), Sturzflug streams 16 kHz PCM audio directly into **Gemini 4 Live**, which inspects live UIA elements + screen frames on demand (`observe_screen`) and invokes desktop tools (`click_id`, `open_app`, `type_text`, `hotkey`, `scroll`) directly — with an instant `Ctrl+Shift+M` mute toggle (zero background audio while muted; `F9` still works). Without a Gemini key, one Cloudflare Workers AI token powers Whisper STT (`@cf/openai/whisper-large-v3-turbo`), `Clef-2` visual grounding, and cloud planning (`@cf/meta/llama-3.3-70b-instruct-fp8-fast`).
- **German-First Interaction:** Spoken German domains (*„geh auf heise punkt de“*), direct searches (*„such auf YouTube nach …“*), spoken self-corrections (*„nee, auf YouTube“*), umlaut-safe Unicode typing (`ä, ö, ü, ß`), cursor-anchored deictics (*„klick hier“*, *„dort drüben“*), and an action journal for undo.
- **3-Stage Grounding (`Win32` → `UIA` → `Clef-2`) & Screen-Aware UIA Planner:** Resolves native controls and labeled Electron/browser elements locally via Win32 or Windows UI-Automation (`58–70 ms`, 0 cloud tokens). For natural multi-step or in-app requests, the planner inspects the numbered live UIA elements of the active window plus open apps, clicking directly by element ID (`click_id`) or re-observing once after switching apps (`reobserve`), and falls back to the `8×5` + `5×5` `Clef-2` grid only for unlabeled icons or canvases.
- **Built-In Privacy Guard & User Takeover:** Blocks screenshot uploads automatically whenever a password manager (`1Password`, `Bitwarden`, `KeePass`, `KeePassXC`), Windows Security, an incognito window, a Win32 `ES_PASSWORD` field, or a UIA password field is present. `WH_KEYBOARD_LL` swallows `F9` so target apps stay undisturbed, while `Esc`, `Pause`, or manual mouse movement aborts active multi-step plans immediately.
- **HDR-Safe Native Luno HUD:** Uses `UpdateLayeredWindow` with premultiplied BGRA and `WDA_EXCLUDEFROMCAPTURE` for a compact top-right Luno avatar and hollow target ring without full-screen overlays or screenshot self-pollution.

## Quick Start

```powershell
.\sturzflug.exe setup
.\sturzflug.exe doctor
.\sturzflug.exe          # Live mode (hold F9 to speak)
.\sturzflug.exe --dry-run # Dry-run simulation
```

## Build from Source (Go 1.27.5, Windows)

```powershell
$env:CGO_ENABLED = "0"
go test ./...
go build -trimpath -ldflags="-s -w" -o dist/sturzflug.exe ./cmd/sturzflug
```

## License

Clean-room Go implementation licensed under **Apache-2.0** ([LICENSE](LICENSE)). Independent open-source project, not affiliated with OpenAI or Microsoft.
