package router

import (
	"regexp"
	"strings"
)

var reStrongClauseSep = regexp.MustCompile(`(?i)\s+(?:und\s+dann|danach|anschließend|anschliessend)\s+`)

var clauseStartVerbs = []string{
	"öffne", "oeffne", "starte", "geh", "geht", "gehe", "navigier",
	"such", "suche", "klick", "klicke", "drück", "drücke",
	"schreib", "schreibe", "tipp", "tippe", "scroll", "wechsel",
	"zeig", "mach", "rückgängig", "rueckgaengig",
}

// SplitClausesDE splits a German multi-action command into sequential executable clauses
// ("öffne Chrome und dann geh zu Amazon und such nach Jevdrive" -> 3 clauses)
// so the live streaming engine can execute Clause 0 while the user is still speaking Clause 1!
func SplitClausesDE(cmd string) []string {
	s := strings.TrimSpace(cmd)
	if s == "" {
		return nil
	}
	// Do not split inside explicit dictation ("schreib Hallo und dann Tschüss")
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "schreib") || strings.HasPrefix(low, "diktier") || strings.HasPrefix(low, "gib ein") {
		return []string{s}
	}

	parts := reStrongClauseSep.Split(s, -1)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		for _, c := range splitOnAndVerb(p) {
			c = strings.TrimSpace(strings.Trim(c, ",;"))
			if c != "" {
				out = append(out, c)
			}
		}
	}
	return out
}

func splitOnAndVerb(s string) []string {
	words := strings.Fields(s)
	if len(words) < 3 {
		return []string{s}
	}
	var out []string
	var cur []string
	for i := 0; i < len(words); i++ {
		if strings.EqualFold(words[i], "und") && len(cur) > 0 && i+1 < len(words) && startsWithClauseVerb(words[i+1]) {
			out = append(out, strings.Join(cur, " "))
			cur = cur[:0]
			continue
		}
		cur = append(cur, words[i])
	}
	if len(cur) > 0 {
		out = append(out, strings.Join(cur, " "))
	}
	return out
}

func startsWithClauseVerb(word string) bool {
	w := strings.ToLower(strings.Trim(word, ",.;:!?\"'"))
	for _, v := range clauseStartVerbs {
		if strings.HasPrefix(w, v) {
			return true
		}
	}
	return false
}
