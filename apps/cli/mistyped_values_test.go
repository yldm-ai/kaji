//go:build !js

package main

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The daemon keeps an unknown status or kind as it is: no app lists such a work item, and nothing ever comes in through such a connector.
func TestMistypedValuesAreRefused(t *testing.T) {
	d := startCLIDaemon(t)
	cl := d.cl
	runCLICapture(t, d.Addr(), "bot", "create", "Ann", "--provider", "demo")

	cliFails(t, d.Addr(), `--status must be one of needs_you, in_progress, waiting, planned, closed, not "in-progress"`, "bot", "item", "create", "ann", "Ship it", "--status", "in-progress")
	cliFails(t, d.Addr(), `--status must be one of`, "bot", "item", "ls", "ann", "--status", "done")
	cliFails(t, d.Addr(), `the kind must be one of slack, github,`, "bot", "connector", "add", "ann", "slak")
	cliFails(t, d.Addr(), `--source must be one of slack, github,`, "bot", "access", "add", "ann", "alice", "--source", "git-hub")
	cliFails(t, d.Addr(), `--kind must be one of experience, rule, skill, not "rules"`, "knowledge", "ls", "--kind", "rules")
	cliFails(t, d.Addr(), `--scope must be one of project, host, global, not "all"`, "knowledge", "ls", "--scope", "all")

	if list, err := cl.ListBotItems(t.Context(), protocol.BotItemListRequest{BotID: "ann", IncludeClosed: true}); err != nil || len(list) != 0 {
		t.Errorf("work items = %+v, %v", list, err)
	}
	if list, err := cl.ListBotConnectors(t.Context(), "ann"); err != nil || len(list) != 0 {
		t.Errorf("connectors = %+v, %v", list, err)
	}
	if list, err := cl.ListBotAccessRules(t.Context(), "ann"); err != nil || len(list) != 0 {
		t.Errorf("access rules = %+v, %v", list, err)
	}

	runCLICapture(t, d.Addr(), "bot", "item", "create", "ann", "Ship it", "--status", "waiting")
	runCLICapture(t, d.Addr(), "bot", "connector", "add", "ann", "GitHub")
	runCLICapture(t, d.Addr(), "bot", "access", "add", "ann", "alice", "--source", "GitHub")
	runCLICapture(t, d.Addr(), "knowledge", "ls", "--kind", "Rule", "--scope", "host")
	if list, err := cl.ListBotAccessRules(t.Context(), "ann"); err != nil || len(list) != 1 || list[0].Source != protocol.BotConnectorGitHub {
		t.Errorf("access rules = %+v, %v", list, err)
	}
}
