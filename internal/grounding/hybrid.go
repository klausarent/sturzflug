package grounding

import (
	"strings"
)

// FastControl represents a visible native Win32 child control for instant offline matching.
type FastControl struct {
	Name      string
	CenterX   int
	CenterY   int
	Sensitive bool
}

// TryWin32FastMatch attempts an exact (case-insensitive) match against visible Win32 child controls
// in < 1 ms and 0 network tokens. Returns (res, true) only on an unambiguous non-sensitive match.
func TryWin32FastMatch(target string, controls []FastControl) (GroundResult, bool) {
	q := strings.ToLower(strings.TrimSpace(target))
	if q == "" || len(controls) == 0 {
		return GroundResult{}, false
	}
	var matches []FastControl
	for _, c := range controls {
		if c.Sensitive {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(c.Name, "&", "")))
		if name == "" {
			continue
		}
		if name == q {
			matches = append(matches, c)
		}
	}
	if len(matches) == 1 {
		m := matches[0]
		return GroundResult{
			ScreenX:    m.CenterX,
			ScreenY:    m.CenterY,
			Source:     "win32_fast",
			Confidence: 1.0,
			LatencyMs:  0.2,
			TargetHint: m.Name,
		}, true
	}
	return GroundResult{}, false
}
