//go:build windows

package engine

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/klausarent/sturzflug/internal/config"
	"github.com/klausarent/sturzflug/internal/router"
	"github.com/klausarent/sturzflug/internal/stt"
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
