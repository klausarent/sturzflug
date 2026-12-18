package router

import (
	"strings"
	"unicode"
)

// WakeResult holds the parsed outcome of a wake-word check.
type WakeResult struct {
	Triggered bool
	Command   string // empty when user only said "Luno" to open the listening window
}

var wakePrefixes = map[string]bool{
	"hey":   true,
	"hi":    true,
	"hallo": true,
	"ok":    true,
	"okay":  true,
	"he":    true,
}

// wakeVariants returns tight phonetic variants for the configured wake word (default "luno").
func wakeVariants(wakeWord string) map[string]bool {
	w := strings.ToLower(strings.TrimSpace(wakeWord))
	if w == "" {
		w = "luno"
	}
	m := map[string]bool{w: true}
	if w == "luno" {
		m["luna"] = true
		m["lunu"] = true
		m["lumo"] = true
		m["lono"] = true
		m["lunos"] = true
	}
	return m
}

// ExtractWakeCommand checks whether transcript invokes wakeWord (e.g. "Luno, öffne Chrome",
// "Hey Luno klick auf die Chatbox", or standalone "Luno") and returns the remaining command.
func ExtractWakeCommand(transcript, wakeWord string) WakeResult {
	raw := strings.TrimSpace(transcript)
	if raw == "" {
		return WakeResult{}
	}
	variants := wakeVariants(wakeWord)

	// Tokenize with byte offsets so we preserve exact original casing/punctuation for the remaining command.
	type tok struct {
		clean string
		start int
		end   int
	}
	var toks []tok
	i := 0
	for i < len(raw) {
		// Skip non-letter/digit separators
		for i < len(raw) {
			r := rune(raw[i])
			if r >= 0x80 {
				break
			}
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				break
			}
			i++
		}
		if i >= len(raw) {
			break
		}
		// Walk full UTF-8 word
		runes := []rune(raw[i:])
		if !unicode.IsLetter(runes[0]) && !unicode.IsDigit(runes[0]) {
			i += len(string(runes[0]))
			continue
		}
		byteLen := 0
		var b strings.Builder
		for _, r := range runes {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
				break
			}
			b.WriteRune(unicode.ToLower(r))
			byteLen += len(string(r))
		}
		toks = append(toks, tok{clean: b.String(), start: i, end: i + byteLen})
		i += byteLen
	}

	if len(toks) == 0 {
		return WakeResult{}
	}

	// Allow optional greeting prefix ("hey luno", "hallo luno", "ok luno")
	idx := 0
	if wakePrefixes[toks[0].clean] && len(toks) >= 2 {
		idx = 1
	}

	if !variants[toks[idx].clean] {
		return WakeResult{}
	}

	rest := strings.TrimSpace(raw[toks[idx].end:])
	rest = strings.TrimLeft(rest, ",.:;!?-–— \t")
	rest = strings.TrimSpace(rest)
	return WakeResult{Triggered: true, Command: rest}
}
