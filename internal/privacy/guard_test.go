package privacy

import "testing"

func TestPrivacyGuardBlocksSensitiveWindows(t *testing.T) {
	cases := []struct {
		name  string
		win   WindowInfo
		block bool
	}{
		{"normal browser", WindowInfo{ProcessName: "chrome.exe", Title: "Heise Online"}, false},
		{"antigravity", WindowInfo{ProcessName: "antigravity.exe", Title: "Antigravity"}, false},
		{"1password process", WindowInfo{ProcessName: "1Password.exe", Title: "Vault"}, true},
		{"keepassxc process", WindowInfo{ProcessName: "KeePassXC.exe", Title: "DB"}, true},
		{"credential ui", WindowInfo{ProcessName: "CredentialUIBroker.exe", Title: "Windows-Sicherheit"}, true},
		{"incognito title", WindowInfo{ProcessName: "chrome.exe", Title: "Neuer Tab - Inkognito"}, true},
		{"password edit field", WindowInfo{ProcessName: "app.exe", Title: "Login", HasPasswordFields: true}, true},
	}
	for _, tc := range cases {
		v := Check(true, tc.win)
		if v.Blocked != tc.block {
			t.Errorf("%s: got blocked=%v, want %v (reason=%q)", tc.name, v.Blocked, tc.block, v.Reason)
		}
	}
	// Guard disabled -> always allow.
	if Check(false, WindowInfo{ProcessName: "1Password.exe", HasPasswordFields: true}).Blocked {
		t.Fatal("guard should not block when disabled")
	}
}
