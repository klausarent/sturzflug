//go:build windows

package win32

import (
	"fmt"
	"net/url"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	swRestore           = 9
	asfwAny             = ^uintptr(0)
	processQueryLimited = 0x1000
)

var (
	modShell32 = windows.NewLazySystemDLL("shell32.dll")

	procEnumWindows              = modUser32.NewProc("EnumWindows")
	procIsWindowVisible          = modUser32.NewProc("IsWindowVisible")
	procIsIconic                 = modUser32.NewProc("IsIconic")
	procGetWindowTextW           = modUser32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW     = modUser32.NewProc("GetWindowTextLengthW")
	procGetWindowThreadProcessId = modUser32.NewProc("GetWindowThreadProcessId")
	procGetForegroundWindow      = modUser32.NewProc("GetForegroundWindow")
	procSetForegroundWindow      = modUser32.NewProc("SetForegroundWindow")
	procBringWindowToTop         = modUser32.NewProc("BringWindowToTop")
	procShowWindow               = modUser32.NewProc("ShowWindow")
	procAttachThreadInput        = modUser32.NewProc("AttachThreadInput")
	procAllowSetForegroundWindow = modUser32.NewProc("AllowSetForegroundWindow")
	procShellExecuteW            = modShell32.NewProc("ShellExecuteW")
)

type appSpec struct {
	aliases   []string
	procNames []string
	titleHint string
	launchCmd []string
}

var knownApps = []appSpec{
	{
		aliases:   []string{"chrome", "google chrome", "browser", "krome"},
		procNames: []string{"chrome.exe"},
		titleHint: "chrome",
		launchCmd: []string{"cmd", "/c", "start", "", "chrome"},
	},
	{
		aliases:   []string{"edge", "microsoft edge"},
		procNames: []string{"msedge.exe"},
		titleHint: "edge",
		launchCmd: []string{"cmd", "/c", "start", "", "msedge"},
	},
	{
		aliases:   []string{"firefox"},
		procNames: []string{"firefox.exe"},
		titleHint: "firefox",
		launchCmd: []string{"cmd", "/c", "start", "", "firefox"},
	},
	{
		aliases:   []string{"outlook", "mail", "e-mail", "email"},
		procNames: []string{"olk.exe", "outlook.exe"},
		titleHint: "outlook",
		launchCmd: []string{"cmd", "/c", "start", "", "olk:"},
	},
	{
		aliases:   []string{"explorer", "datei-explorer", "dateien", "ordner"},
		procNames: []string{"explorer.exe"},
		titleHint: "explorer",
		launchCmd: []string{"explorer.exe"},
	},
	{
		aliases:   []string{"terminal", "powershell", "konsole", "eingabeaufforderung", "cmd"},
		procNames: []string{"windowsterminal.exe", "pwsh.exe", "cmd.exe"},
		titleHint: "terminal",
		launchCmd: []string{"cmd", "/c", "start", "", "wt.exe"},
	},
	{
		aliases:   []string{"antigravity", "anti gravity"},
		procNames: []string{"antigravity.exe"},
		titleHint: "antigravity",
		launchCmd: []string{"cmd", "/c", "start", "", "antigravity"},
	},
	{
		aliases:   []string{"vs code", "vscode", "visual studio code", "code"},
		procNames: []string{"code.exe"},
		titleHint: "visual studio code",
		launchCmd: []string{"cmd", "/c", "start", "", "code"},
	},
	{
		aliases:   []string{"editor", "notepad", "notizblock"},
		procNames: []string{"notepad.exe"},
		titleHint: "editor",
		launchCmd: []string{"notepad.exe"},
	},
	{
		aliases:   []string{"rechner", "taschenrechner", "calculator"},
		procNames: []string{"calculatorapp.exe", "calc.exe"},
		titleHint: "rechner",
		launchCmd: []string{"calc.exe"},
	},
	{
		aliases:   []string{"einstellungen", "settings", "systemeinstellungen"},
		procNames: []string{"systemsettings.exe"},
		titleHint: "einstellungen",
		launchCmd: []string{"cmd", "/c", "start", "", "ms-settings:"},
	},
	{
		aliases:   []string{"word"},
		procNames: []string{"winword.exe"},
		titleHint: "word",
		launchCmd: []string{"cmd", "/c", "start", "", "winword"},
	},
	{
		aliases:   []string{"excel"},
		procNames: []string{"excel.exe"},
		titleHint: "excel",
		launchCmd: []string{"cmd", "/c", "start", "", "excel"},
	},
	{
		aliases:   []string{"teams", "microsoft teams"},
		procNames: []string{"ms-teams.exe", "teams.exe"},
		titleHint: "teams",
		launchCmd: []string{"cmd", "/c", "start", "", "msteams:"},
	},
	{
		aliases:   []string{"spotify", "musik"},
		procNames: []string{"spotify.exe"},
		titleHint: "spotify",
		launchCmd: []string{"cmd", "/c", "start", "", "spotify:"},
	},
}

