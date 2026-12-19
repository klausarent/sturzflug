//go:build windows

package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/klausarent/sturzflug/internal/config"
	"github.com/klausarent/sturzflug/internal/router"
	"github.com/klausarent/sturzflug/internal/stt"
	"github.com/klausarent/sturzflug/internal/win32"
)

type dialogCase struct {
	ID     string
	Events []string // '~' = interim, '+' = finalized segment, no prefix = SpeechFinal
	Want   string
}

// Complete 24-case dialog regression suite derived from real failures & Codex audit.
var dialogRegressionCases = []dialogCase{
	{"app", []string{"Luno, öffne Chrome"}, "app:chrome"},
	{"click", []string{"Luno, klick auf die Chatbox"}, "click:Chatbox"},
	{"wake", []string{"Luno", "öffne Outlook"}, "app:outlook"},
	{"speech", []string{"Luno, such mal nach Jeff Drive.", "Nee JEV drive", "Lieber auf YouTube"}, "search:google:jeff drive | search:google:JEV drive | search:youtube:JEV drive"},
	{"ignore", []string{"Luno, Esmecron"}, ""},
	{"prefix_app", []string{"~Luno, öffne Google", "Luno, öffne Google Chrome"}, "app:chrome"},
	{"prefix_site", []string{"~Luno, öffne Google", "Luno, öffne Google Maps"}, "url:https://maps.google.de"},
	{"prefix_click", []string{"~Luno, klick auf", "~Luno, klick auf die", "Luno, klick auf die Chatbox"}, "click:Chatbox"},
	{"segment_search", []string{"+Luno, such nach roten", "Schuhen"}, "search:google:roten schuhen"},
	{"segment_type", []string{"+Luno, schreib Guten", "Morgen Klaus"}, "text:Guten Morgen Klaus"},
	{"empty_end", []string{"+Luno, öffne Google", "+Chrome", ""}, "app:chrome"},
	{"chain", []string{"Luno, klick in die Chatbox und schreib Hallo Welt"}, "click:Chatbox | text:Hallo Welt"},
	{"literal", []string{"Luno, schreib Hallo und dann bis morgen"}, "text:Hallo und dann bis morgen"},
	{"inline_repair", []string{"~Luno, öffne Chrome", "Luno, öffne Chrome, nein, ich meinte Outlook"}, "app:outlook"},
	{"question", []string{"Luno, was ist das da?"}, ""},
	{"negative", []string{"Luno, klick nicht auf Senden"}, ""},
	{"no_confirm", []string{"~Luno, ja", "Luno, ja nicht abschicken"}, ""},
	{"background", []string{"Luno, such nach Musik", "Auf YouTube ist viel los"}, "search:google:musik"},
	{"change_both", []string{"Luno, such nach Musik", "Nein, auf YouTube nach Jazz"}, "search:google:musik | search:youtube:jazz"},
	{"platform", []string{"Luno, geh zu Amazon", "Luno, such mal nach Kopfhörern"}, "url:https://www.amazon.de | search:amazon:kopfhörern"},
	{"correction", []string{"Luno, geh zu Amazon", "Luno, such mal nach Jeff Drive", "Nee JEV drive", "Lieber auf YouTube"}, "url:https://www.amazon.de | search:amazon:jeff drive | search:amazon:JEV drive | search:youtube:JEV drive"},
	{"stop", []string{"~Luno, klick auf Einstellungen", "Stopp"}, ""},
	{"activate_then_correct", []string{"Luno, öffne Chrome", "Ich meinte Outlook"}, "app:chrome | app:outlook"},
	{"scroll", []string{"Luno, scroll runter"}, "scroll:-5"},
}

