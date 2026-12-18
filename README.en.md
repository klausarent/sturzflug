# Sturzflug

German-first voice desktop control for Windows 11 in a single `7.6 MB` pure-Go executable (`sturzflug.exe`, `CGO_ENABLED=0`). No Python, no CUDA, and no multi-gigabyte local model downloads.

Say **"Luno, öffne Chrome"** (hands-free wake word, with optional `F9` push-to-talk). Common desktop actions (app switching, websites, direct web searches, scrolling, dictation, hotkeys, and *„rückgängig“* undo) execute locally in under `5 ms`. Visual click targets resolve via a fast Win32 child-control path or a 2-stage coarse-to-fine coordinate grid powered by Cloudflare `@cf/cloudflare/clef-2`, including dark-mode Electron apps with empty Windows UIA trees.

> Deutsche Version: [README.md](README.md)

## Key Capabilities

- **Single Portable Executable:** `7.6 MB` Go `1.27.5` binary using native Win32 APIs (`winmm.dll`, `user32.dll`, `gdi32.dll`, `shell32.dll`). Runs on standard Windows 11 laptops without an NVIDIA GPU.
- **One API Token Setup:** One Cloudflare Workers AI token (`Workers AI: Read + Write`) powers German speech recognition (`@cf/deepgram/nova-3`, fallback `@cf/openai/whisper-large-v3-turbo`), visual grounding (`@cf/cloudflare/clef-2`), and cloud multi-step planning (`@cf/meta/llama-3.3-70b-instruct-fp8-fast`). Local Ollama (`qwen2.5:3b`) and local OpenAI-compatible Whisper servers are supported as drop-in overrides.
- **German-First Interaction:** Spoken German domains (*„geh auf heise punkt de“*), direct searches (*„such auf YouTube nach …“*), umlaut-safe Unicode/clipboard typing (`ä, ö, ü, ß`), cursor-anchored deictics (*„klick hier“*, *„dort drüben“*), and an action journal for undo.
- **2-Stage `Clef-2` Grid Grounding:** When Windows UIA returns an empty tree (Electron apps like VS Code or Antigravity, browser canvases), Sturzflug renders an `8×5` coarse grid over the screenshot and follows up with a `5×5` zoomed crop from the original full-resolution capture.
- **Built-In Privacy Guard & User Takeover:** Blocks screenshot uploads automatically whenever a password manager (`1Password`, `Bitwarden`, `KeePass`, `KeePassXC`), Windows Security, an incognito window, or a Win32 `ES_PASSWORD` field is focused. `WH_KEYBOARD_LL` swallows `F9` so target apps stay undisturbed, while `Esc`, `Pause`, or manual mouse movement aborts active multi-step plans immediately.
- **HDR-Safe Native HUD:** Uses `UpdateLayeredWindow` with premultiplied BGRA and `WDA_EXCLUDEFROMCAPTURE` for a compact top-right status pill and hollow target ring without full-screen overlays or screenshot self-pollution.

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
