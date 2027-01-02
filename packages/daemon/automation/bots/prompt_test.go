//go:build !js

package bots

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestBotWithoutToolsLearnsTheCommandLine(t *testing.T) {
	s := &Service{deps: Deps{TakesTools: func(provider string) bool { return provider != "pi" }}}
	prompt := func(provider string) string {
		return s.systemPrompt(protocol.Bot{ID: "b", Name: "Ann", Handle: "ann", Provider: provider, IsPrimary: true}, protocol.BotMemorySnapshot{})
	}
	without := prompt("pi")
	for _, want := range []string{"nobody can turn them on", `"kaji ls"`, `"kaji permit ls"`, "kaji bot item create ann QUESTION --status needs_you"} {
		if !strings.Contains(without, want) {
			t.Errorf("a bot whose agent takes no tools is not told %q", want)
		}
	}
	if with := prompt("claude"); strings.Contains(with, "Command Line") || !strings.HasPrefix(without, with) {
		t.Error("the prompt of a bot whose agent takes tools changed")
	}
	s.deps.TakesTools = nil
	if strings.Contains(prompt("pi"), "Command Line") {
		t.Error("without an answer every agent counts as one that takes tools")
	}
}
