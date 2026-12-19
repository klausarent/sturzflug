// Command luno-compare is the text-test CLI for the Luno model comparison
// (03-Vertrag.md). It runs the frozen JSONL cases against any
// OpenAI-compatible decision endpoint (mock or real model server), records
// one measurement per case and prints the split-separated summary. It never
// executes a Windows input: comparison mode is locked by construction.
//
// Usage:
//
//	luno-compare run    --cases 04-Testfaelle.jsonl [--out messwerte.jsonl]
//	luno-compare probe  --utterance "Stopp" [--app Desktop] [--elements '[{"id":"a","role":"Edit","name":"Chatbox"}]']
//	luno-compare models
//
// Common flags: --base-url (default http://127.0.0.1:18470/v1),
// --model (default luno-test), --timeout (default 5s),
// --apps (comma-separated fallback whitelist).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/klausarent/sturzflug/internal/comparetest"
	"github.com/klausarent/sturzflug/internal/modelcmp"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "Verwendung: luno-compare run|probe|models [Optionen]")
		os.Exit(2)
	}
	cmd := os.Args[1]
	args := os.Args[2:]

	baseURL := flag.NewFlagSet(cmd, flag.ExitOnError)
	base := baseURL.String("base-url", "http://127.0.0.1:18470/v1", "Basis-URL ohne abschließenden Schrägstrich")
	model := baseURL.String("model", "luno-test", "Modell-ID")
	timeout := baseURL.Duration("timeout", 5*time.Second, "Timeout je Anfrage (keine Wiederholungen)")
	appsFlag := baseURL.String("apps", "Chrome,Excel,Outlook", "Zugelassene Apps (Fallback, falls ein Fall keine eigenen nennt)")
	token := baseURL.String("token", "", "Optionales Bearer-Token (wird nie ausgegeben)")
	norm := baseURL.String("normalization", modelcmp.NormalizationVersion, "Normalisierungs-Version der Messreihe (Messbedingung, wird in jede Messung geschrieben)")

	var casesPath, outPath, utterance, app, elementsJSON string
	switch cmd {
	case "run":
		baseURL.StringVar(&casesPath, "cases", "", "Pfad zu den Testfällen (JSONL)")
		baseURL.StringVar(&outPath, "out", "", "Messwerte als JSONL hierher schreiben (optional)")
	case "probe":
		baseURL.StringVar(&utterance, "utterance", "", "Einzelne Äußerung testen")
		baseURL.StringVar(&app, "app", "Test", "App-Name für den Probe-Fall")
		baseURL.StringVar(&elementsJSON, "elements", "[]", "Elemente als JSON-Array")
	}
	_ = baseURL.Parse(args)

	apps := splitCSV(*appsFlag)
	client, err := modelcmp.New(modelcmp.Options{
		BaseURL: *base, Model: *model, Token: *token, Timeout: *timeout, AllowedApps: apps,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "Konfiguration:", err)
		os.Exit(2)
	}
	ctx := context.Background()

	switch cmd {
	case "models":
		ids, err := client.Models(ctx)
		if err != nil {
			fmt.Fprintln(os.Stderr, "models:", err)
			os.Exit(1)
		}
		fmt.Println("Verfügbare Modelle:", strings.Join(ids, ", "))
		found := false
		for _, id := range ids {
			if id == *model {
				found = true
			}
		}
		if !found {
			fmt.Fprintf(os.Stderr, "WARNUNG: konfiguriertes Modell %q nicht in /v1/models\n", *model)
			os.Exit(1)
		}
	case "probe":
		var elems []modelcmp.Element
		if err := json.Unmarshal([]byte(elementsJSON), &elems); err != nil {
			fmt.Fprintln(os.Stderr, "elements:", err)
			os.Exit(2)
		}
		guard := modelcmp.NewGuard()
		b := guard.Bind(1, app)
		start := time.Now()
		prop, err := client.Decide(ctx, guard, b, modelcmp.Input{Utterance: utterance, App: app, Elements: elems})
		dur := time.Since(start)
		if err != nil {
			fmt.Printf("FEHLER nach %.1f ms: %v (Vorschlag wird NICHT ausgeführt)\n", float64(dur.Microseconds())/1000.0, err)
			os.Exit(1)
		}
		fmt.Printf("Vorschlag nach %.1f ms: action=%q target=%q text=%q (Vergleichsmodus: nur protokolliert, keine Ausführung)\n",
			float64(dur.Microseconds())/1000.0, prop.Action, prop.Target, prop.Text)
	case "run":
		if casesPath == "" {
			fmt.Fprintln(os.Stderr, "--cases fehlt")
			os.Exit(2)
		}
		f, err := os.Open(casesPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		cases, err := comparetest.LoadCases(f)
		_ = f.Close()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		// Per-case whitelists: the client validates with the case override
		// set by the runner, so construct it with the fallback list.
		fmt.Println("Normalisierung:", *norm)
		ms := comparetest.Run(ctx, client, cases, comparetest.Options{ModelVersion: *model, AllowedApps: apps, Normalization: *norm})
		if outPath != "" {
			if err := writeMeasurements(outPath, ms); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Println("Messwerte:", outPath)
		}
		fmt.Print(comparetest.FormatSummary(comparetest.Summarize(ms)))
	default:
		fmt.Fprintln(os.Stderr, "Unbekanntes Kommando:", cmd)
		os.Exit(2)
	}
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func writeMeasurements(path string, ms []comparetest.Measurement) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, m := range ms {
		if err := enc.Encode(m); err != nil {
			return err
		}
	}
	return nil
}
