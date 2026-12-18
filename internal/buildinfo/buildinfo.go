// Package buildinfo exposes the embedded revision so the running
// EXE can be identified at startup (Codex PR6: five EXEs with five
// revisions, none identifiable after the fact). Set via
// -ldflags "-X github.com/klausarent/sturzflug/internal/buildinfo.Commit=<sha>"
// or read from Go build info (vcs.revision) when built from a repo.
package buildinfo

import "runtime/debug"

// Commit may be set via ldflags at build time.
var Commit = ""

// Version is the product version.
var Version = "0.1.0"

// Revision returns the short commit, or "unbekannt (kein VCS-Stempel)".
func Revision() string {
	if Commit != "" {
		return short(Commit)
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" && s.Value != "" {
				rev := short(s.Value)
				for _, m := range bi.Settings {
					if m.Key == "vcs.modified" && m.Value == "true" {
						rev += "+dirty"
					}
				}
				return rev
			}
		}
	}
	return "unbekannt (kein VCS-Stempel)"
}

func short(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

// Banner is the startup identification line: version, commit, mode.
func Banner(mode string) string {
	return "Sturzflug v" + Version + " · Commit " + Revision() + " · Betriebsart " + mode
}
