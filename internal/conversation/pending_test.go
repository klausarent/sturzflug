package conversation

import (
	"path/filepath"
	"testing"
	"time"
)

func pendingStore(t *testing.T, now *time.Time) *Store {
	t.Helper()
	s, err := New(Options{
		Enabled: true, ClarifyTTL: 2 * time.Minute,
		Now: func() time.Time { return *now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func excelOutlook(s *Store, scope string) {
	s.SetPending(PendingClarification{
		Utterance: "schließ das",
		Question:  "Meinst du Excel oder Outlook?",
		Scope:     scope,
		Candidates: []Candidate{
			{Name: "Excel", App: "Excel", Target: "Excel"},
			{Name: "Outlook", App: "Outlook", Target: "Outlook"},
		},
	})
}

func TestPendingAnswerByName(t *testing.T) {
	now := time.Date(2026, 12, 18, 20, 0, 0, 0, time.UTC)
	for _, answer := range []string{"Excel", "excel bitte", "ich meine Excel", "das Excel", "nee, Excel"} {
		s := pendingStore(t, &now)
		excelOutlook(s, "private")
		ans := s.AnswerPending(answer, "private")
		if ans.Kind != AnswerResolved || ans.Candidate.Name != "Excel" {
			t.Errorf("%q: kind=%v candidate=%q, want resolved/Excel", answer, ans.Kind, ans.Candidate.Name)
		}
		if ans.ResolvedUtterance != "schließ Excel" {
			t.Errorf("%q: resolved = %q, want %q", answer, ans.ResolvedUtterance, "schließ Excel")
		}
		if _, ok := s.Pending("private"); ok {
			t.Errorf("%q: pending not consumed", answer)
		}
	}
}

func TestPendingAnswerOrdinalsAndOther(t *testing.T) {
	now := time.Date(2026, 12, 18, 20, 0, 0, 0, time.UTC)
	cases := map[string]string{
		"das erste": "Excel", "erste": "Excel", "eins": "Excel", "1": "Excel",
		"das zweite": "Outlook", "zwei": "Outlook", "das letzte": "Outlook",
		"das andere": "Outlook", "andere": "Outlook",
	}
	for answer, want := range cases {
		s := pendingStore(t, &now)
		excelOutlook(s, "private")
		ans := s.AnswerPending(answer, "private")
		if ans.Kind != AnswerResolved || ans.Candidate.Name != want {
			t.Errorf("%q: kind=%v candidate=%q, want resolved/%s", answer, ans.Kind, ans.Candidate.Name, want)
		}
	}
	// Ordinal out of range keeps the question open.
	s := pendingStore(t, &now)
	excelOutlook(s, "private")
	if ans := s.AnswerPending("das dritte", "private"); ans.Kind != AnswerUnmatched {
		t.Fatalf("out-of-range ordinal: kind=%v, want unmatched", ans.Kind)
	}
	if _, ok := s.Pending("private"); !ok {
		t.Fatal("pending dropped after unmatched ordinal")
	}
}

func TestPendingYesNo(t *testing.T) {
	now := time.Date(2026, 12, 18, 20, 0, 0, 0, time.UTC)
	// "ja" with several candidates answers nothing; question stays.
	s := pendingStore(t, &now)
	excelOutlook(s, "private")
	if ans := s.AnswerPending("ja", "private"); ans.Kind != AnswerUnmatched {
		t.Fatalf("ja ambiguous: kind=%v, want unmatched", ans.Kind)
	}
	if _, ok := s.Pending("private"); !ok {
		t.Fatal("pending dropped after ambiguous ja")
	}
	// "ja" with one candidate picks it.
	s = pendingStore(t, &now)
	s.SetPending(PendingClarification{
		Utterance: "schließ das", Question: "Meinst du Excel?",
		Candidates: []Candidate{{Name: "Excel", App: "Excel"}},
	})
	if ans := s.AnswerPending("ja", "private"); ans.Kind != AnswerResolved || ans.Candidate.Name != "Excel" {
		t.Fatalf("ja single: %+v", ans)
	}
	// "nein" / "keins davon" cancel cleanly and consume.
	for _, answer := range []string{"nein", "keins davon", "keines", "abbrechen", "vergiss es"} {
		s = pendingStore(t, &now)
		excelOutlook(s, "private")
		if ans := s.AnswerPending(answer, "private"); ans.Kind != AnswerCancelled {
			t.Errorf("%q: kind=%v, want cancelled", answer, ans.Kind)
		}
		if _, ok := s.Pending("private"); ok {
			t.Errorf("%q: pending not consumed on cancel", answer)
		}
	}
}

func TestPendingReplacedByNewCommand(t *testing.T) {
	now := time.Date(2026, 12, 18, 20, 0, 0, 0, time.UTC)
	for _, utterance := range []string{
		"öffne Chrome", "such nach Jazz", "schreib eine Nachricht an Anna",
		"öffne das Dokument über die Quartalszahlen im Ordner Berichte",
	} {
		s := pendingStore(t, &now)
		excelOutlook(s, "private")
		if ans := s.AnswerPending(utterance, "private"); ans.Kind != AnswerReplaced {
			t.Errorf("%q: kind=%v, want replaced", utterance, ans.Kind)
		}
		if _, ok := s.Pending("private"); ok {
			t.Errorf("%q: pending not dropped on replace", utterance)
		}
	}
	// Short filler keeps the question open instead of replacing it.
	s := pendingStore(t, &now)
	excelOutlook(s, "private")
	if ans := s.AnswerPending("ähm", "private"); ans.Kind != AnswerUnmatched {
		t.Fatalf("filler: kind=%v, want unmatched", ans.Kind)
	}
}

func TestPendingExpiry(t *testing.T) {
	now := time.Date(2026, 12, 18, 20, 0, 0, 0, time.UTC)
	s := pendingStore(t, &now)
	excelOutlook(s, "private")
	now = now.Add(2*time.Minute + time.Second)
	if ans := s.AnswerPending("Excel", "private"); ans.Kind != AnswerExpired {
		t.Fatalf("expired answer: kind=%v, want expired", ans.Kind)
	}
	if _, ok := s.Pending("private"); ok {
		t.Fatal("expired pending still stored")
	}
	// No pending at all: route normally.
	if ans := s.AnswerPending("Excel", "private"); ans.Kind != AnswerNone {
		t.Fatalf("no pending: kind=%v, want none", ans.Kind)
	}
}

func TestPendingScopeSeparation(t *testing.T) {
	now := time.Date(2026, 12, 18, 20, 0, 0, 0, time.UTC)
	s := pendingStore(t, &now)
	excelOutlook(s, "netco")
	// Answer in the wrong scope must not resolve (or consume) it.
	if ans := s.AnswerPending("Excel", "private"); ans.Kind != AnswerNone {
		t.Fatalf("cross-scope answer: kind=%v, want none", ans.Kind)
	}
	if _, ok := s.Pending("netco"); !ok {
		t.Fatal("netco pending consumed from private scope")
	}
	if ans := s.AnswerPending("Outlook", "netco"); ans.Kind != AnswerResolved || ans.Candidate.Name != "Outlook" {
		t.Fatalf("same-scope answer: %+v", ans)
	}
}

func TestPendingPersistenceAndReload(t *testing.T) {
	now := time.Date(2026, 12, 18, 20, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "conversation.json")
	opts := Options{
		Path: path, Enabled: true, ClarifyTTL: 2 * time.Minute,
		Now: func() time.Time { return now },
	}
	s, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	excelOutlook(s, "private")

	// Restart inside the TTL: question resumes and answers.
	s2, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := s2.Pending("private")
	if !ok || p.Utterance != "schließ das" || len(p.Candidates) != 2 {
		t.Fatalf("reloaded pending: %+v ok=%v", p, ok)
	}
	if ans := s2.AnswerPending("Excel", "private"); ans.Kind != AnswerResolved {
		t.Fatalf("answer after reload: kind=%v", ans.Kind)
	}

	// Restart after the TTL: question is dropped on load.
	excelOutlook(s2, "private")
	now = now.Add(3 * time.Minute)
	s3, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s3.Pending("private"); ok {
		t.Fatal("expired pending survived reload")
	}

	// Clear forgets the pending question too.
	now = now.Add(-3 * time.Minute)
	excelOutlook(s3, "private")
	if err := s3.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, ok := s3.Pending("private"); ok {
		t.Fatal("pending survived Clear")
	}
}

func TestPendingReplacesSameScope(t *testing.T) {
	now := time.Date(2026, 12, 18, 20, 0, 0, 0, time.UTC)
	s := pendingStore(t, &now)
	excelOutlook(s, "private")
	s.SetPending(PendingClarification{
		Utterance: "klick dort", Question: "Meinst du Speichern oder Abbrechen?",
		Candidates: []Candidate{{Name: "Speichern"}, {Name: "Abbrechen"}},
	})
	ans := s.AnswerPending("Speichern", "private")
	if ans.Kind != AnswerResolved || ans.ResolvedUtterance != "klick Speichern" {
		t.Fatalf("replaced pending answer: %+v", ans)
	}
}
