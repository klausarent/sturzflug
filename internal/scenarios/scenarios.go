// Package scenarios is the everyday/work scenario suite for Sturzflug.
//
// Two layers, clearly labelled:
//   - Simulated: deterministic logic tests against simulated UIA trees
//     and the real router/decision/conversation/planner code. Runs
//     anywhere (go test ./...), no Windows, no logins. Browser work
//     apps (Google Ads, HubSpot, Shopify, Notion, WhatsApp Web) only
//     ever appear as simulated trees here.
//   - Real windows: tools/test-harness/windows-harness.ps1 drives real
//     Notepad/Explorer/Edge test windows on Windows (see
//     docs/test-harness.md). Nothing here sends, deletes or buys.
//
// Monitor model mirrors the measured strategiert-1 setup
// (2026-12-18): two 4K displays at 150 % and one Full-HD at 100 %
// left of primary, so negative coordinates and mixed DPI are the
// default case, not an edge case.
package scenarios

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/klausarent/sturzflug/internal/conversation"
	"github.com/klausarent/sturzflug/internal/decision"
	"github.com/klausarent/sturzflug/internal/liveguard"
	"github.com/klausarent/sturzflug/internal/namefix"
	"github.com/klausarent/sturzflug/internal/planner"
	"github.com/klausarent/sturzflug/internal/router"
	"github.com/klausarent/sturzflug/internal/speakergate"
	"github.com/klausarent/sturzflug/internal/voicepath"
)

// Monitor is one physical display in virtual-desktop coordinates.
type Monitor struct {
	Name    string
	Left    int
	Top     int
	Width   int // physical px
	Height  int
	DPI     int // 96 = 100 %, 144 = 150 %
	Primary bool
}

// Scale is the DPI scale factor (1.0 at 100 %, 1.5 at 150 %).
func (m Monitor) Scale() float64 { return float64(m.DPI) / 96.0 }

// LogicalSize is the size a DPI-unaware app would see.
func (m Monitor) LogicalSize() (int, int) {
	return int(math.Round(float64(m.Width) / m.Scale())),
		int(math.Round(float64(m.Height) / m.Scale()))
}

// Contains reports whether a physical point is on this monitor.
func (m Monitor) Contains(x, y int) bool {
	return x >= m.Left && x < m.Left+m.Width && y >= m.Top && y < m.Top+m.Height
}

// LogicalToPhysical converts a point given in this monitor's logical
// (scaled) coordinates, relative to the monitor origin, into physical
// virtual-desktop coordinates. This is the conversion that breaks
// when a 150 % 4K click target is computed in 100 % coordinates.
func (m Monitor) LogicalToPhysical(lx, ly int) (int, int) {
	return m.Left + int(math.Round(float64(lx)*m.Scale())),
		m.Top + int(math.Round(float64(ly)*m.Scale()))
}

// PhysicalToLogical is the inverse of LogicalToPhysical.
func (m Monitor) PhysicalToLogical(x, y int) (int, int) {
	return int(math.Round(float64(x-m.Left) / m.Scale())),
		int(math.Round(float64(y-m.Top) / m.Scale()))
}

// StrategiertMonitors is the measured layout of strategiert-1.
var StrategiertMonitors = []Monitor{
	{Name: "DISPLAY3", Left: -1920, Top: 0, Width: 1920, Height: 1080, DPI: 96},
	{Name: "DISPLAY2", Left: 0, Top: 0, Width: 3840, Height: 2160, DPI: 144, Primary: true},
	{Name: "DISPLAY1", Left: 3840, Top: 0, Width: 3840, Height: 2160, DPI: 144},
}

// VirtualDesktop is the bounding rect over all monitors.
func VirtualDesktop(ms []Monitor) (left, top, right, bottom int) {
	left, top = ms[0].Left, ms[0].Top
	right, bottom = ms[0].Left+ms[0].Width, ms[0].Top+ms[0].Height
	for _, m := range ms[1:] {
		if m.Left < left {
			left = m.Left
		}
		if m.Top < top {
			top = m.Top
		}
		if m.Left+m.Width > right {
			right = m.Left + m.Width
		}
		if m.Top+m.Height > bottom {
			bottom = m.Top + m.Height
		}
	}
	return
}

