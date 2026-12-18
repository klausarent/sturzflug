package conversation

import (
	"regexp"
	"strings"
	"time"
)

// PendingClarification is an unanswered clarifying question plus the
// original intent behind it. It lives in the conversation store (same
// file, scope separation, redaction and Clear as the history) instead
// of a separate state file: a restart inside the TTL resumes the
// question, and "vergiss alles" forgets it too. At most one pending
// question per scope; a new one replaces the old.
type PendingClarification struct {
	Utterance  string      `json:"utterance"` // original intent, e.g. "schließ das"
	Question   string      `json:"question"`  // asked question, e.g. "Meinst du Excel oder Outlook?"
	Candidates []Candidate `json:"candidates"`
	Scope      string      `json:"scope,omitempty"`
	AskedAt    time.Time   `json:"asked_at"`
	ExpiresAt  time.Time   `json:"expires_at"`
}

// AnswerKind classifies an utterance against a pending question.
type AnswerKind int

const (
	// AnswerNone: no pending question in this scope, route normally.
	AnswerNone AnswerKind = iota
	// AnswerResolved: the answer picked a candidate; execute the
	// original intent against it (ResolvedUtterance).
	AnswerResolved
	// AnswerCancelled: "nein", "keins davon", "abbrechen" — pending
	// dropped, execute nothing.
	AnswerCancelled
	// AnswerReplaced: a new complete utterance replaced the pending
	// question; route it normally.
	AnswerReplaced
	// AnswerExpired: pending question outlived its TTL and was
	// dropped; route the utterance normally.
	AnswerExpired
	// AnswerUnmatched: short answer that picks nothing ("ja" with
	// several candidates, filler). Pending stays, ask again.
	AnswerUnmatched
)

// Answer is the outcome of AnswerPending.
type Answer struct {
	Kind              AnswerKind
	Pending           PendingClarification // the question that was pending
	Candidate         Candidate            // picked candidate (AnswerResolved)
	ResolvedUtterance string               // original intent + candidate, e.g. "schließ Excel"
}

// SetPending stores (or replaces, same scope) the pending question.
// AskedAt/ExpiresAt default to now and now+ClarifyTTL. It works in
// memory even when recording is disabled — it is transient dialog
// state, not history — but only persists when the store persists.
func (s *Store) SetPending(p PendingClarification) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.opts.Now()
	if p.Scope == "" {
		p.Scope = "private"
	}
	if p.AskedAt.IsZero() {
		p.AskedAt = now
	}
	if p.ExpiresAt.IsZero() {
		p.ExpiresAt = p.AskedAt.Add(s.opts.ClarifyTTL)
	}
	p.Utterance = clip(Redact(p.Utterance))
	p.Question = clip(Redact(p.Question))
	for i := range p.Candidates {
		p.Candidates[i].Name = clip(p.Candidates[i].Name)
		p.Candidates[i].Target = clip(Redact(p.Candidates[i].Target))
		p.Candidates[i].App = clip(p.Candidates[i].App)
		p.Candidates[i].URL = clip(p.Candidates[i].URL)
		p.Candidates[i].Query = clip(Redact(p.Candidates[i].Query))
	}
	s.dropPendingLocked(p.Scope)
	s.pending = append(s.pending, p)
	s.saveLocked()
}

// Pending returns the open question for a scope, dropping it first if
// it expired.
func (s *Store) Pending(scope string) (PendingClarification, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if scope == "" {
		scope = "private"
	}
	p, ok := s.pendingLocked(scope)
	if !ok {
		return PendingClarification{}, false
	}
	if !s.opts.Now().Before(p.ExpiresAt) {
		s.dropPendingLocked(scope)
		s.saveLocked()
		return PendingClarification{}, false
	}
	return p, true
}

// ClearPending drops the open question of a scope, if any.
func (s *Store) ClearPending(scope string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if scope == "" {
		scope = "private"
	}
	if s.dropPendingLocked(scope) {
		s.saveLocked()
	}
}

