package journal

import "testing"

func TestJournalRingBuffer(t *testing.T) {
	j := New(3)
	j.Record("a", true)
	j.Record("b", false)
	j.Record("c", true)
	j.Record("d", true)
	if j.Len() != 3 {
		t.Fatalf("expected capped len=3, got %d", j.Len())
	}
	last, ok := j.Last()
	if !ok || last.Summary != "d" {
		t.Fatalf("expected last='d', got (%+v, %v)", last, ok)
	}
}