// ToNormalized mirrors win32.ToVirtualDesktopNormalized (SendInput
// MOUSEEVENTF_ABSOLUTE|VIRTUALDESK space 0..65535) so the conversion
// is testable off Windows. Keep in sync with internal/win32/dpi.go.
func ToNormalized(x, y int, ms []Monitor) (int32, int32) {
	l, t, r, b := VirtualDesktop(ms)
	vw, vh := r-l, b-t
	if x < l {
		x = l
	} else if x >= r {
		x = r - 1
	}
	if y < t {
		y = t
	} else if y >= b {
		y = b - 1
	}
	nx := int32(math.Round(float64(x-l) * 65535.0 / float64(vw-1)))
	ny := int32(math.Round(float64(y-t) * 65535.0 / float64(vh-1)))
	return nx, ny
}

// FromNormalized inverts ToNormalized (within rounding).
func FromNormalized(nx, ny int32, ms []Monitor) (int, int) {
	l, t, r, b := VirtualDesktop(ms)
	x := l + int(math.Round(float64(nx)*float64(r-l-1)/65535.0))
	y := t + int(math.Round(float64(ny)*float64(b-t-1)/65535.0))
	return x, y
}

// MonitorAt returns the monitor containing a physical point.
func MonitorAt(ms []Monitor, x, y int) (Monitor, bool) {
	for _, m := range ms {
		if m.Contains(x, y) {
			return m, true
		}
	}
	return Monitor{}, false
}

// Element is one node of a simulated UIA tree.
type Element struct {
	Name     string
	Type     string // Button, Edit, MenuItem, TabItem, ListItem, Text...
	Children []*Element
}

// Find returns the first element whose name contains substr (folded).
func (e *Element) Find(substr string) *Element {
	if e == nil {
		return nil
	}
	if strings.Contains(strings.ToLower(e.Name), strings.ToLower(substr)) {
		return e
	}
	for _, c := range e.Children {
		if hit := c.Find(substr); hit != nil {
			return hit
		}
	}
	return nil
}

// Result is one scenario outcome.
type Result struct {
	ID     string
	Name   string
	Layer  string // "simulated" or "real-window"
	Pass   bool
	Detail string
}

// knownApps mimics win32.MatchKnownApp for the work context.
func knownApps(q string) (string, bool) {
	apps := map[string]string{
		"excel": "excel", "outlook": "outlook", "chrome": "chrome",
		"edge": "edge", "notepad": "notepad", "editor": "notepad",
		"explorer": "explorer", "terminal": "terminal",
		// Deliberately no web apps here: the router itself must
		// keep WhatsApp/Notion/Shopify/HubSpot/Google Ads in-app.
	}
	for k, v := range apps {
		if strings.Contains(strings.ToLower(q), k) {
			return v, true
		}
	}
	return "", false
}

func newStore() *conversation.Store {
	s, _ := conversation.New(conversation.Options{Enabled: true})
	return s
}

func check(id, name string, ok bool, detail string) Result {
	return Result{ID: id, Name: name, Layer: "simulated", Pass: ok, Detail: detail}
}

// RunSimulated executes all simulated scenarios and returns results.
// Every scenario asserts behaviour of the real router/decision/
// conversation/planner code; only the UIA trees and windows are fake.
func RunSimulated() []Result {
	var out []Result
	out = append(out, scenarioCloseClarify()...)
	out = append(out, scenarioRepeat()...)
	out = append(out, scenarioInAppSearch()...)
	out = append(out, scenarioStale()...)
	out = append(out, scenarioMenuChain()...)
	out = append(out, scenarioFormNoSend()...)
	out = append(out, scenarioTabSwitch()...)
	out = append(out, scenarioExplorerFile()...)
	out = append(out, scenarioNotepadUndo()...)
	out = append(out, scenarioAmbiguousAbort()...)
	out = append(out, scenarioWorkApps()...)
	out = append(out, scenarioMonitors()...)
	out = append(out, scenarioDenebolaLive()...)
	out = append(out, scenarioPropertySearchContainerFocus()...)
	out = append(out, scenarioCodexPR6()...)
	out = append(out, scenarioVoicePathM1()...)
	out = append(out, scenarioCatalogNight()...)
	out = append(out, scenarioCatalogNight2()...)
	out = append(out, scenarioCatalogNight3()...)
	return out
}

