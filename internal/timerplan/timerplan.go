// Package timerplan parst Timer- und Erinnerungs-Aufträge
// (Testkatalog A-09, A-10) als reine Zeitlogik: deutsche
// Dauerangaben („25 Minuten“, „anderthalb Stunden“) und Uhrzeiten
// („um 16 Uhr“, „16:30“). Das Warten/Melden macht die Engine;
// ein Timer blockiert nie andere Arbeit.
package timerplan

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	reHours   = regexp.MustCompile(`(?i)(\d+(?:[.,]\d+)?)\s*(?:stunden?|std\.?|h)\b`)
	reMinutes = regexp.MustCompile(`(?i)(\d+)\s*(?:minuten?|min\.?)\b`)
	reSeconds = regexp.MustCompile(`(?i)(\d+)\s*(?:sekunden?|sek\.?)\b`)
	reClock   = regexp.MustCompile(`(?i)(?:um\s+)?(\d{1,2})(?::(\d{2}))?\s*uhr|(?:um\s+)(\d{1,2}):(\d{2})\b`)
)

// ParseDurationDE erkennt „Timer auf 25 Minuten“, „1 Stunde 30
// Minuten“, „anderthalb Stunden“, „eine halbe Stunde“.
func ParseDurationDE(s string) (time.Duration, bool) {
	lower := strings.ToLower(s)
	switch {
	case strings.Contains(lower, "anderthalb stunden"):
		return 90 * time.Minute, true
	case strings.Contains(lower, "halbe stunde"), strings.Contains(lower, "halben stunde"):
		return 30 * time.Minute, true
	case strings.Contains(lower, "viertelstunde"):
		return 15 * time.Minute, true
	}
	var total time.Duration
	found := false
	if m := reHours.FindStringSubmatch(lower); m != nil {
		v, err := strconv.ParseFloat(strings.Replace(m[1], ",", ".", 1), 64)
		if err == nil {
			total += time.Duration(v * float64(time.Hour))
			found = true
		}
	}
	if m := reMinutes.FindStringSubmatch(lower); m != nil {
		v, _ := strconv.Atoi(m[1])
		total += time.Duration(v) * time.Minute
		found = true
	}
	if m := reSeconds.FindStringSubmatch(lower); m != nil {
		v, _ := strconv.Atoi(m[1])
		total += time.Duration(v) * time.Second
		found = true
	}
	if !found || total <= 0 {
		return 0, false
	}
	return total, true
}

// ParseClockDE erkennt „um 16 Uhr“ und „um 16:30“.
func ParseClockDE(s string) (hour, minute int, ok bool) {
	m := reClock.FindStringSubmatch(s)
	if m == nil {
		return 0, 0, false
	}
	hStr, mStr := m[1], m[2]
	if hStr == "" {
		hStr, mStr = m[3], m[4]
	}
	hour, _ = strconv.Atoi(hStr)
	if mStr != "" {
		minute, _ = strconv.Atoi(mStr)
	}
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, 0, false
	}
	return hour, minute, true
}

// NextOccurrence: heute zur Uhrzeit, wenn sie noch kommt, sonst
// morgen. Nie in der Vergangenheit (Erinnerung darf nicht sofort
// oder gar nicht feuern, nur weil 16 Uhr schon war).
func NextOccurrence(now time.Time, hour, minute int) time.Time {
	y, mo, d := now.Date()
	at := time.Date(y, mo, d, hour, minute, 0, 0, now.Location())
	if !at.After(now) {
		at = at.AddDate(0, 0, 1)
	}
	return at
}

// Reminder ist eine angelegte Erinnerung (A-10). Inhalt bleibt
// lokal, wird nie an Dritte gesendet.
type Reminder struct {
	At   time.Time
	Text string
}

// PlanReminder baut die Erinnerung aus einem Auftrag wie
// „erinner mich um 16 Uhr an den Anruf“.
func PlanReminder(utterance string, now time.Time) (Reminder, bool) {
	h, m, ok := ParseClockDE(utterance)
	if !ok {
		return Reminder{}, false
	}
	text := utterance
	if idx := strings.Index(strings.ToLower(text), " an "); idx >= 0 {
		text = strings.TrimSpace(text[idx+4:])
	}
	text = strings.Trim(text, " .")
	if text == "" {
		text = "Erinnerung"
	}
	return Reminder{At: NextOccurrence(now, h, m), Text: text}, true
}
