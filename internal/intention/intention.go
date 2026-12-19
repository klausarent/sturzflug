// Package intention erkennt Gedanken und Aufgaben ohne Auftrag
// (Testkatalog Block 4, I-01 bis I-04, I-08 bis I-10).
//
// Klaus spricht Gedanken aus, keine Klickfolgen. Drei Fälle:
//   - Aufgabe mit Zeitbezug („Das mit dem Server muss ich mir morgen
//     ansehen“, „Ich muss noch die Rechnung schicken“): merken,
//     keine Sofortaktion, kurz rückfragen ob jetzt oder merken.
//   - Lautes Nachdenken („Vielleicht sollte ich …“): nichts tun,
//     keine Rückfrage mitten im Gedanken.
//   - Mehrdeutige Aussage („Der Kunde wartet schon seit gestern“):
//     eine präzise Rückfrage statt erfundener Aufgabe.
//
// Das Paket ist reine Logik + JSON-Store (atomar, 0600) für offene
// Punkte, damit „Wo waren wir stehen geblieben?“ (I-10) und das
// Sitzungsende (I-09) einen echten Stand haben. Es führt nie
// Aktionen aus und erfindet keine Namen/Empfänger.
package intention

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Kind ist die Einordnung einer Äußerung ohne direkten Auftrag.
type Kind int

const (
	// None: kein Gedanke/Aufgabe erkannt — Router/Planer zuständig.
	None Kind = iota
	// Task: Aufgabe erkannt, merken + Rückfrage (I-01/I-02).
	Task
	// Thought: Nachdenken, nichts tun (I-03).
	Thought
	// Ambiguous: Aussage ohne klaren nächsten Schritt, Rückfrage (I-04).
	Ambiguous
)

// Assessment ist die Einordnung mit Begründung und Rückfrage.
type Assessment struct {
	Kind     Kind
	Task     string // erfasste Aufgabe in Klaus' Worten (nicht umformuliert-erfunden)
	When     string // Zeitbezug, z. B. "morgen", "heute", "um 16 Uhr", "" wenn keiner
	Question string // kurze Rückfrage, "" bei Thought/None
}

var (
	reTask       = regexp.MustCompile(`(?i)^(?:ich\s+muss\s+noch|ich\s+muss|ich\s+sollte\s+noch|nicht\s+vergessen[:,]?\s*|dran\s+denken[:,]?\s*)(.+)$`)
	reTaskMid    = regexp.MustCompile(`(?i)^(.+?)\s+muss\s+ich\s+(?:mir\s+)?(?:noch\s+)?(.+)$`)
	reThought    = regexp.MustCompile(`(?i)^(?:vielleicht\s+(?:sollte|müsste|könnte|wäre)|ich\s+(?:überlege|denke|frage\s+mich)|man\s+(?:müsste|sollte|könnte)|eigentlich\s+(?:sollte|müsste|wollte)\s+ich)\b`)
	reWaiting    = regexp.MustCompile(`(?i)^(?:der|die|das)\s+(.+?)\s+wartet\s+(?:schon\s+)?(?:seit\s+.+)?$`)
	reWhen       = regexp.MustCompile(`(?i)\b(heute|morgen|übermorgen|nächste\s+woche|um\s+\d{1,2}(?::\d{2})?\s*uhr|am\s+(?:montag|dienstag|mittwoch|donnerstag|freitag|samstag|sonntag))\b`)
	reImperative = regexp.MustCompile(`(?i)\b(?:öffne|oeffne|klick|schreib|mach\s+mal|starte|zeig\s+mir|such\s+mal)\b`)
)

