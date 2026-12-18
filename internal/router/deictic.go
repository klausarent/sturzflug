package router

import (
	"strings"
	"unicode"
)

var deicticMultiWordDE = []string{
	"dort drüben",
	"hier drüben",
	"da drüben",
	"das da",
	"die da",
	"der da",
	"genau hier",
	"genau dort",
	"genau da",
	"unter der maus",
	"unter dem cursor",
	"am mauszeiger",
	"wo die maus ist",
	"an der maus",
	"diesen button",
	"diesen knopf",
	"dieses feld",
	"diese schaltfläche",
}

var deicticSingleTokensDE = map[string]bool{
	"hier":   true,
	"dort":   true,
	"da":     true,
	"diesen": true,
	"diese":  true,
	"dieses": true,
	"dieser": true,
	"diesem": true,
	"drüben": true,
	// Also handle occasional English mix-ins smoothly
	"here":  true,
	"there": true,
	"this":  true,
	"that":  true,
}

// ContainsDeicticDE reports whether a German (or mixed DE/EN) spoken phrase references
// the live mouse cursor location ("hier", "dort drüben", "das da", "diesen Button", etc.).
func ContainsDeicticDE(utterance string) bool {
	lower := strings.ToLower(strings.TrimSpace(utterance))
	if lower == "" {
		return false
	}
	for _, phrase := range deicticMultiWordDE {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	words := strings.FieldsFunc(lower, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, w := range words {
		if deicticSingleTokensDE[w] {
			return true
		}
	}
	return false
}

// IsPureCursorClickDE returns true for commands like "klick hier", "hier klicken", "dort drüben",
// "klick da", "doppelklick hier", "rechtsklick hier" that mean clicking right at the current mouse cursor.
func IsPureCursorClickDE(utterance string) (button string, ok bool) {
	norm := normalizeGermanCommand(utterance)
	switch norm {
	case "hier", "klick hier", "klicke hier", "hier klicken", "hier klick",
		"da", "klick da", "klicke da", "da klicken",
		"dort", "klick dort", "klicke dort", "dort klicken",
		"klick das da", "klick auf das da", "genau hier", "klick genau hier":
		return "left", true
	case "doppelklick hier", "hier doppelklick", "doppelklick da", "doppelklick dort":
		return "double", true
	case "rechtsklick hier", "hier rechtsklick", "rechtsklick da", "rechtsklick dort":
		return "right", true
	default:
		return "", false
	}
}