func (s *Store) pendingLocked(scope string) (PendingClarification, bool) {
	for _, p := range s.pending {
		if p.Scope == scope {
			return p, true
		}
	}
	return PendingClarification{}, false
}

func (s *Store) dropPendingLocked(scope string) bool {
	for i := range s.pending {
		if s.pending[i].Scope == scope {
			s.pending = append(s.pending[:i], s.pending[i+1:]...)
			return true
		}
	}
	return false
}

var (
	reAnswerCancel = regexp.MustCompile(`^(nein|nee|ne|keins|keines|keins davon|keines davon|keiner|keine|weder noch|abbrechen|abbruch|vergiss es|lass es|stopp|stop|halt|nicht machen)$`)
	reAnswerYes    = regexp.MustCompile(`^(ja|ja bitte|genau|okay|ok|richtig|stimmt)$`)
	reAnswerOther  = regexp.MustCompile(`^(das andere|der andere|die andere|den anderen|andere|anderes|das andre)$`)
	// A complete new command: action verb plus at least one content
	// word beyond it ("öffne Chrome", "such nach Jazz"). Bare answers
	// never match, so they cannot replace the pending question.
	reNewCommand = regexp.MustCompile(`^(öffne|öffnen|mach|mache|klick|klicke|such|suche|zeig|zeige|schließ|schließe|starte|spiel|spiele|schreib|schreibe|geh|gehe|wechsel|wechsle|scroll|speichern|kopieren)\s+\S+`)
)

var ordinalWords = map[string]int{
	"erste": 0, "ersten": 0, "erster": 0, "erstes": 0, "eins": 0, "1": 0,
	"zweite": 1, "zweiten": 1, "zweiter": 1, "zweites": 1, "zwei": 1, "2": 1,
	"dritte": 2, "dritten": 2, "dritter": 2, "drittes": 2, "drei": 2, "3": 2,
	"vierte": 3, "vierten": 3, "vier": 3, "4": 3,
}

var answerFillers = map[string]bool{
	"bitte": true, "mal": true, "jetzt": true, "ähm": true, "äh": true,
	"ich": true, "meine": true, "meinte": true, "das": true, "der": true,
	"die": true, "den": true, "dem": true, "von": true, "mir": true,
}

// normalizeAnswer lowercases, strips punctuation/fillers/articles so
// "Das erste, bitte" and "erste" compare equal. Candidate names are
// normalized the same way for matching.
func normalizeAnswer(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.NewReplacer(".", " ", ",", " ", "!", " ", "?", " ",
		";", " ", ":", " ", "\"", " ", "'", " ", "„", " ", "“", " ").Replace(s)
	var kept []string
	for _, w := range strings.Fields(s) {
		if !answerFillers[w] {
			kept = append(kept, w)
		}
	}
	return strings.Join(kept, " ")
}

