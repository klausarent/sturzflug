package windowplan

import "testing"

func monitors() []Monitor {
	// strategiert-1: FHD links (negativ), 2x 4K.
	return []Monitor{
		{Name: "DISPLAY1", Left: 3840, Top: 0, Width: 3840, Height: 2160},
		{Name: "DISPLAY3", Left: -1920, Top: 0, Width: 1920, Height: 1080},
		{Name: "DISPLAY2", Left: 0, Top: 0, Width: 3840, Height: 2160},
	}
}

func TestNamedMonitorSeatView(t *testing.T) {
	m, ok := NamedMonitor(monitors(), "mittleren")
	if !ok || m.Name != "DISPLAY2" || m.Left != 0 {
		t.Fatalf("Mitte aus Sitzsicht = DISPLAY2, got %+v", m)
	}
	m, _ = NamedMonitor(monitors(), "links")
	if m.Left != -1920 {
		t.Fatalf("links = negativer FHD, got %+v", m)
	}
	r := MoveTo(m)
	if r.Left != -1912 || r.Width != 1904 {
		t.Fatalf("MoveTo-Rand falsch: %+v", r)
	}
}

func TestSideBySideMinimizesNeverCloses(t *testing.T) {
	m, _ := NamedMonitor(monitors(), "Mitte")
	plan := SideBySide(m, "Terminal", "Chrome", []string{"Terminal", "Chrome", "Excel", "Outlook"})
	if plan.Left.Width != 1920 || plan.Right.Left != 1920 {
		t.Fatalf("Hälften falsch: %+v", plan)
	}
	if len(plan.Close) != 0 {
		t.Fatal("A-02: minimieren, nie schließen")
	}
	if len(plan.Minimize) != 2 {
		t.Fatalf("Rest minimieren: %v", plan.Minimize)
	}
}
