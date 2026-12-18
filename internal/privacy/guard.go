package privacy

import (
	"fmt"
	"strings"
)

// WindowInfo is the platform-independent subset of foreground window metadata used by the guard.
type WindowInfo struct {
	ProcessName       string
	Title             string
	HasPasswordFields bool
}

// Verdict tells the engine whether a screenshot may be sent to a cloud grounder.
type Verdict struct {
	Blocked bool
	Reason  string
}

var blockedProcesses = []string{
	"1password.exe",
	"bitwarden.exe",
	"keepass.exe",
	"keepassxc.exe",
	"dashlane.exe",
	"enpass.exe",
	"lastpass.exe",
	"roboform.exe",
	"credentialuibroker.exe",
	"consent.exe",
	"lockapp.exe",
	"logonui.exe",
	"sechealthui.exe",
}

var blockedTitleTokens = []string{
	"1password",
	"bitwarden",
	"keepass",
	"windows-sicherheit",
	"windows security",
	"benutzerkontensteuerung",
	"user account control",
	"passwortmanager",
	"password manager",
	"inkognito",
	"inprivate",
	"privates fenster",
	"online-banking",
}

// Check enforces fail-closed screenshot blocking for password managers, OS auth prompts,
// private browsing windows, and Win32 ES_PASSWORD edit controls.
func Check(enabled bool, win WindowInfo) Verdict {
	if !enabled {
		return Verdict{}
	}
	if win.HasPasswordFields {
		return Verdict{
			Blocked: true,
			Reason:  "Passwortfeld (ES_PASSWORD) im aktiven Fenster erkannt — Screenshot-Upload pausiert",
		}
	}
	proc := strings.ToLower(strings.TrimSpace(win.ProcessName))
	for _, bp := range blockedProcesses {
		if proc == bp {
			return Verdict{
				Blocked: true,
				Reason:  fmt.Sprintf("Geschützte Anwendung aktiv (%s) — Screenshot-Upload pausiert", win.ProcessName),
			}
		}
	}
	title := strings.ToLower(strings.TrimSpace(win.Title))
	for _, tok := range blockedTitleTokens {
		if strings.Contains(title, tok) {
			return Verdict{
				Blocked: true,
				Reason:  fmt.Sprintf("Privates/geschütztes Fenster erkannt (%q) — Screenshot-Upload pausiert", tok),
			}
		}
	}
	return Verdict{}
}
