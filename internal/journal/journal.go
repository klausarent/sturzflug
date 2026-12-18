package journal

import (
	"sync"
	"time"
)

// Entry records a single executed desktop action for transparency and "rückgängig".
type Entry struct {
	Timestamp time.Time
	Summary   string
	Undoable  bool
}

// Journal is a bounded thread-safe ring buffer of recent executed actions.
type Journal struct {
	mu      sync.Mutex
	maxSize int
	entries []Entry
}

// New creates a bounded action journal.
func New(maxSize int) *Journal {
	if maxSize <= 0 {
		maxSize = 32
	}
	return &Journal{
		maxSize: maxSize,
		entries: make([]Entry, 0, maxSize),
	}
}

// Record appends an executed action to the journal.
func (j *Journal) Record(summary string, undoable bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.entries) >= j.maxSize {
		copy(j.entries, j.entries[1:])
		j.entries = j.entries[:j.maxSize-1]
	}
	j.entries = append(j.entries, Entry{
		Timestamp: time.Now(),
		Summary:   summary,
		Undoable:  undoable,
	})
}

// Last returns the most recent entry, if any.
func (j *Journal) Last() (Entry, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.entries) == 0 {
		return Entry{}, false
	}
	return j.entries[len(j.entries)-1], true
}

// Len returns the number of recorded actions.
func (j *Journal) Len() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.entries)
}