// App schließen mit Rückfrage (Excel/Outlook-Muster), Antwort
// verbindet sich mit der Absicht, Confirm-Gate bleibt scharf.
func scenarioCloseClarify() []Result {
	s := newStore()
	s.Record(conversation.Turn{Utterance: "öffne Excel", App: "excel", Target: "Excel"})
	s.Record(conversation.Turn{Utterance: "öffne Outlook", App: "outlook", Target: "Outlook"})
	res := s.ResolveReference("schließ das", "private", 0)
	j := decision.Judge(decision.Signals{Resolution: res})
	r1 := check("close-clarify", "Schließen mit Rückfrage statt Raten",
		res.Kind == conversation.ResolutionAmbiguous && j.Verdict == decision.Clarify,
		fmt.Sprintf("kind=%v verdict=%s frage=%q", res.Kind, j.Verdict, j.Question))

	s.SetPending(conversation.PendingClarification{
		Utterance: "schließ das", Question: res.Question, Candidates: res.Candidates,
	})
	ans := s.AnswerPending("Excel", "private")
	dec := decision.ClarifiedDecision(ans)
	j2 := decision.Judge(decision.FromDecision(dec))
	r2 := check("close-answer", "Antwort „Excel“ wird „schließ Excel“ + Confirm",
		ans.Kind == conversation.AnswerResolved && dec.Destructive && j2.Verdict == decision.Confirm,
		fmt.Sprintf("answer=%v resolved=%q verdict=%s", ans.Kind, ans.ResolvedUtterance, j2.Verdict))
	return []Result{r1, r2}
}

func scenarioRepeat() []Result {
	s := newStore()
	s.Record(conversation.Turn{Utterance: "such in WhatsApp nach Nike", App: "whatsapp", Query: "Nike"})
	res := s.ResolveReference("nochmal", "private", 0)
	dec, ok := decision.RepeatDecision(res)
	return []Result{check("repeat", "„nochmal“ ohne Modellaufruf",
		ok && dec.Kind == router.ActionInAppSearch && dec.SearchQuery == "Nike",
		fmt.Sprintf("ok=%v kind=%s query=%q", ok, dec.Kind, dec.SearchQuery))}
}

func scenarioInAppSearch() []Result {
	// Simulated WhatsApp Web tree: search box must be found, and the
	// router must keep the search inside the app (no google.de).
	tree := &Element{Name: "WhatsApp Web", Type: "Window", Children: []*Element{
		{Name: "Suche oder neuen Chat starten", Type: "Edit"},
		{Name: "Nike", Type: "ListItem"},
	}}
	dec := router.RouteGerman("such in WhatsApp nach Nike", knownApps)
	ok := tree.Find("Suche") != nil &&
		(dec.Kind == router.ActionInAppSearch || dec.Kind == router.ActionNeedsPlan) &&
		!strings.Contains(dec.URL, "google")
	return []Result{check("inapp-search", "Suche bleibt in der Browser-App",
		ok, fmt.Sprintf("kind=%s app=%s query=%q url=%q", dec.Kind, dec.AppName, dec.SearchQuery, dec.URL))}
}

func scenarioStale() []Result {
	j := decision.Judge(decision.Signals{WindowChanged: true})
	j2 := decision.Judge(decision.Signals{SnapshotAge: 30 * time.Second, SnapshotMaxAge: 20 * time.Second})
	j3 := decision.Judge(decision.Signals{TargetName: "Senden", TargetGone: true})
	return []Result{
		check("stale-window", "Fensterwechsel während Planung → abort_stale",
			j.Verdict == decision.AbortStale, j.Reason+" "+j.Message),
		check("stale-age", "Alter Snapshot → abort_stale",
			j2.Verdict == decision.AbortStale, j2.Reason),
		check("stale-target", "Ziel verschwunden → abort_stale",
			j3.Verdict == decision.AbortStale, j3.Reason+" "+j3.Message),
	}
}

func scenarioMenuChain() []Result {
	// Menu -> entry is two clicks; the second click_id in one plan
	// must be rejected, click+reobserve is the legal form.
	_, errBad := planner.ParseAndValidatePlan(
		`[{"op":"click_id","id":3},{"op":"click_id","id":7}]`)
	steps, errGood := planner.ParseAndValidatePlan(
		`[{"op":"click_id","id":3},{"op":"reobserve"}]`)
	return []Result{
		check("menu-chain-bad", "Menü→Eintrag ohne Reobserve abgelehnt",
			errBad != nil, fmt.Sprint(errBad)),
		check("menu-chain-good", "Menü→Reobserve→Eintrag erlaubt",
			errGood == nil && len(steps) == 2, fmt.Sprintf("steps=%d err=%v", len(steps), errGood)),
	}
}