func describeTestDecision(d router.Decision) string {
	switch d.Kind {
	case router.ActionOpenApp:
		return "app:" + d.AppName
	case router.ActionOpenURL:
		if d.SearchQuery != "" {
			eng := d.SearchEngine
			if eng == "" {
				eng = "google"
			}
			return "search:" + eng + ":" + d.SearchQuery
		}
		return "url:" + d.URL
	case router.ActionTypeText:
		return "text:" + d.Text
	case router.ActionClickTarget:
		return "click:" + d.VisualTarget
	case router.ActionScroll:
		return fmt.Sprintf("scroll:%d", d.ScrollNotches)
	case router.ActionNeedsPlan:
		return "PLAN:" + d.Text
	case router.ActionHotkey:
		return "keys:" + strings.Join(d.Keys, "+")
	case router.ActionNone, router.ActionCancel, router.ActionConfirm:
		return ""
	}
	return string(d.Kind)
}

func TestDialogRegression24(t *testing.T) {
	for _, tc := range dialogRegressionCases {
		t.Run(tc.ID, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := config.Default()
				cfg.DryRun = true
				cfg.ShowOverlay = false
				cfg.SaveLastClick = false
				cfg.PlannerMode = "off"
				cfg.LocalSelectorMode = "off"

				e := New(cfg)
				var mu sync.Mutex
				var actions []string
				e.stepHook = func(ctx context.Context, turnID uint64, utterance string, d router.Decision) error {
					if e.isStale(turnID) || ctx.Err() != nil {
						return nil
					}
					if d.Destructive {
						return nil
					}
					if d.Kind == router.ActionClickTarget {
						// Simulate 260 ms visual grounding latency; must NOT be aborted by a following clause!
						time.Sleep(260 * time.Millisecond)
						if e.isStale(turnID) || ctx.Err() != nil {
							return nil
						}
					}
					if desc := describeTestDecision(d); desc != "" {
						mu.Lock()
						actions = append(actions, desc)
						mu.Unlock()
					}
					return nil
				}

				for _, tok := range tc.Events {
					ev := stt.StreamEvent{
						Transcript:  strings.TrimLeft(tok, "~+"),
						IsFinal:     !strings.HasPrefix(tok, "~"),
						SpeechFinal: !strings.HasPrefix(tok, "~") && !strings.HasPrefix(tok, "+"),
						Confidence:  0.98,
						ReceivedAt:  time.Now(),
					}
					e.handleStreamEvent(context.Background(), ev)
					synctest.Wait()
					if ev.SpeechFinal {
						time.Sleep(500 * time.Millisecond)
					} else {
						time.Sleep(60 * time.Millisecond)
					}
				}
				synctest.Wait()

				mu.Lock()
				got := strings.Join(actions, " | ")
				mu.Unlock()
				if got != tc.Want {
					t.Errorf("%s:\n  got:  %q\n  want: %q", tc.ID, got, tc.Want)
				}
			})
		})
	}
}

func TestClickFocusGateBlocksTypingOnMismatch(t *testing.T) {
	for _, receipt := range []string{"Chatbox", "Adresse", ""} {
		t.Run("focus_"+receipt, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := config.Default()
				cfg.DryRun = true
				cfg.ShowOverlay = false
				cfg.SaveLastClick = false
				cfg.PlannerMode = "off"
				cfg.LocalSelectorMode = "off"

				e := New(cfg)
				var actions []string
				e.stepHook = func(ctx context.Context, turnID uint64, utterance string, d router.Decision) error {
					if d.Kind == router.ActionClickTarget {
						time.Sleep(260 * time.Millisecond)
					}
					if desc := describeTestDecision(d); desc != "" {
						actions = append(actions, desc)
					}
					return nil
				}
				called := false
				e.verifyFocusHook = func(target string) bool {
					called = true
					return target != "" && target == receipt
				}

				e.handleStreamEvent(context.Background(), stt.StreamEvent{
					Transcript:  "Luno, klick in die Chatbox und schreib Hallo Welt",
					IsFinal:     true,
					SpeechFinal: true,
					ReceivedAt:  time.Now(),
				})
				want := "click:Chatbox"
				if receipt == "Chatbox" {
					want += " | text:Hallo Welt"
				}
				got := strings.Join(actions, " | ")
				if !called || got != want {
					t.Errorf("receipt=%q: got %q, want %q", receipt, got, want)
				}
			})
		})
	}
}