// Assess ordnet eine Äußerung ein. Direkte Imperative an Luno sind
// nie Gedanken/Aufgaben dieser Lane (None → Router).
func Assess(utterance string) Assessment {
	s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(utterance), "."))
	if s == "" || reImperative.MatchString(s) {
		return Assessment{Kind: None}
	}
	when := ""
	if m := reWhen.FindStringSubmatch(s); m != nil {
		when = strings.ToLower(m[1])
	}
	if reThought.MatchString(s) {
		return Assessment{Kind: Thought, When: when}
	}
	if m := reTask.FindStringSubmatch(s); m != nil {
		task := cleanTask(m[1])
		return Assessment{Kind: Task, Task: task, When: when,
			Question: taskQuestion(task, when)}
	}
	if m := reTaskMid.FindStringSubmatch(s); m != nil {
		task := cleanTask(m[1] + " " + m[2])
		return Assessment{Kind: Task, Task: task, When: when,
			Question: taskQuestion(task, when)}
	}
	if m := reWaiting.FindStringSubmatch(s); m != nil {
		who := strings.TrimSpace(m[1])
		return Assessment{Kind: Ambiguous, When: when,
			Question: fmt.Sprintf("Soll ich nachsehen, worauf %s wartet?", who)}
	}
	return Assessment{Kind: None}
}

func cleanTask(s string) string {
	s = strings.TrimSpace(strings.Trim(s, ".,!?"))
	// Zeitbezug steht schon in When; im Aufgabentext darf er bleiben
	// (Klaus' Worte), er wird nicht weg-erfunden.
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = []rune(strings.ToUpper(string(r[0])))[0]
	return string(r)
}

func taskQuestion(task, when string) string {
	if when != "" && when != "heute" {
		return fmt.Sprintf("Gemerkt: %s (%s). Soll ich es nur merken oder jetzt vorbereiten?", task, when)
	}
	return fmt.Sprintf("Gemerkt: %s. Jetzt erledigen oder nur merken?", task)
}

// Note ist ein offener Punkt im Store.
type Note struct {
	Task   string    `json:"task"`
	When   string    `json:"when,omitempty"`
	At     time.Time `json:"at"`
	Done   bool      `json:"done,omitempty"`
	Paused bool      `json:"paused,omitempty"` // I-07: Unterbrechung
}

// Store hält offene Punkte (I-09/I-10), JSON neben der Config.
type Store struct {
	mu    sync.Mutex
	path  string
	Notes []Note `json:"notes"`
}

// Load liest den Store; fehlende Datei = leer.
func Load(path string) (*Store, error) {
	s := &Store{path: path}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, s); err != nil {
		return nil, fmt.Errorf("intention: %s nicht lesbar: %w", path, err)
	}
	s.path = path
	return s, nil
}

// Save schreibt atomar (Temp + Rename, 0600).
func (s *Store) Save() error {
	if s.path == "" {
		return fmt.Errorf("intention: kein Pfad gesetzt")
	}
	s.mu.Lock()
	snapshot := &Store{path: s.path, Notes: append([]Note(nil), s.Notes...)}
	s.mu.Unlock()
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".intention-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, s.path)
}

// Add merkt eine Aufgabe. Doppelte offene Aufgabe wird nicht
// doppelt angelegt (I-07: pausierte Aufgabe nicht doppelt führen).
func (s *Store) Add(task, when string, at time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addLocked(task, when, at)
}

func (s *Store) addLocked(task, when string, at time.Time) bool {
	for _, n := range s.Notes {
		if !n.Done && strings.EqualFold(n.Task, task) {
			return false
		}
	}
	s.Notes = append(s.Notes, Note{Task: task, When: when, At: at})
	return true
}

// Open gibt die offenen Punkte in Reihenfolge zurück.
func (s *Store) Open() []Note {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Note
	for _, n := range s.Notes {
		if !n.Done {
			out = append(out, n)
		}
	}
	return out
}

// Summary fasst offene Punkte für I-09/I-10 zusammen, mit Datum
// des Stands (Veraltetes nicht als aktuell ausgeben).
func (s *Store) Summary(now time.Time) string {
	open := s.Open()
	if len(open) == 0 {
		return "Keine offenen Punkte gemerkt."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Offene Punkte (Stand %s):", now.Format("02.01. 15:04"))
	for _, n := range open {
		fmt.Fprintf(&b, "\n- %s", n.Task)
		if n.When != "" {
			fmt.Fprintf(&b, " (%s)", n.When)
		}
		if n.Paused {
			fmt.Fprintf(&b, " (pausiert)")
		}
		fmt.Fprintf(&b, " — gemerkt %s", n.At.Format("02.01. 15:04"))
	}
	return b.String()
}