// MatchKnownApp returns the canonical app alias if query refers to a known Windows app.
func MatchKnownApp(query string) (string, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	q = strings.Trim(q, ".!?,;:\"'")
	for _, spec := range knownApps {
		for _, a := range spec.aliases {
			if q == a {
				return spec.aliases[0], true
			}
		}
	}
	return "", false
}

// AppProcesses returns the known process names for an app alias
// (e.g. "excel" -> ["excel.exe"]), or nil if the app is unknown.
// Used by the deterministic goal check: after open_app, the
// foreground process must be one of these.
func AppProcesses(appName string) []string {
	q := strings.ToLower(strings.TrimSpace(appName))
	for _, spec := range knownApps {
		for _, a := range spec.aliases {
			if q == a {
				out := make([]string, len(spec.procNames))
				copy(out, spec.procNames)
				return out
			}
		}
	}
	return nil
}

// OpenOrFocusApp brings an existing window of appName to the foreground or launches it.
func OpenOrFocusApp(appName string) (string, error) {
	q := strings.ToLower(strings.TrimSpace(appName))
	var target *appSpec
	for i := range knownApps {
		for _, a := range knownApps[i].aliases {
			if q == a {
				target = &knownApps[i]
				break
			}
		}
		if target != nil {
			break
		}
	}

	// First try to focus an existing top-level window.
	wins := listVisibleTopWindows()
	for _, w := range wins {
		procLower := strings.ToLower(w.ProcessName)
		titleLower := strings.ToLower(w.Title)
		if target != nil {
			matched := false
			for _, pn := range target.procNames {
				if procLower == pn {
					// Avoid matching desktop shell Program Manager for explorer.exe
					if pn == "explorer.exe" && (titleLower == "" || titleLower == "program manager") {
						continue
					}
					matched = true
					break
				}
			}
			if matched {
				focusWindow(w.HWND)
				return fmt.Sprintf("Fokussiert: %s (%s)", target.aliases[0], w.Title), nil
			}
		} else if q != "" && (strings.Contains(titleLower, q) || strings.Contains(procLower, q)) {
			focusWindow(w.HWND)
			return fmt.Sprintf("Fokussiert: %s", w.Title), nil
		}
	}

	// Not running yet -> launch known app.
	if target != nil && len(target.launchCmd) > 0 {
		cmd := exec.Command(target.launchCmd[0], target.launchCmd[1:]...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err := cmd.Start(); err != nil {
			return "", fmt.Errorf("Start von %s fehlgeschlagen: %w", target.aliases[0], err)
		}
		return fmt.Sprintf("Gestartet: %s", target.aliases[0]), nil
	}
	return "", fmt.Errorf("App %q nicht gefunden", appName)
}

// OpenSafeURL validates that rawURL is strictly http:// or https:// and opens it in the default browser.
func OpenSafeURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("ungültige URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return fmt.Errorf("nur http/https-URLs erlaubt: %q", rawURL)
	}
	verb, _ := windows.UTF16PtrFromString("open")
	target, _ := windows.UTF16PtrFromString(u.String())
	r, _, err := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(target)), 0, 0, swRestore)
	if r <= 32 {
		return fmt.Errorf("ShellExecuteW(%s) fehlgeschlagen (code=%d): %w", u.String(), r, err)
	}
	return nil
}

