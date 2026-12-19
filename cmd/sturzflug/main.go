//go:build windows

package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/klausarent/sturzflug/internal/buildinfo"
	"github.com/klausarent/sturzflug/internal/config"
	"github.com/klausarent/sturzflug/internal/engine"
	"github.com/klausarent/sturzflug/internal/grounding"
	"github.com/klausarent/sturzflug/internal/privacy"
	"github.com/klausarent/sturzflug/internal/stt"
	"github.com/klausarent/sturzflug/internal/win32"
)

var version = buildinfo.Version

func main() {
	if len(os.Args) < 2 {
		if err := runAssistant(nil); err != nil {
			fmt.Fprintf(os.Stderr, "Fehler: %v\n", err)
			os.Exit(1)
		}
		return
	}

	switch strings.ToLower(strings.TrimSpace(os.Args[1])) {
	case "run":
		if err := runAssistant(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Fehler: %v\n", err)
			os.Exit(1)
		}
	case "doctor":
		if err := runDoctor(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Doctor-Fehler: %v\n", err)
			os.Exit(1)
		}
	case "test-shot":
		if err := runTestShot(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Test-Shot-Fehler: %v\n", err)
			os.Exit(1)
		}
	case "setup":
		if err := runSetup(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Setup-Fehler: %v\n", err)
			os.Exit(1)
		}
	case "version", "--version", "-v":
		fmt.Printf("%s (windows/amd64, Go Pure Win32)\n", buildinfo.Banner("version"))
	case "help", "--help", "-h":
		printUsage()
	default:
		// Allow flags directly on default command (e.g. sturzflug --dry-run)
		if strings.HasPrefix(os.Args[1], "-") {
			if err := runAssistant(os.Args[1:]); err != nil {
				fmt.Fprintf(os.Stderr, "Fehler: %v\n", err)
				os.Exit(1)
			}
			return
		}
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Printf(`Sturzflug v%s — Deutsch-First Sprach-Desktop-Assistent für Windows 11

Verwendung:
  sturzflug [run] [Optionen]     Startet den Echtzeit-Sprachassistenten (F9 halten zum Sprechen)
  sturzflug setup                Interaktiver 30-Sekunden-Einrichtungsassistent
  sturzflug doctor               Prüft Mikrofon, Display/DPI, Cloudflare STT/Clef-2 und Ollama
  sturzflug test-shot --target X Testet visuelles 2-Stufen-Grounding live auf dem Bildschirm
  sturzflug version              Zeigt Version und Build-Info

Optionen für run:
  --live <modus>          Multimodaler Live-Modus: auto (Standard: Gemini Live falls GEMINI_API_KEY da), gemini, off
  --live-model <modell>   Gemini-Live-Modell (Standard: models/gemini-4-live)
  --wake-word <wort>      Startwort (Standard: luno)
  --ptt                   Nur Push-to-Talk (F9) statt dauerhaftem Startwort (0 Hintergrund-Audio)
  --say "<text>"          Reproduzierbarer Streaming-Test (Wort für Wort, "..." = Pause)
  --wav-test <ordner>     WAV-Testmodus: Szenario-WAVs statt Mikrofon einspeisen (3x-Regel, Dry-Run)
  --wav-repeat <n>        Wiederholungen je WAV-Fall (Standard: 3)
  --wav-live              WAV-Test wirklich ausführen statt Dry-Run (ausdrückliche Entscheidung)
  --stt <provider>        Classic-STT-Provider (cf-whisper, cf-nova3, openai-compat)
  --local-selector <mod>  Lokaler Qwen-Entscheider im Classic-Modus: active, shadow, off
  --dry-run               Simulationsmodus (zeigt Ziele & Klicks, klickt aber nicht)
  --compare               Vergleichsmodus: Adapter-Modell schlägt nur vor, alle Windows-Eingaben gesperrt
  --compare-url <url>     Vergleichs-Adapter Basis-URL (Standard: http://127.0.0.1:18470/v1)
  --compare-model <id>    Vergleichs-Modell-ID (Standard: luno-test)
  --no-overlay            Ohne Luno-Avatar-Overlay starten
  --no-privacy-guard      Passwortmanager-Schutz deaktivieren
  --config <pfad>         Eigene config.json laden
`, version)
}

func runAssistant(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	dryRun := fs.Bool("dry-run", false, "Nur simulieren, keine echten Klicks/Eingaben senden")
	noOverlay := fs.Bool("no-overlay", false, "Luno-Avatar-Overlay deaktivieren")
	noPrivacy := fs.Bool("no-privacy-guard", false, "Passwortmanager-Schutz deaktivieren")
	pttOnly := fs.Bool("ptt", false, "Nur F9 Push-to-Talk statt Startwort Luno")
	wakeWord := fs.String("wake-word", "", "Eigenes Startwort (Standard: luno)")
	sayScript := fs.String("say", "", "Simuliert Live-Sprache Wort für Wort (\"...\" = Satzpause)")
	wavTestDir := fs.String("wav-test", "", "WAV-Testmodus: Ordner mit Szenario-WAVs statt Mikrofon (Dry-Run)")
	wavRepeat := fs.Int("wav-repeat", 3, "Wiederholungen je WAV-Fall (3x-Regel)")
	wavLive := fs.Bool("wav-live", false, "WAV-Test wirklich ausführen statt Dry-Run")
	sttFlag := fs.String("stt", "", "STT-Provider überschreiben (cf-whisper, cf-nova3, openai-compat)")
	selFlag := fs.String("local-selector", "", "Lokaler Qwen-Entscheider (active, shadow, off)")
	liveFlag := fs.String("live", "", "Multimodaler Live-Modus (auto, gemini, off)")
	liveModelFlag := fs.String("live-model", "", "Gemini-Live-Modell (Standard: models/gemini-4-live)")
	compareFlag := fs.Bool("compare", false, "Vergleichsmodus (03-Vertrag): Modellvorschläge nur protokollieren, KEINE Windows-Eingaben")
	compareURLFlag := fs.String("compare-url", "", "Vergleichs-Adapter Basis-URL (Standard: http://127.0.0.1:18470/v1, Tunnel: http://127.0.0.1:18471/v1)")
	compareModelFlag := fs.String("compare-model", "", "Vergleichs-Modell-ID (Standard: luno-test)")
	cfgPath := fs.String("config", "", "Pfad zur config.json")
	_ = fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return fmt.Errorf("Konfiguration konnte nicht geladen werden: %w", err)
	}
	if *dryRun {
		cfg.DryRun = true
	}
	if *noOverlay {
		cfg.ShowOverlay = false
	}
	if *noPrivacy {
		cfg.PrivacyGuard = false
	}
	if *pttOnly {
		cfg.WakeMode = false
	}
	if strings.TrimSpace(*wakeWord) != "" {
		cfg.WakeWord = strings.TrimSpace(*wakeWord)
	}
	if strings.TrimSpace(*sttFlag) != "" {
		cfg.STTProvider = strings.TrimSpace(*sttFlag)
	}
	if strings.TrimSpace(*selFlag) != "" {
		cfg.LocalSelectorMode = strings.TrimSpace(*selFlag)
	}
	if strings.TrimSpace(*liveFlag) != "" {
		cfg.LiveMode = strings.TrimSpace(*liveFlag)
	}
	if strings.TrimSpace(*liveModelFlag) != "" {
		cfg.GeminiLiveModel = strings.TrimSpace(*liveModelFlag)
	}
	if *compareFlag {
		cfg.CompareMode = true
	}
	if strings.TrimSpace(*compareURLFlag) != "" {
		cfg.CompareBaseURL = strings.TrimRight(strings.TrimSpace(*compareURLFlag), "/")
	}
	if strings.TrimSpace(*compareModelFlag) != "" {
		cfg.CompareModel = strings.TrimSpace(*compareModelFlag)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	eng := engine.New(cfg)
	if strings.TrimSpace(*sayScript) != "" {
		return eng.SimulateSay(ctx, strings.TrimSpace(*sayScript))
	}
	if strings.TrimSpace(*wavTestDir) != "" {
		return eng.RunWAVTest(ctx, strings.TrimSpace(*wavTestDir), *wavRepeat, *wavLive)
	}

	if strings.EqualFold(cfg.LiveMode, "gemini") && !cfg.HasGemini() {
		fmt.Println("Hinweis: --live gemini gewählt, aber GEMINI_API_KEY fehlt.")
		return fmt.Errorf("GEMINI_API_KEY fehlt")
	}
	// Bei lokaler STT-Auswahl darf die Startprüfung nicht an
	// Cloud-Zugangsdaten scheitern — der lokale Pfad braucht keine
	// (Codex P0: die CLI konnte trotz voice_stt_provider=local an
	// einem cf-Provider ohne Cloudflare-Zugang sterben).
	if !cfg.UseLocalVoicePath() && !cfg.UseGeminiLive() && !cfg.HasCloudflare() && strings.HasPrefix(cfg.STTProvider, "cf-") {
		fmt.Println("Hinweis: Noch kein Cloudflare Workers AI Token konfiguriert.")
		fmt.Println("Führe einmal 'sturzflug setup' aus oder setze STURZFLUG_CF_ACCOUNT_ID + STURZFLUG_CF_TOKEN (oder GEMINI_API_KEY).")
		return fmt.Errorf("Cloudflare-Zugangsdaten fehlen")
	}
	// Widersprüchliche Audio-Auswahl (lokal + Gemini Live) früh und
	// klar ablehnen statt still einen anderen Pfad zu nehmen.
	if _, err := cfg.AudioRoute(); err != nil {
		return err
	}

	return eng.Run(ctx)
}

func runDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Pfad zur config.json")
	livePing := fs.Bool("ping", true, "Echten Cloudflare-Verbindungstest (Clef-2 + STT) ausführen")
	_ = fs.Parse(args)

	win32.EnablePerMonitorDPIV2()
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}

	fmt.Printf("=== Sturzflug Doctor v%s ===\n", version)
	bounds, dpi := win32.ActiveMonitorBounds()
	vdesk := win32.VirtualDesktopBounds()
	fmt.Printf("[OK] Display:       Aktiv %dx%d @ %d DPI (%.0f%%) | VirtualDesk (%d,%d)-(%d,%d)\n",
		bounds.Width(), bounds.Height(), dpi, float64(dpi)*100.0/96.0,
		vdesk.Left, vdesk.Top, vdesk.Right, vdesk.Bottom)

	// Capture probe
	cap := win32.NewCapturer()
	defer cap.Close()
	frame, err := cap.CaptureActiveMonitor()
	if err != nil {
		fmt.Printf("[FEHLER] Capture:   %v\n", err)
	} else {
		fmt.Printf("[OK] Capture:       %dx%d RGBA in %.1f ms (SDR-tonemapped via DWM)\n",
			frame.Image.Bounds().Dx(), frame.Image.Bounds().Dy(), frame.CaptureMs)
	}

	// Audio probe
	devs := win32.ListAudioInputDevices()
	if len(devs) == 0 {
		fmt.Println("[WARN] Mikrofon:    Keine WinMM-Aufnahmegeräte gefunden")
	} else {
		fmt.Printf("[OK] Mikrofone (%d): ", len(devs))
		names := make([]string, 0, len(devs))
		for _, d := range devs {
			names = append(names, fmt.Sprintf("[%d] %s (%dch)", d.ID, d.Name, d.Channels))
		}
		fmt.Println(strings.Join(names, ", "))
	}

	// UI-Automation probe
	fgDoc, _ := win32.ForegroundSnapshot()
	if uSnap, uErr := win32.DefaultUIA().SnapshotWindow(context.Background(), fgDoc.HWND, 350*time.Millisecond); uErr != nil {
		fmt.Printf("[WARN] UIA lokal:   %v\n", uErr)
	} else {
		fmt.Printf("[OK] UIA lokal:     %d interaktive Elemente in %.1f ms (Passwortfeld: %v)\n",
			len(uSnap.Elements), uSnap.LatencyMs, uSnap.HasPassword)
	}

	// Config & Gemini / Cloudflare status (NEVER prints keys or tokens!)
	if cfg.HasGemini() {
		fmt.Printf("[OK] Gemini Live:   Key geladen (Modus: %s, Modell: %s)\n", cfg.LiveMode, cfg.GeminiLiveModel)
	} else {
		fmt.Println("[INFO] Gemini Live: Kein GEMINI_API_KEY — nutzt Cloudflare-Modus")
	}
	if cfg.HasCloudflare() {
		fmt.Printf("[OK] Cloudflare:    Account %s...%s + Token geladen\n",
			cfg.CloudflareAccountID[:6], cfg.CloudflareAccountID[len(cfg.CloudflareAccountID)-4:])
	} else {
		fmt.Println("[INFO] Cloudflare:  Account-ID oder Token fehlt (optional im Gemini-Live-Modus)")
	}

	// Local Ollama check
	hc := &http.Client{Timeout: 1500 * time.Millisecond}
	if resp, err := hc.Get(strings.TrimRight(cfg.OllamaURL, "/") + "/api/tags"); err == nil {
		resp.Body.Close()
		fmt.Printf("[OK] Ollama lokal:  Erreichbar unter %s (Modell: %s)\n", cfg.OllamaURL, cfg.OllamaModel)
	} else {
		fmt.Printf("[INFO] Ollama:      Nicht gestartet — Cloud-Planer (%s) übernimmt automatisch\n", cfg.CFPlannerModel)
	}

	// Live API probe (respects Privacy Guard before uploading screenshot)
	if *livePing && cfg.HasCloudflare() && frame != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		fg, _ := win32.ForegroundSnapshot()
		if v := privacy.Check(cfg.PrivacyGuard, privacy.WindowInfo{
			ProcessName:       fg.ProcessName,
			Title:             fg.Title,
			HasPasswordFields: fg.HasPasswordFields,
		}); v.Blocked {
			fmt.Printf("[INFO] Clef-2 Ping: Übersprungen (%s)\n", v.Reason)
		} else {
			gr := grounding.NewClef2Grounder(grounding.Clef2Options{
				AccountID:   cfg.CloudflareAccountID,
				Token:       cfg.CloudflareToken,
				Model:       cfg.ClefModel,
				MaxW:        cfg.GrounderMaxW,
				MaxH:        cfg.GrounderMaxH,
				JPEGQuality: cfg.GrounderQuality,
			})
			res, err := gr.Ground(ctx, frame.Image, int(frame.Bounds.Left), int(frame.Bounds.Top), "Windows taskbar", false, -1, -1)
			if err != nil {
				fmt.Printf("[FEHLER] Clef-2:    %v\n", err)
			} else {
				fmt.Printf("[OK] Clef-2 Live:   Treffer (%d,%d) [%s/%s] in %.0f ms (S1:%.0fms S2:%.0fms)\n",
					res.ScreenX, res.ScreenY, res.CoarseCell, res.FineCell, res.LatencyMs, res.Stage1Ms, res.Stage2Ms)
			}
		}

		// Quick 0.5 s low-level PCM WAV reachability ping for STT endpoint
		sttClient := stt.New(stt.Options{
			Provider:            cfg.STTProvider,
			CloudflareAccountID: cfg.CloudflareAccountID,
			CloudflareToken:     cfg.CloudflareToken,
			Language:            cfg.Language,
		})
		pcm := make([]int16, 8000)
		for i := range pcm {
			if (i/18)%2 == 0 {
				pcm[i] = 1200
			} else {
				pcm[i] = -1200
			}
		}
		testWAV := win32.EncodeWAV16kMono(pcm)
		sRes, err := sttClient.Transcribe(ctx, testWAV)
		if err != nil {
			fmt.Printf("[FEHLER] STT Live:  %v\n", err)
		} else {
			fmt.Printf("[OK] STT Live:      %s erreichbar in %.0f ms\n", sRes.Provider, sRes.LatencyMs)
		}
	}
	return nil
}

