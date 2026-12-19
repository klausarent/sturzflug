// Package resume baut den Wiederaufnahme-Stand („Wo waren wir
// stehen geblieben?“, Katalog I-09/I-10/I-11, Onboarding Stufe 6)
// aus Gesprächsgedächtnis, offenen Intention-Punkten und
// Projekt-Zuordnung. Strukturiert plus deutscher Text, mit Datum
// des Stands; Referenzen älter als 2 Minuten werden erfragt statt
// still fortgesetzt. Diktat-Inhalte und Secrets kommen nicht vor
// (Turns sind bereits redigiert, hier wird zusätzlich gefiltert).
package resume

import (
	"fmt"
	"strings"
	"time"

	"github.com/klausarent/sturzflug/internal/chromeprofile"
	"github.com/klausarent/sturzflug/internal/conversation"
	"github.com/klausarent/sturzflug/internal/intention"
)

// Stand ist der strukturierte Wiederaufnahme-Stand.
type Stand struct {
	Scope        string
	LastAction   string
	LastApp      string
	LastTarget   string
	OpenGoal     string
	OpenPoints   []string
	Project      string
	ProfileNote  string
	At           time.Time // Zeitpunkt des letzten Stands
	Stale        bool      // älter als Referenz-Grenze
	AskBeforeUse bool      // „das“/„noch mal“ erst erfragen
}

// ReferenceTTL: Referenzen älter als 2 Minuten nicht still fortsetzen.
const ReferenceTTL = 2 * time.Minute

// Build kombiniert die Quellen für einen Scope. project optional
// (I-11: „Weiter am notamsign-Thema“ lädt Profil + offene Punkte,
// führt aber keine alten Aufträge erneut aus).
func Build(turns []conversation.Turn, goal *conversation.Goal,
	notes *intention.Store, profiles *chromeprofile.Store,
	scope, project string, now time.Time) Stand {
	st := Stand{Scope: scope, Project: project}
	// Letzter Turn im Scope = letzte bestätigte Aktion/App.
	for i := len(turns) - 1; i >= 0; i-- {
		t := turns[i]
		if scope != "" && t.Scope != "" && t.Scope != scope {
			continue
		}
		st.LastAction = firstNonEmpty(t.Action, t.Result, t.Utterance)
		st.LastApp = t.App
		st.LastTarget = t.Target
		st.At = t.At
		break
	}
	if goal != nil && (scope == "" || goal.Scope == "" || goal.Scope == scope) {
		st.OpenGoal = goal.Text
		if st.At.IsZero() || goal.UpdatedAt.After(st.At) {
			st.At = goal.UpdatedAt
		}
	}
	if notes != nil {
		for _, n := range notes.Open() {
			label := n.Task
			if n.When != "" {
				label += " (" + n.When + ")"
			}
			if n.Paused {
				label += " (pausiert)"
			}
			st.OpenPoints = append(st.OpenPoints, label)
		}
	}
	if profiles != nil && project != "" {
		if res := profiles.Resolve(project); res.Resolution == chromeprofile.Exact && res.Mapping != nil {
			st.ProfileNote = fmt.Sprintf("Profil %s (%s)",
				res.Mapping.Profile.Label, res.Mapping.Profile.Dir)
		} else {
			st.ProfileNote = "Profil für " + project + " noch nicht zugeordnet"
		}
	}
	if !st.At.IsZero() && now.Sub(st.At) > ReferenceTTL {
		st.Stale = true
		st.AskBeforeUse = true
	}
	// Secrets/Diktat-Inhalte nie in den Stand übernehmen.
	st.LastAction = conversation.Redact(st.LastAction)
	return st
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// Text rendert den Stand als Ansage mit Datum.
func (st Stand) Text(now time.Time) string {
	var b strings.Builder
	if st.At.IsZero() && len(st.OpenPoints) == 0 && st.OpenGoal == "" {
		return "Kein gespeicherter Stand — wir fangen frisch an."
	}
	fmt.Fprintf(&b, "Stand von %s:", st.At.Format("02.01. 15:04"))
	if st.Project != "" {
		fmt.Fprintf(&b, "\n- Projekt: %s", st.Project)
		if st.ProfileNote != "" {
			fmt.Fprintf(&b, " (%s)", st.ProfileNote)
		}
	}
	if st.LastAction != "" {
		fmt.Fprintf(&b, "\n- Zuletzt: %s", st.LastAction)
		if st.LastApp != "" {
			fmt.Fprintf(&b, " in %s", st.LastApp)
		}
	}
	if st.OpenGoal != "" {
		fmt.Fprintf(&b, "\n- Offenes Ziel: %s", st.OpenGoal)
	}
	for _, p := range st.OpenPoints {
		fmt.Fprintf(&b, "\n- Offen: %s", p)
	}
	if st.AskBeforeUse {
		b.WriteString("\nDer Stand ist älter als 2 Minuten — ich setze nichts still fort, sag mir, womit es weitergeht.")
	}
	return b.String()
}
