//go:build !js

package thread

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneSessionNotes covers what a session says about itself outside its turns: a turn that is tried again, another model that takes over, where the work stands, and a rule it offers.
func TestPhoneSessionNotes(t *testing.T) {
	const overloaded = "API Error: 529 Overloaded"
	retry := protocol.TurnRetry{Attempt: 1, Max: 3, WaitSeconds: 30, Error: overloaded}
	waits := protocol.TurnRetry{Attempt: 2, Max: 3, WaitSeconds: 2 * 3600, Error: overloaded}
	rows := func(r protocol.TurnRetry) []protocol.TimelineItem {
		return append(loginTurn(),
			protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: "r", Severity: "warning", Text: r.Text(), Retry: &r},
			protocol.TimelineItem{Type: protocol.TimelineModelBackup, ID: "h", Text: "written by the daemon", FromProvider: "claude", ToProvider: "codex", Handover: &protocol.ModelHandover{FromModel: "opus", ToModel: "gpt-5", Error: overloaded}},
			protocol.TimelineItem{Type: protocol.TimelineNotification, ID: "s", Severity: "warning", Text: "written by the daemon", RemoteStop: &protocol.RemoteStop{HostName: "Studio", SessionID: "se-1", Title: "Alpha", State: protocol.RemoteStopWaiting}},
			protocol.TimelineItem{Type: protocol.TimelineNotification, ID: "s2", Severity: "warning", Text: "written by the daemon", RemoteRuns: &protocol.RemoteStop{HostName: "Studio", SessionID: "se-2", Title: "Beta", State: protocol.RemoteStopRefused}},
			protocol.TimelineItem{Type: protocol.TimelineNotification, ID: "s3", Severity: "info", Text: "written by the daemon", ChatAnswer: &protocol.ChatAnswer{Service: protocol.BotConnectorTelegram, Person: "Ana", PersonID: "7", Decision: protocol.ChatAllowed, Subject: "make release"}},
		)
	}
	for lang, want := range map[string][]string{
		"en":      {"\\(retry 1 of 3\\)", "goes on", "Alpha is still running on Studio", "Trying again in 1\\d\\d min", "Beta keeps running on Studio", "Ana \\(7\\) allowed this once in Telegram: make release"},
		"ja":      {"再試行 1 / 3", "続けます", "「Alpha」は Studio でまだ実行中", "1\\d\\d 分後", "「Beta」は Studio で実行を続けます", "Ana \\(7\\) が Telegram で一度だけ許可しました: make release"},
		"zh-Hans": {"重试 1/3", "继续", "「Alpha」仍在 Studio 上运行", "1\\d\\d 分钟后", "「Beta」会继续在 Studio 上运行", "Ana \\(7\\) 在 Telegram 中允许了这一次：make release"},
	} {
		t.Run(lang, func(t *testing.T) {
			env, size := core.Environment{Locale: lang, FontScale: 1.3}, core.Size{Width: 320, Height: 640}
			startPhone(t, env, size, rows(waits), PhoneView).WaitFor("id:turn-retry-notice >> text:/"+want[3]+"/", 3*time.Second)
			s := startPhone(t, env, size, rows(retry), PhoneView)
			for i, id := range []string{"turn-retry-notice", "model-handover-row"} {
				s.WaitFor("id:"+id+" >> text:/(?s)"+want[i]+".*"+overloaded+"/", 3*time.Second)
			}
			for _, text := range []string{want[2], want[4]} {
				s.WaitFor("id:remote-stop-row >> text:/"+text+"/", 3*time.Second)
			}
			s.WaitFor("id:chat-answer-row >> text:/"+want[5]+"/", 3*time.Second)
			if s.Exists("id:session-recap") || s.Exists("id:rule-proposal") {
				t.Error("a session without a recap or a rule shows one")
			}

			s.state.Sessions.Update(func(all []protocol.SessionSnapshot) []protocol.SessionSnapshot {
				a := all[0]
				a.Sequence++
				a.Recap = &protocol.SessionRecap{Ask: "Signing in after the update", Text: "The login is fixed, the release is next."}
				a.RuleProposals = []protocol.RuleProposal{{ID: "p", Text: "Run the race detector before a push.", Reason: "It found the login bug."}}
				return []protocol.SessionSnapshot{a}
			})
			s.WaitFor("id:session-recap >> text:/(?s)Signing in after the update.The login is fixed, the release is next\\./", 3*time.Second)
			s.WaitFor("id:rule-proposal >> text:/race detector/", 3*time.Second)
			for _, id := range []string{"rule-proposal-decline", "rule-proposal-review"} {
				if f := s.FindMounted("id:" + id).WindowFrame(); f.Size.Height < 44 || f.Origin.X < 0 || f.Origin.X+f.Size.Width > 320 {
					t.Errorf("%s is at %v", id, f)
				}
			}
			s.Press("id:rule-proposal-review")
			s.WaitFor("id:rule-dialog >> id:rule-adopt", 3*time.Second)

			s.state.Sessions.Update(func(all []protocol.SessionSnapshot) []protocol.SessionSnapshot {
				a := all[0]
				a.Sequence++
				a.RuleProposals = nil
				a.SkillProposal = &protocol.SkillProposal{ID: "s", Name: "release-notes", Description: "Write the notes of a release.", Instructions: "Collect the merged pull requests.", Reason: "Every release needs them."}
				a.Provider = "claude"
				a.Labels = map[string]string{
					protocol.LabelProviderFallbackFrom:  "codex",
					protocol.LabelProviderFallbackError: overloaded,
				}
				return []protocol.SessionSnapshot{a}
			})
			s.WaitFor("id:provider-fallback-callout >> text:/(?s)codex.*claude.*"+overloaded+"/", 3*time.Second)
			s.WaitFor("id:provider-fallback-restore", 3*time.Second)
			s.WaitFor("id:provider-fallback-dismiss", 3*time.Second)
			s.WaitFor("id:skill-proposal >> text:/release-notes/", 3*time.Second)
			s.Press("id:skill-proposal-review")
			s.WaitFor("id:skill-dialog >> id:skill-install", 3*time.Second)
		})
	}
}
