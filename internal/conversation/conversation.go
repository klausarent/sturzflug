// Package conversation is Sturzflug's local conversation memory: it records
// what was talked about and done, so follow-ups ("nochmal", "das dort",
// "und jetzt das andere") can be resolved against history instead of being
// treated as cold starts.
//
// Design rules:
//   - Local only. One JSON file next to the config, 0600, no cloud sync.
//   - Bounded. Older turns are compacted into a deterministic summary;
//     the prompt rendering has a hard character budget (token discipline).
//   - No secrets. Password/token-shaped content is redacted before storage,
//     dictated text is never stored verbatim by the engine.
//   - Scope separation. Every turn carries a scope ("private", "netco", ...);
//     prompt rendering can be restricted to one scope so work and private
//     context never mix in a model prompt.
//   - Switchable and erasable: Enabled=false records nothing, Clear()
//     deletes memory and file.
package conversation

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// DefaultBudgetChars is the hard cap for the rendered prompt context.
// ~1200 chars ≈ 300 tokens: enough for summary + goal + last turns,
// small enough to attach to every planner call.
const DefaultBudgetChars = 1200

const (
	defaultMaxTurns   = 200
	defaultKeepRecent = 24
	maxSummaryLines   = 12
	maxFieldChars     = 240

	// DefaultClarifyTTL bounds how long an unanswered clarifying
	// question stays pending. Two minutes matches the reference
	// age limit in the engine: same conversational thread.
	DefaultClarifyTTL = 2 * time.Minute
)

// Turn is one recorded interaction.
type Turn struct {
	At        time.Time `json:"at"`
	Scope     string    `json:"scope,omitempty"` // "private" (default), "netco", ...
	Utterance string    `json:"utterance"`
	Action    string    `json:"action,omitempty"` // what the system did, short
	Result    string    `json:"result,omitempty"` // outcome, short
	App       string    `json:"app,omitempty"`
	Window    string    `json:"window,omitempty"`
	Target    string    `json:"target,omitempty"` // clicked/opened entity, for references
	URL       string    `json:"url,omitempty"`
	Query     string    `json:"query,omitempty"` // search query, for "nochmal suchen"
}