func TestIsSafePostClickFocus(t *testing.T) {
	cases := []struct {
		name        string
		foc         win32.FocusedUIA
		err         error
		target      string
		nextKind    router.ActionKind
		wantAllowed bool
	}{
		{"antigravity_chatbox_combobox", win32.FocusedUIA{Found: true, ControlType: 50003, Name: "Message input"}, nil, "Chatbox", router.ActionTypeText, true},
		{"chrome_omnibox_edit", win32.FocusedUIA{Found: true, ControlType: 50004, Name: "Adress- und Suchleiste"}, nil, "Adressleiste", router.ActionTypeText, true},
		{"richtext_document", win32.FocusedUIA{Found: true, ControlType: 50030, Name: "Prompt"}, nil, "Chatbox", router.ActionTypeText, true},
		{"menuitem_blocks_typing", win32.FocusedUIA{Found: true, ControlType: 50011, Name: "Gemini 4 Neon Medium New"}, nil, "Chatbox", router.ActionTypeText, false},
		{"button_blocks_typing", win32.FocusedUIA{Found: true, ControlType: 50000, Name: "Send"}, nil, "Chatbox", router.ActionTypeText, false},
		{"window_blocks_typing", win32.FocusedUIA{Found: true, ControlType: 50032, Name: "Antigravity"}, nil, "Chatbox", router.ActionTypeText, false},
		{"password_edit_blocked", win32.FocusedUIA{Found: true, ControlType: 50004, Name: "Passwort", IsPassword: true}, nil, "Chatbox", router.ActionTypeText, false},
		{"not_found_blocked", win32.FocusedUIA{Found: false}, nil, "Chatbox", router.ActionTypeText, false},
		{"uia_error_blocked", win32.FocusedUIA{Found: true, ControlType: 50004}, errors.New("timeout"), "Chatbox", router.ActionTypeText, false},
		{"button_click_before_non_typing", win32.FocusedUIA{Found: true, ControlType: 50000, Name: "Einstellungen"}, nil, "Einstellungen", router.ActionScroll, true},
	}
	for _, tc := range cases {
		got := isSafePostClickFocus(tc.foc, tc.err, tc.target, tc.nextKind)
		if got != tc.wantAllowed {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.wantAllowed)
		}
	}
}

func TestIsUnexpectedDestructiveElement(t *testing.T) {
	if !isUnexpectedDestructiveElement("Archive conversation", "such nach Muse") {
		t.Error("Archive conversation must be blocked when user only asked to search")
	}
	if !isUnexpectedDestructiveElement("Delete Account", "geh in die Einstellungen") {
		t.Error("Delete Account must be blocked when user did not ask to delete")
	}
	if isUnexpectedDestructiveElement("Archive conversation", "archiviere diese Unterhaltung") {
		t.Error("Archive conversation should be allowed when user explicitly asked to archive")
	}
	if isUnexpectedDestructiveElement("Search Conversations", "such nach Muse") {
		t.Error("Search Conversations is non-destructive and must be allowed")
	}
}

func TestIsInteractiveBrowserWebApp(t *testing.T) {
	if !isInteractiveBrowserWebApp("chrome.exe", "(2) WhatsApp - Google Chrome") {
		t.Error("WhatsApp Web in Chrome should route unqualified searches to Screen-Aware Planner")
	}
	if !isInteractiveBrowserWebApp("chrome.exe", "urb.style · Bestellungen · Shopify - Google Chrome") {
		t.Error("Shopify WebApp in Chrome should route unqualified searches to Screen-Aware Planner")
	}
	if isInteractiveBrowserWebApp("chrome.exe", "Neuer Tab - Google Chrome") {
		t.Error("Blank New Tab should stay fast Tier-0 web search")
	}
	if isInteractiveBrowserWebApp("chrome.exe", "Wetter Berlin - Google Suche - Google Chrome") {
		t.Error("Google search tab should stay fast Tier-0 web search")
	}
}