// OpenChromeProfile startet Chrome mit --profile-directory (Katalog
// C-01): deterministischer Profilwechsel ohne UI-Klicks. args kommt
// aus chromeprofile.Plan; hier wird nur noch validiert, dass das
// erste Argument wirklich ein Profil-Verzeichnis ist und eine
// optionale URL http/https ist — kein beliebiger Chrome-Schalter
// darf über diesen Pfad laufen.
func OpenChromeProfile(args []string) error {
	if len(args) == 0 || len(args) > 2 || !strings.HasPrefix(args[0], "--profile-directory=") {
		return fmt.Errorf("ungültige Chrome-Profil-Argumente: %v", args)
	}
	dir := strings.TrimPrefix(args[0], "--profile-directory=")
	if dir == "" || strings.ContainsAny(dir, `\/:*?"<>|`) {
		return fmt.Errorf("ungültiges Profil-Verzeichnis: %q", dir)
	}
	if len(args) == 2 {
		u, err := url.Parse(strings.TrimSpace(args[1]))
		if err != nil || (strings.ToLower(u.Scheme) != "http" && strings.ToLower(u.Scheme) != "https") || u.Host == "" {
			return fmt.Errorf("nur http/https-URLs erlaubt: %q", args[1])
		}
	}
	cmd := exec.Command("cmd", append([]string{"/c", "start", "", "chrome"}, args...)...)
	return cmd.Start()
}

// TopWindowSummary describes a visible top-level desktop window for planner context.
type TopWindowSummary struct {
	HWND        uintptr
	ProcessName string
	Title       string
}

// OpenWindowSummaries returns visible top-level windows (excluding empty/shell desktop entries).
func OpenWindowSummaries() []TopWindowSummary {
	raw := listVisibleTopWindows()
	out := make([]TopWindowSummary, 0, len(raw))
	for _, w := range raw {
		t := strings.TrimSpace(w.Title)
		if t == "" || strings.EqualFold(t, "Program Manager") {
			continue
		}
		out = append(out, TopWindowSummary{
			HWND:        w.HWND,
			ProcessName: w.ProcessName,
			Title:       t,
		})
	}
	return out
}

type topWindowInfo struct {
	HWND        uintptr
	PID         uint32
	Title       string
	ProcessName string
}

var (
	enumTopMu   sync.Mutex
	enumTopList []topWindowInfo
	enumTopCB   = syscall.NewCallback(enumTopWindowsProc)
)

func enumTopWindowsProc(hwnd uintptr, _ uintptr) uintptr {
	vis, _, _ := procIsWindowVisible.Call(hwnd)
	if vis == 0 {
		return 1
	}
	title := windowText(hwnd)
	if title == "" {
		return 1
	}
	var pid uint32
	_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	enumTopList = append(enumTopList, topWindowInfo{
		HWND:        hwnd,
		PID:         pid,
		Title:       title,
		ProcessName: ProcessBaseName(pid),
	})
	return 1
}

func listVisibleTopWindows() []topWindowInfo {
	enumTopMu.Lock()
	defer enumTopMu.Unlock()
	enumTopList = enumTopList[:0]
	_, _, _ = procEnumWindows.Call(enumTopCB, 0)
	out := make([]topWindowInfo, len(enumTopList))
	copy(out, enumTopList)
	return out
}

func focusWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	iconic, _, _ := procIsIconic.Call(hwnd)
	if iconic != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
	}
	_, _, _ = procAllowSetForegroundWindow.Call(asfwAny)

	fg, _, _ := procGetForegroundWindow.Call()
	curTID, _, _ := procGetCurrentThreadID.Call()
	var fgPID uint32
	fgTID, _, _ := procGetWindowThreadProcessId.Call(fg, uintptr(unsafe.Pointer(&fgPID)))

	attached := false
	if fgTID != 0 && fgTID != curTID {
		r, _, _ := procAttachThreadInput.Call(curTID, fgTID, 1)
		attached = r != 0
	}
	// Tap Alt key release to satisfy Windows foreground lock heuristic.
	_ = sendKeyInputs([]winKeyInput{
		{kind: inputKeyboard, ki: keybdInput{wVk: 0x12, dwFlags: keyEventFKeyUp}},
	})
	_, _, _ = procBringWindowToTop.Call(hwnd)
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	if attached {
		_, _, _ = procAttachThreadInput.Call(curTID, fgTID, 0)
	}
}

func windowText(hwnd uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if n == 0 || n > 1024 {
		return ""
	}
	buf := make([]uint16, n+1)
	_, _, _ = procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return strings.TrimSpace(windows.UTF16ToString(buf))
}

// ProcessBaseName resolves the lowercase executable filename (e.g. "chrome.exe") for a PID.
func ProcessBaseName(pid uint32) string {
	if pid == 0 {
		return ""
	}
	h, err := windows.OpenProcess(processQueryLimited, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)

	buf := make([]uint16, 512)
	sz := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &sz); err != nil {
		return ""
	}
	full := windows.UTF16ToString(buf[:sz])
	return strings.ToLower(filepath.Base(full))
}
