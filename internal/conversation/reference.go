package conversation

import (
	"regexp"
	"strings"
	"time"
)

// ResolutionKind classifies a follow-up utterance against history.
type ResolutionKind int

const (
	// ResolutionNone: no reference detected, treat as a fresh command.
	ResolutionNone ResolutionKind = iota
	// ResolutionRepeat: "nochmal", "das gleiche" -> repeat last action.
	ResolutionRepeat
	// ResolutionTarget: pronoun/place reference resolved to a known target.
	ResolutionTarget
	// ResolutionAmbiguous: reference detected but several candidates;
	// ask one short question instead of aborting or guessing.
	ResolutionAmbiguous
)

// Candidate is one entity a clarifying question offers. It carries
// everything needed to execute the original intent once the user picks
// it, so the answer never has to be re-derived from history.
type Candidate struct {
	Name   string `json:"name"` // spoken/displayed name, e.g. "Excel"
	Target string `json:"target,omitempty"`
	App    string `json:"app,omitempty"`
	URL    string `json:"url,omitempty"`
	Query  string `json:"query,omitempty"`
}

// Resolution is the outcome of ResolveReference.
type Resolution struct {
	Kind       ResolutionKind
	Target     string // resolved entity (target/app/query), when known
	App        string
	URL        string
	Query      string
	LastTurn   *Turn       // turn the reference points at
	Question   string      // short German clarifying question when ambiguous
	Candidates []Candidate // offered choices when ambiguous, newest first
}

var (
	reRepeat     = regexp.MustCompile(`(?i)\b(nochmal|noch\s+einmal|das\s+gleiche|dasselbe|wiederholen|erneut)\b`)
	reDeictic    = regexp.MustCompile(`(?i)\b(das|dies|dieses|dort|dahin|da|daran|darauf|ihn|sie|es|den|die)\b`)
	reActionVerb = regexp.MustCompile(`(?i)\b(öffne|öffnen|mach|mache|klick|klicke|such|suche|zeig|zeige|schließ|schließe|starte|spiel|spiele|weiter|mach\s+weiter)\b`)
)

// ResolveReference interprets a follow-up utterance against recent history.
// It never guesses between distinct recent targets: that returns
// ResolutionAmbiguous with a ready-to-ask question. maxAge limits how old
// the referenced turn may be (0 = no limit).
func (s *Store) ResolveReference(utterance, scope string, maxAge time.Duration) Resolution {
	u := strings.TrimSpace(utterance)
	if u == "" {
		return Resolution{}
	}
	turns := s.Turns(scope)
	// Newest first, within age limit.
	now := s.opts.Now()
	var recent []Turn
	for i := len(turns) - 1; i >= 0; i-- {
		if maxAge > 0 && now.Sub(turns[i].At) > maxAge {
			break
		}
		recent = append(recent, turns[i])
	}
	if len(recent) == 0 {
		return Resolution{}
	}

	if reRepeat.MatchString(u) {
		last := recent[0]
		return Resolution{
			Kind: ResolutionRepeat, Target: last.Target, App: last.App,
			URL: last.URL, Query: last.Query, LastTurn: &last,
		}
	}

	// A bare pronoun/place reference only counts with an action verb or as
	// a very short utterance ("das da", "dort"), so full new commands that
	// merely contain "das" are not hijacked.
	words := len(strings.Fields(u))
	if !reDeictic.MatchString(u) || (!reActionVerb.MatchString(u) && words > 3) {
		return Resolution{}
	}

	// Collect distinct candidate targets from recent turns.
	seen := map[string]bool{}
	var candidates []Turn
	for _, t := range recent {
		key := t.Target
		if key == "" {
			key = t.App
		}
		if key == "" || seen[strings.ToLower(key)] {
			continue
		}
		seen[strings.ToLower(key)] = true
		candidates = append(candidates, t)
		if len(candidates) >= 3 {
			break
		}
	}
	switch len(candidates) {
	case 0:
		return Resolution{}
	case 1:
		c := candidates[0]
		target := c.Target
		if target == "" {
			target = c.App
		}
		return Resolution{
			Kind: ResolutionTarget, Target: target, App: c.App,
			URL: c.URL, Query: c.Query, LastTurn: &c,
		}
	default:
		names := make([]string, 0, len(candidates))
		offered := make([]Candidate, 0, len(candidates))
		for _, c := range candidates {
			name := c.Target
			if name == "" {
				name = c.App
			}
			names = append(names, name)
			offered = append(offered, Candidate{
				Name: name, Target: c.Target, App: c.App, URL: c.URL, Query: c.Query,
			})
		}
		return Resolution{
			Kind:       ResolutionAmbiguous,
			Question:   "Meinst du " + joinGerman(names) + "?",
			Candidates: offered,
		}
	}
}

func joinGerman(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " oder " + names[1]
	default:
		return strings.Join(names[:len(names)-1], ", ") + " oder " + names[len(names)-1]
	}
}