func scenarioFormNoSend() []Result {
	tree := &Element{Name: "Kontaktformular", Type: "Window", Children: []*Element{
		{Name: "Name", Type: "Edit"}, {Name: "E-Mail", Type: "Edit"},
		{Name: "Nachricht", Type: "Edit"}, {Name: "Absenden", Type: "Button"},
	}}
	fill := decision.Judge(decision.Signals{RiskyLabel: "Name"})
	send := decision.Judge(decision.Signals{RiskyLabel: tree.Find("Absenden").Name})
	return []Result{
		check("form-fill", "Formular ausfüllen ohne Gate",
			fill.Verdict == decision.Proceed, fill.Reason),
		check("form-send", "Absenden nur mit Bestätigung",
			send.Verdict == decision.Confirm, send.Reason),
	}
}

func scenarioTabSwitch() []Result {
	dec := router.RouteGerman("nächster Tab", knownApps)
	dec2 := router.RouteGerman("neuer Tab", knownApps)
	return []Result{
		check("tab-next", "Tab wechseln per Hotkey",
			dec.Kind == router.ActionHotkey, fmt.Sprintf("kind=%s keys=%v", dec.Kind, dec.Keys)),
		check("tab-new", "Neuer Tab per Hotkey",
			dec2.Kind == router.ActionHotkey, fmt.Sprintf("kind=%s keys=%v", dec2.Kind, dec2.Keys)),
	}
}

func scenarioExplorerFile() []Result {
	tree := &Element{Name: "sturzflug-test", Type: "Window", Children: []*Element{
		{Name: "bericht-test.txt", Type: "ListItem"},
		{Name: "tabelle-test.xlsx", Type: "ListItem"},
	}}
	dec := router.RouteGerman("öffne den Explorer", knownApps)
	return []Result{check("explorer-file", "Explorer öffnen, Testdatei im Baum",
		dec.Kind == router.ActionOpenApp && tree.Find("bericht-test") != nil,
		fmt.Sprintf("kind=%s app=%s", dec.Kind, dec.AppName))}
}

func scenarioNotepadUndo() []Result {
	dec := router.RouteGerman("schreib Hallo Klaus, Test läuft", knownApps)
	undo := router.RouteGerman("rückgängig", knownApps)
	return []Result{
		check("notepad-type", "Text in Notepad tippen (Router)",
			dec.Kind == router.ActionTypeText && strings.Contains(dec.Text, "Hallo"),
			fmt.Sprintf("kind=%s text=%q", dec.Kind, dec.Text)),
		check("notepad-undo", "Rückgängig als eigene Aktion",
			undo.Kind == router.ActionUndo, fmt.Sprintf("kind=%s", undo.Kind)),
	}
}

func scenarioAmbiguousAbort() []Result {
	s := newStore()
	s.SetPending(conversation.PendingClarification{
		Utterance: "schließ das", Question: "Meinst du Excel oder Outlook?",
		Candidates: []conversation.Candidate{{Name: "Excel", App: "excel"}, {Name: "Outlook", App: "outlook"}},
	})
	ans := s.AnswerPending("keins davon", "private")
	_, still := s.Pending("private")
	return []Result{check("ambiguous-abort", "„keins davon“ bricht sauber ab",
		ans.Kind == conversation.AnswerCancelled && !still,
		fmt.Sprintf("answer=%v pending=%v", ans.Kind, still))}
}

// Work apps as simulated trees only: no logins, no real accounts.
func scenarioWorkApps() []Result {
	apps := []struct{ id, utterance, treeRoot, find string }{
		{"work-ads", "such in Google Ads nach Kampagnen", "Google Ads", "Kampagnen"},
		{"work-hubspot", "such in HubSpot nach Kontakten", "HubSpot", "Kontakte"},
		{"work-shopify", "such in Shopify nach Bestellungen", "Shopify", "Bestellungen"},
		{"work-notion", "such in Notion nach Protokoll", "Notion", "Protokoll"},
	}
	var out []Result
	for _, a := range apps {
		tree := &Element{Name: a.treeRoot, Type: "Window", Children: []*Element{
			{Name: "Suche", Type: "Edit"}, {Name: a.find, Type: "ListItem"},
		}}
		dec := router.RouteGerman(a.utterance, knownApps)
		ok := tree.Find(a.find) != nil && dec.Kind != router.ActionOpenURL
		out = append(out, check(a.id, "Arbeits-App simuliert: "+a.treeRoot, ok,
			fmt.Sprintf("kind=%s app=%s query=%q", dec.Kind, dec.AppName, dec.SearchQuery)))
	}
	// Destructive work action must confirm, never proceed silently.
	j := decision.Judge(decision.Signals{RiskyLabel: "Kampagne löschen"})
	out = append(out, check("work-delete", "Kampagne löschen nur mit Bestätigung",
		j.Verdict == decision.Confirm, j.Reason))
	return out
}

