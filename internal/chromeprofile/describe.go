package chromeprofile

// C-09/C-13: Auskunft über das aktive Profil und Profilwechsel
// mitten in der Aufgabe, ohne im falschen Profil etwas zu ändern.

import "strings"

// DescribeActive beantwortet „In welchem Profil bin ich gerade?“
// aus den Zuordnungen. Unbekanntes Profil wird ehrlich als
// unbekannt benannt, nie geraten. Reine Auskunft, kein Wechsel.
func (s *Store) DescribeActive(activeProfileDir string) string {
	var projects []string
	label := ""
	for _, m := range s.Mappings {
		if strings.EqualFold(m.Profile.Dir, activeProfileDir) {
			projects = append(projects, m.Project)
			label = m.Profile.Label
		}
	}
	if len(projects) == 0 {
		return "Aktives Profil: " + activeProfileDir +
			" — dafür habe ich keine Projekt-Zuordnung gespeichert."
	}
	name := activeProfileDir
	if label != "" {
		name = label + " (" + activeProfileDir + ")"
	}
	return "Aktives Profil: " + name + ", zugeordnet: " + strings.Join(projects, ", ") + "."
}

// SwitchPlan ist C-13: Aufgabe im anderen Profil fortsetzen.
// Im aktuellen (falschen) Profil wird nichts verändert/gelöscht;
// dieselbe URL wird im Zielprofil geöffnet.
type SwitchPlan struct {
	Launch     bool
	ProfileDir string
	URL        string
	Ask        string
	Steps      []string
}

func (s *Store) SwitchPlan(project, currentURL string) SwitchPlan {
	res := s.Resolve(project)
	if res.Resolution != Exact || res.Mapping == nil {
		return SwitchPlan{Ask: res.Question(project)}
	}
	url := currentURL
	if url == "" {
		url = res.Mapping.URL
	}
	return SwitchPlan{
		Launch: true, ProfileDir: res.Mapping.Profile.Dir, URL: url,
		Steps: []string{
			"Im aktuellen Profil nichts verändern",
			"Chrome mit Profil " + res.Mapping.Profile.Dir + " öffnen",
			"Gleiche Seite dort öffnen: " + url,
		},
	}
}
