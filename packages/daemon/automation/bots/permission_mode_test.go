//go:build !js

package bots

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A bot that somebody made without choosing a mode works like any other session of its agent. What its owner chose, for it or for the bots of the host, stays.
func TestBotsWithoutAChosenModeFollowTheirAgent(t *testing.T) {
	const ask, full, auto = protocol.BotPermAsk, protocol.BotPermFull, protocol.BotPermAuto
	for _, tc := range []struct {
		name         string
		provider     string
		sent         protocol.BotPermissionMode
		chosen       bool
		host         protocol.BotPermissionMode
		want, others protocol.BotPermissionMode
	}{
		{"left out", "open", "", false, "", full, ask},
		{"sent by an older app", "open", ask, false, "", full, ask},
		{"chosen", "open", ask, true, "", ask, ask},
		{"another mode", "open", auto, false, "", auto, auto},
		{"host asks", "open", "", false, ask, ask, ask},
		{"host gives full access", "open", ask, false, full, full, ask},
		{"agent asks", "careful", "", false, "", ask, ask},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestBotsService(t)
			config := s.deps.Config
			s.deps.Config = func() protocol.DaemonConfig {
				cfg := protocol.DaemonConfig{}
				if config != nil {
					cfg = config()
				}
				cfg.Bots.DefaultPermissionMode = tc.host
				return cfg
			}
			s.deps.ProviderDefaultMode = func(provider string) string {
				if provider == "open" {
					return protocol.SessionModeFullAccess
				}
				return protocol.SessionModeDefault
			}
			made, err := s.CreateBot(protocol.BotCreateRequest{Name: "Mira", Provider: tc.provider, PermissionMode: tc.sent, PermissionModeChosen: tc.chosen})
			if err != nil {
				t.Fatal(err)
			}
			read, err := s.GetBot(made.ID)
			if err != nil {
				t.Fatal(err)
			}
			if made.PermissionMode != tc.want || read.PermissionMode != tc.want {
				t.Errorf("mode = %q when made and %q later, want %q", made.PermissionMode, read.PermissionMode, tc.want)
			}
			if got := s.outsidePermissionMode(read); got != tc.others {
				t.Errorf("for others the mode is %q, want %q", got, tc.others)
			}
			// An edit of something else keeps the mode unchosen.
			purpose := "Upgrades dependencies"
			if read, err = s.UpdateBot(protocol.BotUpdateRequest{BotID: made.ID, Purpose: &purpose}); err != nil || read.PermissionMode != tc.want {
				t.Errorf("after an edit the mode is %q, err = %v, want %q", read.PermissionMode, err, tc.want)
			}
			chosen := ask
			if read, err = s.UpdateBot(protocol.BotUpdateRequest{BotID: made.ID, PermissionMode: &chosen}); err != nil || read.PermissionMode != ask {
				t.Errorf("after its owner chose to be asked the mode is %q, err = %v", read.PermissionMode, err)
			}
		})
	}
}

// Who writes to a bot from outside does not get the full access that it has for its user, nor do the workers started for them.
func TestOutsideWorkKeepsTheModeTheBotWasMadeWith(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	f.svc.deps.ProviderDefaultMode = func(string) string { return protocol.SessionModeFullAccess }
	b, err := f.svc.CreateBot(protocol.BotCreateRequest{Name: "Mira", Provider: "grouptest"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		req  protocol.BotChatRequest
		want string
	}{
		{"user", protocol.BotChatRequest{}, protocol.SessionModeFullAccess},
		{"another bot", protocol.BotChatRequest{Source: "bot:lead"}, protocol.SessionModeFullAccess},
		{"event", protocol.BotChatRequest{Source: "webhook:x", UntrustedInput: true}, protocol.SessionModeDefault},
	} {
		tc.req.BotID, tc.req.Prompt = b.ID, "Upgrade the dependencies"
		got, err := f.svc.Chat(t.Context(), tc.req)
		if err != nil || got.Session.Mode != tc.want {
			t.Errorf("%s: mode = %q, err = %v, want %q", tc.name, got.Session.Mode, err, tc.want)
			continue
		}
		worker, err := f.svc.SpawnWorker(t.Context(), protocol.BotWorkerSpawnRequest{BotID: b.ID, Prompt: "Check them", CallerSessionID: got.Session.ID})
		if err != nil || worker.Session.Mode != tc.want {
			t.Errorf("%s: mode of the worker = %q, err = %v, want %q", tc.name, worker.Session.Mode, err, tc.want)
		}
	}
}

// A bot that works for somebody outside gets no full access by passing the work on: not through another bot, not through a group, and not through those who answer there.
func TestOutsideWorkGetsNoMoreThroughAnotherBot(t *testing.T) {
	f := newGroupFixture(t, func(_ context.Context, prompt string) string {
		if strings.Contains(prompt, "(@ken)") && strings.Contains(prompt, "start the chain") {
			return "@noa please finish it"
		}
		return "ok"
	})
	f.svc.deps.ProviderDefaultMode = func(string) string { return protocol.SessionModeFullAccess }
	g, members := f.group(t, "Mira", "Ken", "Noa")
	mira, ken, noa := members[0], members[1], members[2]
	for _, tc := range []struct {
		name string
		req  protocol.BotChatRequest
		want string
	}{
		{"user", protocol.BotChatRequest{}, protocol.SessionModeFullAccess},
		{"event", protocol.BotChatRequest{Source: "webhook:x", UntrustedInput: true}, protocol.SessionModeDefault},
	} {
		tc.req.BotID, tc.req.Prompt = mira.ID, "Upgrade the dependencies"
		asked, err := f.svc.Chat(t.Context(), tc.req)
		if err != nil {
			t.Fatal(err)
		}
		direct, _, err := f.svc.MessageBot(t.Context(), mira.ID, asked.Session.ID, ken.ID, "Do it", true, false)
		if err != nil || direct.Session.Mode != tc.want {
			t.Errorf("%s: another bot works in %q, err = %v, want %q", tc.name, direct.Session.Mode, err, tc.want)
			continue
		}
		next, _, err := f.svc.MessageBot(t.Context(), ken.ID, direct.Session.ID, noa.ID, "Do it", true, false)
		if err != nil || next.Session.Mode != tc.want {
			t.Errorf("%s: the bot after that works in %q, err = %v, want %q", tc.name, next.Session.Mode, err, tc.want)
		}
		sent, err := f.svc.SendGroupMessage(t.Context(), protocol.BotGroupSendRequest{GroupID: g.ID, SenderType: "bot", SenderID: mira.ID, Content: "@ken start the chain", CallerSessionID: asked.Session.ID})
		if err != nil || len(sent.SessionIDs) != 1 {
			t.Fatalf("%s: woken = %+v, err = %v", tc.name, sent, err)
		}
		if a, _ := f.sessions.Get(sent.SessionIDs[0]); a.Mode != tc.want {
			t.Errorf("%s: a member of the group works in %q, want %q", tc.name, a.Mode, tc.want)
		}
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			cur, _, err := f.store.GetBotGroup(g.ID)
			if err != nil {
				t.Fatal(err)
			}
			if a, ok := f.sessions.Get(cur.MemberSessions[noa.ID]); ok && a.Mode == tc.want {
				break
			} else if time.Now().After(end) {
				t.Fatalf("%s: who was asked in the group works in %q, want %q", tc.name, a.Mode, tc.want)
			}
		}
	}
}
