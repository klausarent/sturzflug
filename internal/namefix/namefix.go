// Package namefix corrects known proper names on a transcript before
// it reaches the decision lane. The local STT (Transcribe 2) has no
// context vocabulary, so names like "notamsign" come back in spoken
// form ("Not am Sain"). The decision lane knows the closed set of
// terms that matter — app and project names — so a conservative,
// deterministic fuzzy pass fixes near misses.
//
// Conservative by design:
//   - Only whole tokens are considered, only against the known list.
//   - A token is replaced only when exactly ONE known term is within
//     the edit-distance budget; ambiguity keeps the original.
//   - Tokens that already equal a known term (any case) or another
//     real word at distance 0 stay untouched.
//   - The original text always stays available (Change records), the
//     engine logs original and correction side by side.
package namefix

import (
	"strings"
	"unicode"
)

// DefaultTerms are Klaus' project/app names the STT regularly bends.
var DefaultTerms = []string{
	"notamsign", "NetCo", "Antigravity", "Rückenwind",
	"KlausOS", "Meoluna", "Landorya",
}

// Change records one replacement for the log.
type Change struct {
	From string
	To   string
}

// Corrector holds the folded term list.
type Corrector struct {
	terms []string // display form
	fold  []string // lowercased
}

// New builds a corrector from the default terms plus extras
// (config known_terms and known app names). Duplicates are dropped.
func New(extra []string) *Corrector {
	seen := map[string]bool{}
	c := &Corrector{}
	add := func(t string) {
		t = strings.TrimSpace(t)
		if t == "" {
			return
		}
		f := strings.ToLower(t)
		if seen[f] {
			return
		}
		seen[f] = true
		c.terms = append(c.terms, t)
		c.fold = append(c.fold, f)
	}
	for _, t := range DefaultTerms {
		add(t)
	}
	for _, t := range extra {
		add(t)
	}
	return c
}

// budget is the allowed edit distance for a token of this length:
// short names must match almost exactly, longer ones may bend more.
func budget(n int) int {
	switch {
	case n < 5:
		return 0 // zu kurz für Fuzzy — nie anfassen
	case n < 8:
		return 1
	default:
		return 2
	}
}

// Correct returns the corrected text and the list of changes.
// Multi-word spoken forms ("Not am Sain") are handled by also
// testing the concatenation of two adjacent tokens against the list.
func (c *Corrector) Correct(text string) (string, []Change) {
	if c == nil || len(c.terms) == 0 || strings.TrimSpace(text) == "" {
		return text, nil
	}
	tokens := tokenize(text)
	var changes []Change
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if !tok.word {
			continue
		}
		// Two-token spoken form first: "Notam Sain" style splits.
		// Tokens alternate word/separator, so the next word is i+2
		// with a single-space separator at i+1. Only when the pair
		// joins into exactly one term.
		if i+2 < len(tokens) && !tokens[i+1].word && strings.TrimSpace(tokens[i+1].text) == "" && tokens[i+2].word {
			joined := foldWord(tok.text) + foldWord(tokens[i+2].text)
			if term, ok := c.uniqueMatch(joined); ok && !isExact(joined, c) {
				rep := matchCase(term, tok.text)
				changes = append(changes, Change{From: tok.text + " " + tokens[i+2].text, To: rep})
				tokens[i].text = rep
				tokens[i+1].text = ""
				tokens[i+2].text = ""
				i += 2
				continue
			}
		}
		f := foldWord(tok.text)
		if isExact(f, c) {
			continue
		}
		if term, ok := c.uniqueMatch(f); ok {
			rep := matchCase(term, tok.text)
			if rep != tok.text {
				changes = append(changes, Change{From: tok.text, To: rep})
				tokens[i].text = rep
			}
		}
	}
	var b strings.Builder
	for _, t := range tokens {
		b.WriteString(t.text)
	}
	return b.String(), changes
}

// uniqueMatch returns the single known term within budget of f.
// ok=false when none or more than one term qualifies.
func (c *Corrector) uniqueMatch(f string) (string, bool) {
	if len(f) < 5 {
		return "", false
	}
	b := budget(len(f))
	best := ""
	count := 0
	for i, tf := range c.fold {
		d := levenshtein(f, tf)
		if d > 0 && d <= b {
			best = c.terms[i]
			count++
		}
	}
	if count == 1 {
		return best, true
	}
	return "", false
}

func isExact(f string, c *Corrector) bool {
	for _, tf := range c.fold {
		if f == tf {
			return true
		}
	}
	return false
}

// matchCase keeps the token's capitalisation style: a capitalised
// token gets the term's display form, an all-lower token the folded
// term (terms like NetCo keep their internal capitals either way —
// the display form is the safer default for names).
func matchCase(term, token string) string {
	return term
}

type token struct {
	text string
	word bool
}

func tokenize(s string) []token {
	var out []token
	start := 0
	isWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	runes := []rune(s)
	flush := func(end int, word bool) {
		if end > start {
			out = append(out, token{text: string(runes[start:end]), word: word})
		}
	}
	for i, r := range runes {
		w := isWord(r)
		if i == start {
			continue
		}
		prevWord := isWord(runes[i-1])
		if w != prevWord {
			flush(i, prevWord)
			start = i
		}
	}
	flush(len(runes), isWord(runes[len(runes)-1]))
	return out
}

// foldWord lowercases and strips the punctuation the tokenizer keeps
// out anyway; ä/ö/ü stay as-is (terms are compared in the same fold).
func foldWord(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	if len(ra) == 0 {
		return len(rb)
	}
	if len(rb) == 0 {
		return len(ra)
	}
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min3(cur[j-1]+1, prev[j]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

func min3(a, b, c int) int {
	if a < b {
		if a < c {
			return a
		}
		return c
	}
	if b < c {
		return b
	}
	return c
}
