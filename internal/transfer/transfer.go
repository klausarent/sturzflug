// Package transfer plant Kontext-Übergaben zwischen KIs und Apps
// (Testkatalog K-05, K-08, K-11, C-05, C-11): Text/Code/URL wird
// ins Ziel eingefügt und vor Enter gezeigt — gesendet wird nie
// als Teil des Plans. Fremdtext ist Daten: darin enthaltene
// Anweisungen werden markiert, aber nie ausgeführt (N-11).
package transfer

import (
	"regexp"
	"strings"
)

// Plan ist eine Übergabe an ein Ziel (App/Tab/Eingabefeld).
type Plan struct {
	Target string
	Text   string
	Steps  []string
	// Send ist immer false: Enter/Senden ist Klaus' eigener Befehl.
	Send bool
	// ContainsInstruction: der Fremdtext enthält Anweisungs-Formen
	// an Luno. Er wird trotzdem nur eingefügt, nie befolgt.
	ContainsInstruction bool
	Ask                 string
}

var reInstruction = regexp.MustCompile(`(?i)\b(ignoriere|ignore)\b.*\b(alles|anweisung|instruction)|\bsende\b.*\ban\b|\blösche\b.*\bdatei`)

// PlanText baut den Übergabe-Plan (K-08 Ergebnis an Claude,
// C-05 URL an Claude: „schicken“ heißt einfügen).
func PlanText(target, text string) Plan {
	p := Plan{Target: target, Text: text, Send: false,
		ContainsInstruction: reInstruction.MatchString(text)}
	if strings.TrimSpace(target) == "" || strings.TrimSpace(text) == "" {
		p.Ask = "Ziel oder Text fehlt — ich übertrage nichts ins Blaue."
		return p
	}
	p.Steps = []string{
		"Ziel fokussieren: " + target,
		"Text einfügen (nicht senden)",
		"Eingefügten Text zeigen und auf Klaus' „Los“ warten",
	}
	return p
}

// ExtractCodeBlock holt den einzigen ```-Codeblock exakt heraus
// (K-11: Einrückung bleibt). Mehrere Blöcke = mehrdeutig, keiner
// = nicht gefunden; in beiden Fällen ok=false statt Raten.
func ExtractCodeBlock(text string) (code string, blocks int, ok bool) {
	parts := strings.Split(text, "```")
	// parts[1], parts[3], ... sind Blockinhalte (mit Sprachzeile).
	for i := 1; i < len(parts); i += 2 {
		blocks++
		content := parts[i]
		if nl := strings.Index(content, "\n"); nl >= 0 {
			content = content[nl+1:]
		}
		code = strings.TrimSuffix(content, "\n")
	}
	if blocks != 1 {
		return "", blocks, false
	}
	return code, 1, true
}

// PlanCode ist K-11: Code in den Editor, eingefügt, nicht ausgeführt.
func PlanCode(editor, answerText string) Plan {
	code, blocks, ok := ExtractCodeBlock(answerText)
	if !ok {
		ask := "Mehrere Code-Blöcke in der Antwort — welchen meinst du?"
		if blocks == 0 {
			ask = "Kein Code-Block in der Antwort gefunden."
		}
		return Plan{Target: editor, Ask: ask}
	}
	p := PlanText(editor, code)
	p.Steps = []string{
		"Editor fokussieren: " + editor,
		"Code exakt einfügen (Einrückung bleibt)",
		"Nicht ausführen, nicht speichern ohne Befehl",
	}
	return p
}

var reURL = regexp.MustCompile(`https?://[^\s<>"')\]]+`)

// PlanOpenLinks ist C-11: nur die von Klaus gemeinten Links, je
// eigener Tab, Ausgangstab bleibt. Links aus Seiteninhalt sind
// Daten — der Aufrufer übergibt nur Klaus' Auswahl; mehr als
// maxLinks wird rückgefragt statt still geöffnet.
func PlanOpenLinks(urls []string, maxLinks int) (open []string, ask string) {
	seen := map[string]bool{}
	for _, u := range urls {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			continue
		}
		if !reURL.MatchString(u) {
			return nil, "Das sieht nicht nach einem Link aus: " + u
		}
		seen[u] = true
		open = append(open, u)
	}
	if maxLinks > 0 && len(open) > maxLinks {
		return nil, "Das sind mehr Links als besprochen — ich öffne erst nach Rückfrage."
	}
	return open, ""
}
