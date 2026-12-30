//go:build !js

package bots

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestNotesSayWhenTheyWereTakenDown(t *testing.T) {
	monday := time.Date(2026, 12, 28, 9, 0, 0, 0, time.Local)
	friday := monday.AddDate(0, 0, 4)
	const table = "Who does what:\n| a | b |"
	for _, tc := range []struct{ name, memory, note, want string }{
		{"the first note", "", "The demo is tomorrow", "- The demo is tomorrow (noted 2027-01-01)\n"},
		{"after an old note without a day", "# Memory\n\n- Ship on Tuesdays\n", "The demo is tomorrow", "# Memory\n\n- Ship on Tuesdays\n- The demo is tomorrow (noted 2027-01-01)\n"},
		{"said again", "- The demo is tomorrow (noted 2026-12-28)\n- Ship on Tuesdays\n", "- The demo is tomorrow", "- The demo is tomorrow (noted 2027-01-01)\n- Ship on Tuesdays\n"},
		{"said again with its old day", "- The demo is tomorrow (noted 2026-12-28)\n", "The demo is tomorrow (noted 2026-12-28)", "- The demo is tomorrow (noted 2027-01-01)\n"},
		{"part of a longer one", "- Never deploy on Friday\n", "deploy on Friday", "- Never deploy on Friday\n- deploy on Friday (noted 2027-01-01)\n"},
		{"of several lines", "- x\n", table, "- x\n- " + table + "\n(noted 2027-01-01)\n"},
		{"of several lines, said again", "- " + table + "\n(noted 2026-12-28)\n- x\n", table, "- " + table + "\n(noted 2027-01-01)\n- x\n"},
		{"nothing", "- x\n", " \n", "- x\n"},
	} {
		if got := appendNote(tc.memory, tc.note, friday); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestPromptSaysFromWhichDayNotesCount(t *testing.T) {
	const rule = "count from that day"
	bot, today := protocol.Bot{ID: "b", Name: "Ann", Handle: "ann"}, time.Now()
	dated := appendNote("", "The demo is tomorrow", today)
	for name, got := range map[string]string{
		"a bot":   BuildBotSystemPrompt(bot, protocol.BotMemorySnapshot{Memory: dated}),
		"a group": BuildBotGroupSystemPrompt(protocol.BotGroup{Name: "Team"}, bot, []protocol.Bot{bot}, dated, nil),
	} {
		if !strings.Contains(got, rule) || !strings.Contains(got, "(noted "+today.Format(time.DateOnly)+")") {
			t.Errorf("the prompt of %s does not say when its note was taken down: %q", name, got)
		}
	}
	got := BuildBotSystemPrompt(bot, protocol.BotMemorySnapshot{Memory: "- Ship on Tuesdays", Topics: []protocol.BotMemoryTopic{{Slug: "launch", UpdatedAt: today}}})
	if strings.Contains(got, rule) || !strings.Contains(got, "- memory/launch.md (written "+today.Format(time.DateOnly)+")\n") {
		t.Errorf("prompt = %q", got)
	}
}
