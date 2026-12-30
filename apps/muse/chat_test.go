//go:build !js

package main

import (
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"github.com/yldm-ai/kaji/apps/muse/internal/shell"
	"strings"
	"testing"
	"time"
)

func TestFocusedChat(t *testing.T) {
	a := focused.Start(t, shell.Client, "chat", false)
	const wait = 15 * time.Second
	a.WaitFor("id:chat-bot-"+a.Bot.ID, wait)
	a.Press("id:chat-bot-" + a.Bot.ID)
	a.WaitFor("id:bot-chat-input", wait)
	a.Type("id:bot-chat-input", "Check the release plan")
	a.Press("id:bot-chat-send-btn")
	a.WaitFor("text:Check the release plan", wait)
	a.Type("id:focus-search", "PLANNING")
	a.WaitForGone("id:chat-bot-"+a.Bot.ID, wait)
	a.WaitFor("id:chat-group-"+a.Group.ID, wait)
	a.Press("id:chat-group-" + a.Group.ID)
	a.WaitFor("id:bot-group-composer", wait)
	a.Type("id:bot-group-composer", "Review our integration tests")
	a.Press("id:bot-group-send-btn")
	a.WaitFor("text:Review our integration tests", wait)
	a.Screenshot("chat")
}

func TestLiveDirectAndGroup(t *testing.T) {
	a := focused.Live(t, shell.Client, "chat")
	const wait = 30 * time.Second
	a.WaitFor("id:chat-bot-"+a.Bot.ID, wait)
	a.Press("id:chat-bot-" + a.Bot.ID)
	a.WaitFor("id:bot-chat-input", wait)
	a.Type("id:bot-chat-input", "Reply with just the product of 67 and 89, no commas. Do not use tools.")
	a.Press("id:bot-chat-send-btn")
	a.WaitForReply(t, "5963")
	a.WaitFor("text:5963", wait)
	a.Press("id:chat-group-" + a.Group.ID)
	a.WaitFor("id:bot-group-composer", wait)
	a.Type("id:bot-group-composer", "@atlas Reply with just the product of 53 and 79, no commas. Do not use tools.")
	a.Press("id:bot-group-send-btn")
	a.WaitUntil(150*time.Second, func() bool {
		list, err := a.Client.ListBotGroupMessages(t.Context(), a.Group.ID, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range list {
			if m.SenderType == "bot" && m.SenderID == a.Bot.ID && !m.IsError && strings.Contains(m.Content, "4187") {
				return true
			}
		}
		return false
	})
	a.WaitFor("text:4187", wait)
}
