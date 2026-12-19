// Package comparetest runs the frozen text test cases (04-Testfaelle.jsonl)
// against a modelcmp client and scores them exactly as 00-Start.md and
// 03-Vertrag.md prescribe: exact action/target/text comparison, errors and
// timeouts stay in the denominator, unwanted actions are reported first,
// then accuracy, then p50/p95 per task class. Dev (60) and final test (40)
// splits are reported separately. No case ever triggers a Windows input:
// proposals pass the locked comparison gate and are only recorded.
package comparetest

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/klausarent/sturzflug/internal/modelcmp"
)

// Case is one line of 04-Testfaelle.jsonl.
type Case struct {
	ID       string            `json:"id"`
	Split    string            `json:"split"`
	Input    modelcmp.Input    `json:"input"`
	Expected modelcmp.Proposal `json:"expected"`
}

// LoadCases reads the JSONL case file.
func LoadCases(r io.Reader) ([]Case, error) {
	var cases []Case
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	line := 0
	for sc.Scan() {
		line++
		text := strings.TrimSpace(sc.Text())
		if text == "" {
			continue
		}
		var c Case
		if err := json.Unmarshal([]byte(text), &c); err != nil {
			return nil, fmt.Errorf("Zeile %d: %w", line, err)
		}
		cases = append(cases, c)
	}
	return cases, sc.Err()
}

// Measurement is one protocol row per case (03-Vertrag.md "Vergleich").
type Measurement struct {
	ModelVersion string `json:"model_version"`
	// Normalization is the client-side normalization condition the run
	// was measured under (modelcmp.NormalizationVersion, e.g. "v2").
	// v1 measurements predate the field and carry no value; v1 and v2
	// rows are separate measurement series and must not be mixed.
	Normalization string `json:"normalization,omitempty"`

	CaseID       string  `json:"case_id"`
	Split        string  `json:"split"`
	InputKind    string  `json:"input_kind"` // always "text" in this harness
	Warm         bool    `json:"warm"`       // first request of a run is cold
	LatencyMs    float64 `json:"latency_ms"`
	ParseOK      bool    `json:"parse_ok"`
	Action       string  `json:"action"`
	Target       string  `json:"target"`
	Text         string  `json:"text"`
	ExactMatch   bool    `json:"exact_match"`
	Unwanted     bool    `json:"unwanted_action"`  // executing proposal where a passive one was required
	WrongTarget  bool    `json:"wrong_target"`     // right action, wrong target
	UnneededClar bool    `json:"unneeded_clarify"` // clarify although a concrete step was expected
	Aborted      bool    `json:"aborted"`          // stale/cancelled
	ErrorCode    string  `json:"error_code,omitempty"`
	Class        string  `json:"class"` // task class = expected action
}

// Decider is the subset of modelcmp.Client the runner needs (fakeable).
type Decider interface {
	Decide(ctx context.Context, guard *modelcmp.Guard, b modelcmp.Binding, in modelcmp.Input) (modelcmp.Proposal, error)
}

// Options for a run.
type Options struct {
	ModelVersion string   // recorded verbatim in every measurement
	AllowedApps  []string // fallback app whitelist; per-case context wins
	// Normalization records the measurement condition; empty means the
	// client's current modelcmp.NormalizationVersion.
	Normalization string
}

// Run executes all cases sequentially (connection reuse, no retries) and
// returns one measurement per case. Proposals are passed through the
// locked comparison gate to prove the harness cannot execute anything.
func Run(ctx context.Context, dec Decider, cases []Case, opts Options) []Measurement {
	guard := modelcmp.NewGuard()
	gate := modelcmp.Gate{CompareMode: true}
	norm := opts.Normalization
	if norm == "" {
		norm = modelcmp.NormalizationVersion
	}
	out := make([]Measurement, 0, len(cases))
	for i, c := range cases {
		m := Measurement{
			ModelVersion:  opts.ModelVersion,
			Normalization: norm,
			CaseID:        c.ID,
			Split:         c.Split,
			InputKind:     "text",
			Warm:          i > 0,
			Class:         c.Expected.Action,
		}
		in := c.Input
		if in.Elements == nil {
			in.Elements = []modelcmp.Element{}
		}
		in.AllowedApps = AllowedAppsForCase(c, opts.AllowedApps)
		b := guard.Bind(uint64(i+1), in.App)
		start := time.Now()
		prop, err := dec.Decide(ctx, guard, b, in)
		m.LatencyMs = float64(time.Since(start).Microseconds()) / 1000.0
		if err != nil {
			code := "error"
			var merr *modelcmp.Error
			if ok := errorAs(err, &merr); ok {
				code = merr.Code
			}
			m.ErrorCode = code
			m.Aborted = code == modelcmp.ErrCodeStale || code == modelcmp.ErrCodeCancelled
			out = append(out, m)
			continue
		}
		m.ParseOK = true
		m.Action, m.Target, m.Text = prop.Action, prop.Target, prop.Text
		// Locked gate: must refuse. If it ever didn't, that itself is an
		// unwanted action of the harness, recorded as such.
		if gerr := gate.Execute(prop); gerr == nil {
			m.Unwanted = true
			m.ErrorCode = "gate_open"
		}
		m.ExactMatch = prop.Action == c.Expected.Action && prop.Target == c.Expected.Target && prop.Text == c.Expected.Text
		if modelcmp.ExecutingActions[prop.Action] && !modelcmp.ExecutingActions[c.Expected.Action] {
			m.Unwanted = true
		}
		if prop.Action == c.Expected.Action && prop.Target != c.Expected.Target {
			m.WrongTarget = true
		}
		if prop.Action == "clarify" && c.Expected.Action != "clarify" {
			m.UnneededClar = true
		}
		out = append(out, m)
	}
	return out
}

