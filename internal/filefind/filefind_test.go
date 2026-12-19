package filefind

import (
	"testing"
	"time"
)

func TestFindYesterdayUnique(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.Local)
	files := []File{
		{Name: "Präsentation-Kunde.pptx", ModTime: now.AddDate(0, 0, -1)},
		{Name: "Präsentation-Alt.pptx", ModTime: now.AddDate(0, 0, -7)},
		{Name: "Notizen.txt", ModTime: now.AddDate(0, 0, -1)},
	}
	r := Find(files, "Präsentation", "gestern", now)
	if r.Open == nil || r.Open.Name != "Präsentation-Kunde.pptx" {
		t.Fatalf("A-06: gestrige Präsentation eindeutig, got %+v", r)
	}
}

func TestFindAmbiguousAsks(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.Local)
	files := []File{
		{Name: "Arent-Angebot.pdf", ModTime: now},
		{Name: "Arent-Rechnung.pdf", ModTime: now.Add(-time.Hour)},
	}
	r := Find(files, "Arent", "", now)
	if r.Open != nil || r.Ask == "" || len(r.Candidates) != 2 {
		t.Fatalf("N-04: mehrdeutig = Rückfrage, got %+v", r)
	}
	r = Find(files, "gibtsnicht", "", now)
	if r.Open != nil || r.Ask == "" {
		t.Fatalf("nicht gefunden ehrlich melden, got %+v", r)
	}
}