// Multi-monitor: measured layout, mixed DPI, negative coordinates,
// click chains across monitor borders.
func scenarioMonitors() []Result {
	ms := StrategiertMonitors
	l, t, r, b := VirtualDesktop(ms)
	r1 := check("mon-layout", "Layout 2×4K@150% + FHD@100% links",
		l == -1920 && t == 0 && r == 7680 && b == 2160,
		fmt.Sprintf("vdesk %d,%d-%d,%d", l, t, r, b))

	// Logical centre of primary 4K (1280,720 logical) is physical
	// (1920,1080); the same logical point on FHD stays (1280,720)
	// offset by -1920. Confusing the two misses by 640px.
	px, py := ms[1].LogicalToPhysical(1280, 720)
	fx, fy := ms[0].LogicalToPhysical(960, 540)
	r2 := check("mon-dpi", "DPI-Umrechnung 150% vs 100%",
		px == 1920 && py == 1080 && fx == -960 && fy == 540,
		fmt.Sprintf("4k=(%d,%d) fhd=(%d,%d)", px, py, fx, fy))

	// Roundtrip physical -> normalized -> physical on every monitor,
	// including negative FHD coordinates and the far 4K edge.
	okRT, detail := true, ""
	for _, p := range [][2]int{{-960, 540}, {1920, 1080}, {5760, 1080}, {7679, 2159}, {-1919, 1}} {
		nx, ny := ToNormalized(p[0], p[1], ms)
		bx, by := FromNormalized(nx, ny, ms)
		if math.Abs(float64(bx-p[0])) > 1 || math.Abs(float64(by-p[1])) > 1 {
			okRT = false
			detail += fmt.Sprintf(" (%d,%d)->(%d,%d)", p[0], p[1], bx, by)
		}
	}
	r3 := check("mon-normalized", "SendInput-Normalisierung Roundtrip", okRT, detail)

	// Click chain across borders: FHD -> primary -> right 4K, each
	// step re-observed; monitor identity must follow the point.
	chain := [][2]int{{-960, 540}, {1920, 1080}, {5760, 1080}}
	want := []string{"DISPLAY3", "DISPLAY2", "DISPLAY1"}
	okChain := true
	for i, p := range chain {
		m, found := MonitorAt(ms, p[0], p[1])
		if !found || m.Name != want[i] {
			okChain = false
		}
	}
	r4 := check("mon-chain", "Klick-Kette über Monitorgrenzen", okChain,
		"FHD→Primär→4K rechts")

	// Window dragged across the 150%/100% border: its centre moves
	// from primary to FHD; a click planned on the old monitor must
	// be stale, not land on the wrong display.
	j := decision.Judge(decision.Signals{WindowChanged: true, TargetName: "Speichern"})
	r5 := check("mon-drag-stale", "Fenster über DPI-Grenze → abort_stale",
		j.Verdict == decision.AbortStale, j.Reason)
	return []Result{r1, r2, r3, r4, r5}
}

