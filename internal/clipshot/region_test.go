package clipshot

import "testing"

func TestPlanRegion(t *testing.T) {
	win := Region{Left: 0, Top: 0, Width: 1920, Height: 1080}
	p := PlanRegion(win, "Fehlermeldung unten rechts")
	if p.Full || p.Region.Left != 960 || p.Region.Top != 540 {
		t.Fatalf("K-09 unten rechts = Viertel, got %+v", p)
	}
	p = PlanRegion(win, "irgendwo da")
	if !p.Full || p.Note == "" {
		t.Fatalf("K-09 unklar = Vollbild statt falscher Ausschnitt, got %+v", p)
	}
}

func TestPlanMonitorShot(t *testing.T) {
	mons := []MonitorRect{
		{Name: "DISPLAY2", Region: Region{Left: 0, Width: 3840, Height: 2160}},
		{Name: "DISPLAY3", Region: Region{Left: -1920, Width: 1920, Height: 1080}},
		{Name: "DISPLAY1", Region: Region{Left: 3840, Width: 3840, Height: 2160}},
	}
	p := PlanMonitorShot(mons, "linken Bildschirm")
	if p.Target != "DISPLAY3" || p.Region.Left != -1920 {
		t.Fatalf("K-10 links aus Sitzsicht, got %+v", p)
	}
	if p := PlanMonitorShot(mons, "den da"); p.Note == "" {
		t.Fatal("K-10 unklar = Rückfrage statt falscher Monitor")
	}
}