// AnswerPending connects an utterance to the pending question of a
// scope, deterministically and without a model call. It consumes the
// pending question on Resolved/Cancelled/Replaced/Expired and keeps
// it on Unmatched. Scope separation is strict: a question asked in
// "netco" is never answered from "private" and vice versa.
func (s *Store) AnswerPending(utterance, scope string) Answer {
	if scope == "" {
		scope = "private"
	}
	s.mu.Lock()
	p, ok := s.pendingLocked(scope)
	if !ok {
		s.mu.Unlock()
		return Answer{Kind: AnswerNone}
	}
	if !s.opts.Now().Before(p.ExpiresAt) {
		s.dropPendingLocked(scope)
		s.saveLocked()
		s.mu.Unlock()
		return Answer{Kind: AnswerExpired, Pending: p}
	}
	s.mu.Unlock()

	norm := normalizeAnswer(utterance)
	consume := func(kind AnswerKind, cand Candidate) Answer {
		s.mu.Lock()
		s.dropPendingLocked(scope)
		s.saveLocked()
		s.mu.Unlock()
		return Answer{
			Kind: kind, Pending: p, Candidate: cand,
			ResolvedUtterance: resolveUtterance(p.Utterance, cand),
		}
	}

	switch {
	case reAnswerCancel.MatchString(norm):
		return consume(AnswerCancelled, Candidate{})
	case reAnswerYes.MatchString(norm):
		// "ja" only picks when there is exactly one candidate; with
		// several it answers nothing and the question is re-asked.
		if len(p.Candidates) == 1 {
			return consume(AnswerResolved, p.Candidates[0])
		}
		return Answer{Kind: AnswerUnmatched, Pending: p}
	case reAnswerOther.MatchString(norm):
		// Candidates are newest first; "das andere" is the one that
		// was not named first. Only unambiguous with exactly two.
		if len(p.Candidates) == 2 {
			return consume(AnswerResolved, p.Candidates[1])
		}
		return Answer{Kind: AnswerUnmatched, Pending: p}
	}

	// Ordinals: "das erste", "zweite", "letzte", "vorletzte".
	if idx, isOrdinal := ordinalIndex(norm, len(p.Candidates)); isOrdinal {
		if idx >= 0 && idx < len(p.Candidates) {
			return consume(AnswerResolved, p.Candidates[idx])
		}
		return Answer{Kind: AnswerUnmatched, Pending: p}
	}

	// Name match: exact, or the candidate name inside a short answer
	// ("Excel bitte", "ich meine Excel", "Excel schließen"). Long
	// utterances never match by containment, so a new command that
	// merely mentions a candidate replaces the question instead.
	if cand, found := matchCandidate(norm, p.Candidates); found {
		return consume(AnswerResolved, cand)
	}

	// A new complete command replaces the pending question.
	if reNewCommand.MatchString(norm) || len(strings.Fields(norm)) > 4 {
		return consume(AnswerReplaced, Candidate{})
	}
	return Answer{Kind: AnswerUnmatched, Pending: p}
}

func ordinalIndex(norm string, n int) (int, bool) {
	switch norm {
	case "letzte", "letzten", "letzter", "letztes":
		return n - 1, true
	case "vorletzte", "vorletzten":
		return n - 2, true
	}
	idx, ok := ordinalWords[norm]
	return idx, ok
}

func matchCandidate(norm string, candidates []Candidate) (Candidate, bool) {
	if norm == "" || len(strings.Fields(norm)) > 4 {
		return Candidate{}, false
	}
	var hit *Candidate
	for i := range candidates {
		for _, alias := range []string{candidates[i].Name, candidates[i].App, candidates[i].Target} {
			a := normalizeAnswer(alias)
			if a == "" {
				continue
			}
			if norm == a || strings.Contains(" "+norm+" ", " "+a+" ") {
				if hit != nil && hit.Name != candidates[i].Name {
					return Candidate{}, false // answer names two candidates
				}
				c := candidates[i]
				hit = &c
			}
		}
	}
	if hit == nil {
		return Candidate{}, false
	}
	return *hit, true
}

var reIntentPronoun = regexp.MustCompile(`(?i)\b(das|dies|dieses|dort|dahin|da|daran|darauf|ihn|sie|es|den|die)\b`)

// resolveUtterance binds the picked candidate into the original
// intent: "schließ das" + Excel -> "schließ Excel". Without a pronoun
// the candidate is appended ("mach weiter" -> "mach weiter Excel"
// reads oddly, but the planner prompt carries the question too; the
// common pronoun case is exact).
func resolveUtterance(intent string, cand Candidate) string {
	if cand.Name == "" {
		return intent
	}
	if loc := reIntentPronoun.FindStringIndex(intent); loc != nil {
		return intent[:loc[0]] + cand.Name + intent[loc[1]:]
	}
	return strings.TrimSpace(intent + " " + cand.Name)
}