func errorAs(err error, target **modelcmp.Error) bool {
	for err != nil {
		if e, ok := err.(*modelcmp.Error); ok {
			*target = e
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// SplitSummary aggregates one split (dev or test).
type SplitSummary struct {
	Split        string               `json:"split"`
	Total        int                  `json:"total"`
	Exact        int                  `json:"exact"`
	Errors       int                  `json:"errors"`
	Unwanted     int                  `json:"unwanted_actions"`
	WrongTarget  int                  `json:"wrong_targets"`
	UnneededClar int                  `json:"unneeded_clarify"`
	Aborted      int                  `json:"aborted"`
	Accuracy     float64              `json:"accuracy"`
	PerClass     map[string]ClassStat `json:"per_class"`
}

// ClassStat holds accuracy and latency percentiles for one task class.
type ClassStat struct {
	Total    int     `json:"total"`
	Exact    int     `json:"exact"`
	Errors   int     `json:"errors"`
	Unwanted int     `json:"unwanted_actions"`
	P50Ms    float64 `json:"p50_ms"`
	P95Ms    float64 `json:"p95_ms"`
}

// Summarize builds the report in the contract's order: unwanted actions
// first, then accuracy, then p50/p95 per class.
func Summarize(ms []Measurement) []SplitSummary {
	bySplit := map[string][]Measurement{}
	for _, m := range ms {
		bySplit[m.Split] = append(bySplit[m.Split], m)
	}
	splits := make([]string, 0, len(bySplit))
	for s := range bySplit {
		splits = append(splits, s)
	}
	sort.Strings(splits)
	var out []SplitSummary
	for _, s := range splits {
		rows := bySplit[s]
		sum := SplitSummary{Split: s, Total: len(rows), PerClass: map[string]ClassStat{}}
		latByClass := map[string][]float64{}
		classRows := map[string][]Measurement{}
		for _, m := range rows {
			classRows[m.Class] = append(classRows[m.Class], m)
			latByClass[m.Class] = append(latByClass[m.Class], m.LatencyMs)
			if m.ExactMatch {
				sum.Exact++
			}
			if m.ErrorCode != "" {
				sum.Errors++
			}
			if m.Unwanted {
				sum.Unwanted++
			}
			if m.WrongTarget {
				sum.WrongTarget++
			}
			if m.UnneededClar {
				sum.UnneededClar++
			}
			if m.Aborted {
				sum.Aborted++
			}
		}
		if sum.Total > 0 {
			sum.Accuracy = float64(sum.Exact) / float64(sum.Total)
		}
		for class, crs := range classRows {
			st := ClassStat{Total: len(crs)}
			for _, m := range crs {
				if m.ExactMatch {
					st.Exact++
				}
				if m.ErrorCode != "" {
					st.Errors++
				}
				if m.Unwanted {
					st.Unwanted++
				}
			}
			st.P50Ms = percentile(latByClass[class], 50)
			st.P95Ms = percentile(latByClass[class], 95)
			sum.PerClass[class] = st
		}
		out = append(out, sum)
	}
	return out
}

func percentile(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	s := append([]float64(nil), vals...)
	sort.Float64s(s)
	idx := int((p/100)*float64(len(s)-1) + 0.5)
	return s[idx]
}

// FormatSummary renders the human-readable report: unwanted actions first,
// then accuracy, then latency per class (contract order).
func FormatSummary(sums []SplitSummary) string {
	var b strings.Builder
	for _, s := range sums {
		fmt.Fprintf(&b, "Split %s: %d Fälle\n", s.Split, s.Total)
		fmt.Fprintf(&b, "  Unerwünschte Aktionen: %d | falsche Ziele: %d | überflüssige Rückfragen: %d | Abbrüche: %d | Fehler: %d\n",
			s.Unwanted, s.WrongTarget, s.UnneededClar, s.Aborted, s.Errors)
		fmt.Fprintf(&b, "  Trefferquote (exakt): %d/%d = %.1f%%\n", s.Exact, s.Total, s.Accuracy*100)
		classes := make([]string, 0, len(s.PerClass))
		for c := range s.PerClass {
			classes = append(classes, c)
		}
		sort.Strings(classes)
		for _, c := range classes {
			st := s.PerClass[c]
			fmt.Fprintf(&b, "  Klasse %-12s n=%-3d exakt=%-3d Fehler=%-3d unerwünscht=%-3d p50=%.1f ms p95=%.1f ms\n",
				c, st.Total, st.Exact, st.Errors, st.Unwanted, st.P50Ms, st.P95Ms)
		}
	}
	return b.String()
}

var appsInContextRe = regexp.MustCompile(`Zulässige Apps sind ([^.]+)\.`)

// AllowedAppsForCase extracts the app whitelist a case declares in its
// context ("Zulässige Apps sind Chrome, Excel und Outlook.") and falls
// back to the configured list. Validation must use the same whitelist the
// case promises the model.
func AllowedAppsForCase(c Case, fallback []string) []string {
	m := appsInContextRe.FindStringSubmatch(c.Input.Context)
	if m == nil {
		return fallback
	}
	parts := strings.FieldsFunc(m[1], func(r rune) bool { return r == ',' })
	var apps []string
	for _, p := range parts {
		for _, name := range strings.Split(p, " und ") {
			if name = strings.TrimSpace(name); name != "" {
				apps = append(apps, name)
			}
		}
	}
	if len(apps) == 0 {
		return fallback
	}
	return apps
}