func runTestShot(args []string) error {
	fs := flag.NewFlagSet("test-shot", flag.ExitOnError)
	target := fs.String("target", "Chatbox", "Zielbeschreibung (z. B. Chatbox, Einstellungen, Suchfeld)")
	out := fs.String("out", filepath.Join("artifacts", "test_shot.png"), "Ausgabepfad für das Beweis-PNG")
	cfgPath := fs.String("config", "", "Pfad zur config.json")
	_ = fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	eng := engine.New(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	res, err := eng.TestShot(ctx, *target, *out)
	if err != nil {
		return err
	}
	fmt.Printf("[TREFFER] %q -> (%d, %d) via %s [%s/%s | S1:%.0fms S2:%.0fms | Gesamt %.0f ms]\n",
		*target, res.ScreenX, res.ScreenY, res.Source, res.CoarseCell, res.FineCell, res.Stage1Ms, res.Stage2Ms, res.LatencyMs)
	if *out != "" {
		fmt.Printf("Beweisbild gespeichert: %s\n", *out)
	}
	return nil
}

func runSetup(args []string) error {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Zielpfad für config.json")
	_ = fs.Parse(args)

	cfg, _ := config.Load(*cfgPath)
	rd := bufio.NewReader(os.Stdin)

	fmt.Printf("=== Sturzflug v%s — Einrichtung (30 Sekunden) ===\n", version)
	fmt.Println("Du brauchst genau EINEN Cloudflare Workers AI API-Token (Berechtigung: Workers AI Read + Write).")
	fmt.Println("Kostenlose Registrierung & Zero-Data-Retention: https://dash.cloudflare.com")
	fmt.Println()

	fmt.Printf("Cloudflare Account-ID (32 Hex-Zeichen) [%s]: ", maskID(cfg.CloudflareAccountID))
	if line, _ := rd.ReadString('\n'); strings.TrimSpace(line) != "" {
		cfg.CloudflareAccountID = strings.TrimSpace(line)
	}
	if !config.IsValidAccountID(cfg.CloudflareAccountID) {
		return fmt.Errorf("ungültige Cloudflare Account-ID (erwartet 32 Hex-Zeichen)")
	}

	fmt.Print("Cloudflare Workers AI Token (leer lassen zum Beibehalten): ")
	if line, _ := rd.ReadString('\n'); strings.TrimSpace(line) != "" {
		cfg.CloudflareToken = strings.TrimSpace(line)
	}
	if strings.TrimSpace(cfg.CloudflareToken) == "" {
		return fmt.Errorf("Cloudflare Token darf nicht leer sein")
	}

	saved, err := config.Save(cfg, *cfgPath)
	if err != nil {
		return err
	}
	fmt.Printf("\n[OK] Konfiguration gespeichert unter: %s\n", saved)
	fmt.Println("Nächster Schritt: 'sturzflug doctor' prüfen und mit 'sturzflug' starten (F9 halten zum Sprechen)!")
	return nil
}

func maskID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) < 10 {
		return "nicht gesetzt"
	}
	return id[:6] + "..." + id[len(id)-4:]
}