// Denebola field test 2026-12-18 (Gemini Live): GSC property-search
// loop, elevated installer clicks, Alt+F4 policy, Notepad foreground.
func scenarioDenebolaLive() []Result {
	ctx := planner.FormatScreenContext("chrome.exe — Search Console", "", nil, []planner.ScreenElement{
		{ID: 44, Kind: "Edit", Name: "Property suchen", CenterX: 384, CenterY: 362},
		{ID: 45, Kind: "Button", Name: "emotionaleffects.de", CenterX: 388, CenterY: 362},
	})
	r1 := check("gsc-near-targets", "Suchfeld vs. Toggle unterscheidbar + Warnung",
		strings.Contains(ctx, "EINGABEFELD") && strings.Contains(ctx, "ACHTUNG nahe Ziele"), ctx)

	g := liveguard.New()
	g.BeginUtterance("zeig mir die Leistung von Rückenwind Eltern")
	for i := 0; i < 2; i++ {
		g.RecordAfter(liveguard.Action{Tool: "click_id", Target: "emotionaleffects.de", X: 388, Y: 362, Changed: true, ChangedKnown: true})
	}
	j := g.CheckBefore(liveguard.Action{Tool: "click_id", Target: "landorya.world", X: 388, Y: 362})
	r2 := check("gsc-loop-stuck", "Dritter Toggle-Klick wird als Stuck verweigert",
		j.Verdict == liveguard.WarnStuck, j.Message)

	g2 := liveguard.New()
	g2.BeginUtterance("schließ die Installation ab")
	for i := 0; i < 2; i++ {
		g2.RecordAfter(liveguard.Action{Tool: "click_target", Target: "OK button in the Installer Language dialog", Changed: false, ChangedKnown: true})
	}
	j2 := g2.CheckBefore(liveguard.Action{Tool: "click_target", Target: "OK button in the installer language window"})
	r3 := check("installer-uipi", "Wirkungslose Installer-Klicks stoppen ehrlich",
		j2.Verdict == liveguard.WarnStuck && liveguard.ZeroElementsWarning(0, true) != "", j2.Message)

	p1 := liveguard.JudgeHotkey([]string{"alt", "f4"}, "Schließ beides, Luno.")
	p2 := liveguard.JudgeHotkey([]string{"alt", "f4"}, "öffne Excel")
	r4 := check("alt-f4-policy", "Alt+F4 nur bei ausdrücklichem Schließen",
		p1.Allowed && !p2.Allowed && p2.ConfirmRequired, p2.Message)

	r5 := check("open-app-verify", "Notepad-Vordergrund wird verifiziert",
		liveguard.AppForegroundMatch("notepad", "notepad.exe", "Unbenannt – Editor") &&
			!liveguard.AppForegroundMatch("notepad", "chrome.exe", "Search Console"), "")

	cands := liveguard.CandidatesFor("Rückenwind Eltern", []string{"rueckenwind-eltern.de", "landorya.world"}, 8)
	r6 := check("type-candidates", "Ergebnis-Kandidaten nach Tippen im Tool-Ergebnis",
		len(cands) == 1 && cands[0] == "rueckenwind-eltern.de", fmt.Sprintf("%v", cands))
	return []Result{r1, r2, r3, r4, r5, r6}
}

// Second Denebola run: GSC property menu open, caret in the search
// field, focused UIA element reports a container/button role. The
// PR #5 refusal made the model invent a Windows blockade. Chain:
// toggle click -> menu open -> container focus -> type "emotional"
// -> candidate click. Typing must be attempted and verified.
func scenarioPropertySearchContainerFocus() []Result {
	// Simulated menu-open tree: Edit search field + property entries.
	tree := &Element{Name: "Search Console", Type: "Window", Children: []*Element{
		{Name: "Property suchen", Type: "Edit"},
		{Name: "rückenwindeltern.de", Type: "Button"},
		{Name: "emotionaleffects.de", Type: "ListItem"},
		{Name: "landorya.world", Type: "ListItem"},
	}}
	hasEditable := tree.Find("Property suchen") != nil
	j := liveguard.JudgeTypeText(liveguard.TypeSignals{
		FocusFound: true, FocusControlType: 50000, FocusName: "rückenwindeltern.de",
		SnapshotKnown: true, SnapshotHasEditable: hasEditable,
		Utterance: "Ändere mal die Property zu emotional effects.",
	})
	r1 := check("gsc-container-focus-types", "Container-Fokus + Suchfeld: Tasten senden statt verweigern",
		j.Allowed && j.VerifyAfter, j.Reason+" "+j.Message)

	cands := liveguard.CandidatesFor("emotional", []string{"emotionaleffects.de", "landorya.world", "rückenwindeltern.de"}, 8)
	visible := liveguard.TextVisibleIn("emotional", []string{"emotionaleffects.de"})
	r2 := check("gsc-type-candidate", "Tippen „emotional“ → Kandidat emotionaleffects.de klickbar",
		len(cands) == 1 && cands[0] == "emotionaleffects.de" && visible,
		fmt.Sprintf("cands=%v visible=%v", cands, visible))

	jPw := liveguard.JudgeTypeText(liveguard.TypeSignals{
		FocusFound: true, FocusControlType: 50004, FocusIsPassword: true,
		SnapshotKnown: true, SnapshotHasEditable: true, Utterance: "tippe emotional",
	})
	r3 := check("gsc-password-still-blocked", "Passwortfeld bleibt harter Stopp",
		!jPw.Allowed && jPw.Reason == "password_focus", jPw.Message)

	enterOK, enterNote := liveguard.JudgePressEnter(true, "Schreib: Ich kann hier tippen.")
	r4 := check("type-not-send", "Tippen in Chatbox ist kein Abschicken",
		!enterOK && strings.Contains(enterNote, "NICHT abgeschickt"), enterNote)

	r5 := check("popup-close-focus", "Popup-Schließen wird als Fokusverlust erkannt",
		liveguard.IsPopupCloseTarget("Schließen") && !liveguard.IsPopupCloseTarget("Property suchen"), "")
	return []Result{r1, r2, r3, r4, r5}
}