// Goal is an open multi-step objective tracked across turns.
type Goal struct {
	Text       string    `json:"text"`
	Scope      string    `json:"scope,omitempty"`
	Completion string    `json:"completion,omitempty"` // how we know it is done
	Progress   []string  `json:"progress,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// Options configures a Store. Zero values get defaults.
type Options struct {
	Path       string        // file path; empty = memory only
	Enabled    bool          // false = record nothing (privacy switch)
	MaxTurns   int           // compaction threshold
	KeepRecent int           // turns kept verbatim after compaction
	ClarifyTTL time.Duration // pending-clarification lifetime; 0 = default
	Now        func() time.Time
}

type diskState struct {
	Summary string                 `json:"summary,omitempty"`
	Turns   []Turn                 `json:"turns,omitempty"`
	Goals   []Goal                 `json:"goals,omitempty"`
	Scopes  []string               `json:"scopes,omitempty"`
	Pending []PendingClarification `json:"pending,omitempty"`
}

// Store is a concurrency-safe conversation memory.
type Store struct {
	mu      sync.Mutex
	opts    Options
	summary string
	turns   []Turn
	goals   []Goal
	pending []PendingClarification // at most one per scope
}

// New creates a store and loads persisted state if Path is set.
// A missing file is fine; a corrupt file is reported and left untouched.
func New(opts Options) (*Store, error) {
	if opts.MaxTurns <= 0 {
		opts.MaxTurns = defaultMaxTurns
	}
	if opts.KeepRecent <= 0 || opts.KeepRecent >= opts.MaxTurns {
		opts.KeepRecent = defaultKeepRecent
	}
	if opts.ClarifyTTL <= 0 {
		opts.ClarifyTTL = DefaultClarifyTTL
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	s := &Store{opts: opts}
	if opts.Path == "" || !opts.Enabled {
		return s, nil
	}
	data, err := os.ReadFile(opts.Path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	var st diskState
	if err := json.Unmarshal(data, &st); err != nil {
		return s, fmt.Errorf("conversation memory %s corrupt: %w", opts.Path, err)
	}
	s.summary = st.Summary
	s.turns = st.Turns
	s.goals = st.Goals
	// A pending question only survives a restart inside its TTL;
	// anything older is dropped, never answered against stale intent.
	now := opts.Now()
	for _, p := range st.Pending {
		if now.Before(p.ExpiresAt) && len(p.Candidates) > 0 {
			s.pending = append(s.pending, p)
		}
	}
	return s, nil
}

// Enabled reports whether recording is on.
func (s *Store) Enabled() bool { return s.opts.Enabled }

// Record appends a turn (redacted, truncated), compacts if needed and
// persists. It is a no-op when disabled.
func (s *Store) Record(t Turn) {
	if !s.opts.Enabled {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.At.IsZero() {
		t.At = s.opts.Now()
	}
	if t.Scope == "" {
		t.Scope = "private"
	}
	t.Utterance = clip(Redact(t.Utterance))
	t.Action = clip(Redact(t.Action))
	t.Result = clip(Redact(t.Result))
	t.App = clip(t.App)
	t.Window = clip(t.Window)
	t.Target = clip(Redact(t.Target))
	t.URL = clip(t.URL)
	t.Query = clip(Redact(t.Query))
	s.turns = append(s.turns, t)
	if len(s.turns) > s.opts.MaxTurns {
		s.compactLocked()
	}
	s.saveLocked()
}

// Turns returns a copy of the verbatim turns, optionally scope-filtered.
func (s *Store) Turns(scope string) []Turn {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Turn, 0, len(s.turns))
	for _, t := range s.turns {
		if scope == "" || t.Scope == scope {
			out = append(out, t)
		}
	}
	return out
}

// Summary returns the compacted summary of older turns.
func (s *Store) Summary() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.summary
}

// SetGoal opens (or replaces, same scope) the tracked goal.
func (s *Store) SetGoal(g Goal) {
	if !s.opts.Enabled {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.opts.Now()
	if g.Scope == "" {
		g.Scope = "private"
	}
	if g.CreatedAt.IsZero() {
		g.CreatedAt = now
	}
	g.UpdatedAt = now
	g.Text = clip(Redact(g.Text))
	g.Completion = clip(Redact(g.Completion))
	for i := range s.goals {
		if s.goals[i].Scope == g.Scope {
			s.goals[i] = g
			s.saveLocked()
			return
		}
	}
	s.goals = append(s.goals, g)
	s.saveLocked()
}

// GoalProgress appends a progress note to the open goal of a scope.
func (s *Store) GoalProgress(scope, note string) {
	if !s.opts.Enabled {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if scope == "" {
		scope = "private"
	}
	for i := range s.goals {
		if s.goals[i].Scope == scope {
			s.goals[i].Progress = append(s.goals[i].Progress, clip(Redact(note)))
			if len(s.goals[i].Progress) > 8 {
				s.goals[i].Progress = s.goals[i].Progress[len(s.goals[i].Progress)-8:]
			}
			s.goals[i].UpdatedAt = s.opts.Now()
			s.saveLocked()
			return
		}
	}
}

// CompleteGoal closes the open goal of a scope and records the outcome as a turn.
func (s *Store) CompleteGoal(scope, result string) {
	if !s.opts.Enabled {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if scope == "" {
		scope = "private"
	}
	for i := range s.goals {
		if s.goals[i].Scope == scope {
			g := s.goals[i]
			s.goals = append(s.goals[:i], s.goals[i+1:]...)
			s.turns = append(s.turns, Turn{
				At: s.opts.Now(), Scope: scope,
				Utterance: "Ziel abgeschlossen: " + g.Text,
				Result:    clip(Redact(result)),
			})
			s.saveLocked()
			return
		}
	}
}

// OpenGoal returns the open goal for a scope, if any.
func (s *Store) OpenGoal(scope string) (Goal, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if scope == "" {
		scope = "private"
	}
	for _, g := range s.goals {
		if g.Scope == scope {
			return g, true
		}
	}
	return Goal{}, false
}

// Clear erases memory and the persisted file ("vergiss alles").
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.summary = ""
	s.turns = nil
	s.goals = nil
	s.pending = nil
	if s.opts.Path == "" {
		return nil
	}
	err := os.Remove(s.opts.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Prompt renders the context block for planner/live prompts within a hard
// character budget: open goal first, then summary, then newest turns that
// fit. Scope restricts turns/goals ("" = all). Returns "" when empty.
func (s *Store) Prompt(scope string, budgetChars int) string {
	if budgetChars <= 0 {
		budgetChars = DefaultBudgetChars
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	var head []string
	for _, g := range s.goals {
		if scope != "" && g.Scope != scope {
			continue
		}
		line := "Offenes Ziel: " + g.Text
		if g.Completion != "" {
			line += " (fertig wenn: " + g.Completion + ")"
		}
		if len(g.Progress) > 0 {
			line += " | Stand: " + strings.Join(g.Progress, "; ")
		}
		head = append(head, line)
	}
	if s.summary != "" {
		head = append(head, "Früherer Verlauf (verdichtet): "+s.summary)
	}

	// Newest turns first while collecting, then render chronologically.
	var lines []string
	used := len(strings.Join(head, "\n"))
	for i := len(s.turns) - 1; i >= 0; i-- {
		t := s.turns[i]
		if scope != "" && t.Scope != scope {
			continue
		}
		line := renderTurn(t)
		if used+len(line)+1 > budgetChars {
			break
		}
		used += len(line) + 1
		lines = append(lines, line)
	}
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	all := append(head, lines...)
	out := strings.Join(all, "\n")
	if len(out) > budgetChars {
		out = truncateRunes(out, budgetChars)
	}
	return out
}

func renderTurn(t Turn) string {
	var b strings.Builder
	b.WriteString(t.At.Format("15:04"))
	b.WriteString(" Nutzer: ")
	b.WriteString(strconvQuote(t.Utterance))
	if t.Action != "" {
		b.WriteString(" -> ")
		b.WriteString(t.Action)
	}
	if t.Target != "" {
		b.WriteString(" [Ziel: ")
		b.WriteString(t.Target)
		b.WriteString("]")
	}
	if t.App != "" {
		b.WriteString(" [App: ")
		b.WriteString(t.App)
		b.WriteString("]")
	}
	if t.Result != "" {
		b.WriteString(" => ")
		b.WriteString(t.Result)
	}
	return b.String()
}

func strconvQuote(s string) string { return fmt.Sprintf("%q", s) }

// compactLocked folds all but the newest KeepRecent turns into the summary.
// Deterministic and extractive: per app/scope counts plus the last action
// per app, so references to recent topics survive without a model call.
func (s *Store) compactLocked() {
	cut := len(s.turns) - s.opts.KeepRecent
	if cut <= 0 {
		return
	}
	old := s.turns[:cut]
	s.turns = append([]Turn(nil), s.turns[cut:]...)

	type agg struct {
		count int
		last  Turn
	}
	byKey := map[string]*agg{}
	var keys []string
	for _, t := range old {
		key := t.Scope
		if t.App != "" {
			key += "/" + t.App
		}
		a, ok := byKey[key]
		if !ok {
			a = &agg{}
			byKey[key] = a
			keys = append(keys, key)
		}
		a.count++
		a.last = t
	}
	sort.Strings(keys)
	var lines []string
	if s.summary != "" {
		lines = append(lines, strings.Split(s.summary, " | ")...)
	}
	for _, k := range keys {
		a := byKey[k]
		line := fmt.Sprintf("%s: %d Aktionen, zuletzt %q", k, a.count, clip(a.last.Utterance))
		if a.last.Target != "" {
			line += " (Ziel: " + a.last.Target + ")"
		}
		lines = append(lines, line)
	}
	if len(lines) > maxSummaryLines {
		lines = lines[len(lines)-maxSummaryLines:]
	}
	s.summary = strings.Join(lines, " | ")
}

func (s *Store) saveLocked() {
	if s.opts.Path == "" || !s.opts.Enabled {
		return
	}
	st := diskState{Summary: s.summary, Turns: s.turns, Goals: s.goals, Pending: s.pending}
	raw, err := json.Marshal(st)
	if err != nil {
		return
	}
	dir := filepath.Dir(s.opts.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	tmp := s.opts.Path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, s.opts.Path)
}

// --- Redaction ---

var (
	reSecretKV = regexp.MustCompile(`(?i)\b(passwort|password|kennwort|token|api[-_ ]?key|secret|pin)\b\s*(ist|:|=)?\s*\S+`)
	reLongHex  = regexp.MustCompile(`\b[0-9a-fA-F]{32,}\b`)
	reBearer   = regexp.MustCompile(`(?i)bearer\s+\S+`)
)

// Redact removes password/token-shaped content before storage or prompting.
func Redact(s string) string {
	s = reBearer.ReplaceAllString(s, "Bearer [entfernt]")
	s = reSecretKV.ReplaceAllString(s, "$1 [entfernt]")
	s = reLongHex.ReplaceAllString(s, "[entfernt]")
	return s
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= maxFieldChars {
		return s
	}
	return truncateRunes(s, maxFieldChars)
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
