//go:build !js

package main

import (
	"github.com/yldm-ai/kaji/apps/chat/internal/shell"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"testing"
	"time"
)

func TestMain(m *testing.M) { fixture.Main(m) }

func TestFocusedChat(t *testing.T) {
	a := focused.Start(t, shell.Client, false)
	const wait = 15 * time.Second
	a.WaitFor("id:chat-bot-"+a.Bot.ID, wait)
	a.Press("id:chat-bot-" + a.Bot.ID)
	a.WaitFor("id:bot-chat-input", wait)
	a.Type("id:bot-chat-input", "Check the release plan")
	a.Press("id:bot-chat-send-btn")
	a.WaitFor("text:Check the release plan", wait)
	a.Press("id:chat-group-" + a.Group.ID)
	a.WaitFor("id:bot-group-composer", wait)
	a.Type("id:bot-group-composer", "Review our integration tests")
	a.Press("id:bot-group-send-btn")
	a.WaitFor("text:Review our integration tests", wait)
	a.Screenshot("chat")
}