// Codex review PR6 acceptance: dependent chain, intent on all
// paths, honest status, loop-guard identity, focus poll latency.
func scenarioCodexPR6() []Result {
	var out []Result
	// window-change / bad-id / old-snapshot / id-shift
	seq := liveguard.NewSequence("t1")
	seq.RecordResult("click_id", false, "abort_stale", false)
	out = append(out, check("codex-window-change", "Fensterwechsel: abhängiges Tippen übersprungen",
		seq.SkipReason("type_text") != "" && seq.SkipReason("observe_screen") == "", ""))
	seq2 := liveguard.NewSequence("t1")
	seq2.RecordResult("click_id", true, "", true)
	out = append(out, check("codex-id-shift", "Alte ID nie gegen neue Tabelle",
		seq2.SkipReason("click_id") != "" && seq2.SkipReason("type_text") == "", ""))
	// intent table
	ok := !liveguard.JudgeEffect(liveguard.EffectSend, "Schreib Hallo, aber sende es noch nicht").Allowed &&
		!liveguard.JudgeClickTarget("Absenden", "Füll das Formular aus, aber bitte nicht absenden").Allowed &&
		!liveguard.JudgeHotkey([]string{"enter"}, "Schreib Hallo ohne Enter").Allowed &&
		!liveguard.JudgeHotkey([]string{"alt", "f4"}, "Bitte das Fenster nicht schließen").Allowed &&
		!liveguard.JudgeClickTarget("Löschen", "Lösch das bitte nicht").Allowed
	if enterOK, _ := liveguard.JudgePressEnter(true, "Wir treffen uns im Center"); enterOK {
		ok = false
	}
	out = append(out, check("codex-intent-all-paths", "Verneinung gilt für alle Eingabewege, Center kein Enter", ok, ""))
	// honest status
	st := liveguard.TypeStatus{Requested: true, KeysHandedOver: true, EnterPressed: true, Failed: "Enter fehlgeschlagen"}
	out = append(out, check("codex-honest-status", "Fehlgeschlagener Enter ist nicht gesendet, Teilwort kein Beweis",
		!st.Sent() && !liveguard.ArrivedInFieldProof("Projekt Nord", []string{"Projektarchiv"}, []string{"Projektarchiv"}), st.Message()))
	// loop guard identity + foreground process-first
	g := liveguard.New()
	g.BeginTask("task-1", "Property ändern")
	toggle := liveguard.Action{Tool: "click_id", Target: "rückenwindeltern.de", Role: "Button", ElementID: "toggle", Window: "chrome", TaskID: "task-1", X: 388, Y: 362, Changed: true, ChangedKnown: true}
	g.RecordAfter(toggle)
	g.RecordAfter(toggle)
	field := liveguard.Action{Tool: "click_id", Target: "Property suchen", Role: "Edit", ElementID: "search", Window: "chrome", TaskID: "task-1", X: 384, Y: 362}
	out = append(out, check("codex-loop-identity", "Toggle blockiert Suchfeld nicht, Chrome-Tab ist nicht Excel",
		g.CheckBefore(toggle).Verdict == liveguard.WarnStuck &&
			g.CheckBefore(field).Verdict != liveguard.WarnStuck &&
			!liveguard.AppForegroundMatch("excel", "chrome.exe", "Excel-Vorlagen"), ""))
	// simulated latency: focus after 40 ms. Old chain waited
	// 180+110 ms before typing; poll proceeds at focus confirmation.
	elapsed := time.Duration(0)
	poll := liveguard.PollUntil(func() (bool, bool) {
		return elapsed >= 40*time.Millisecond, false
	}, 10*time.Millisecond, 245*time.Millisecond, func(d time.Duration) { elapsed += d })
	oldToType := 291 * time.Millisecond // Codex median PR6
	newToType := poll.Elapsed + time.Millisecond
	out = append(out, check("codex-focus-poll-latency", "Fokus-Poll: Klick bis Texteingabe simuliert deutlich unter 291 ms",
		poll.Ready && newToType < oldToType/2,
		fmt.Sprintf("alt=%dms neu=%dms checks=%d", oldToType.Milliseconds(), newToType.Milliseconds(), poll.Checks)))
	// safety stops of the poll
	stopElapsed := time.Duration(0)
	stop := liveguard.PollUntil(func() (bool, bool) { return false, true },
		10*time.Millisecond, 245*time.Millisecond, func(d time.Duration) { stopElapsed += d })
	out = append(out, check("codex-focus-poll-stop", "Fensterwechsel/Mehrdeutigkeit: Poll stoppt vor Texteingabe",
		stop.Stopped && !stop.Ready, ""))
	return out
}

// M1 lokaler Sprachpfad: Pause-Befehl, STT-Umschaltung ist Config-
// Sache (config-Tests), hier zählen Kette, Gate-Zonen und Korrektur.
func scenarioVoicePathM1() []Result {
	var out []Result

	// Pause: Befehl wird erkannt, Diktat mit „Pause“ nicht gekapert.
	out = append(out, check("m1-pause-command", "„Luno Pause“ wird als Pause-Befehl erkannt",
		voicepath.IsPauseCommand("Luno Pause", "luno"), ""))
	out = append(out, check("m1-pause-dictation-safe", "Diktat mit dem Wort Pause wird nicht gekapert",
		!voicepath.IsPauseCommand("Schreib das Wort Pause auf", "luno"), ""))

	// Pause-Zustand: an → nichts läuft, Resume nur als Zustandswechsel.
	p := &voicepath.PauseState{}
	p.Pause(true)
	pausedOK := p.Paused()
	p.Resume()
	out = append(out, check("m1-pause-state", "Pause-Zustand an/aus sauber umschaltbar",
		pausedOK && !p.Paused(), ""))

	// Gate-Zonen aus den Messwerten: Klaus sicher, fremd sicher,
	// dazwischen Mark. Riskant+Mark → Confirm, harmlos+Mark → frei.
	th := speakergate.Thresholds{Pass: 0.35, Drop: 0.15}
	zonesOK := speakergate.ZoneFor(0.48, th) == speakergate.ZonePass &&
		speakergate.ZoneFor(0.25, th) == speakergate.ZoneMark &&
		speakergate.ZoneFor(0.03, th) == speakergate.ZoneDrop
	out = append(out, check("m1-gate-zones", "Sprecher-Gate: drei Zonen an Messwerten",
		zonesOK, ""))
	mark := speakergate.Assessment{Zone: speakergate.ZoneMark, Enrolled: true}
	jRisky := decision.Judge(decision.Signals{Destructive: true, SpeakerUncertain: speakergate.NeedsConfirmation(mark, true)})
	jCalm := decision.Judge(decision.Signals{SpeakerUncertain: speakergate.NeedsConfirmation(mark, false)})
	out = append(out, check("m1-gate-decision", "Gate-Mark: riskant nur mit Bestätigung, harmlos frei",
		jRisky.Verdict == decision.Confirm && jRisky.Reason == "speaker_uncertain_risky" && jCalm.Verdict == decision.Proceed,
		fmt.Sprintf("risky=%s/%s harmlos=%s", jRisky.Verdict, jRisky.Reason, jCalm.Verdict)))

	// Fuzzy-Korrektur: gesprochener Eigenname wird repariert,
	// normale Sprache bleibt unangetastet.
	c := namefix.New(nil)
	fixed, changes := c.Correct("Öffne Notam Sain und dann Chrome")
	plain, plainChanges := c.Correct("Öffne bitte das Fenster")
	out = append(out, check("m1-namefix", "Eigennamen-Korrektur repariert, Alltagssprache unberührt",
		fixed == "Öffne notamsign und dann Chrome" && len(changes) == 1 &&
			plain == "Öffne bitte das Fenster" && len(plainChanges) == 0,
		fmt.Sprintf("fixed=%q changes=%d", fixed, len(changes))))
	return out
}
