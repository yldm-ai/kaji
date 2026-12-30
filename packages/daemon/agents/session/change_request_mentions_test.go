//go:build !js

package session

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestChangeRequestMentions(t *testing.T) {
	rows := []protocol.TimelineRow{
		{Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "look at https://github.com/acme/widgets/pull/1"}},
		{Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "I'll open https://github.com/acme/widgets/pull/42 after the fix, see also https://gitlab.com/acme/rocket/-/merge_requests/7."}},
		{Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{
			Type: protocol.ToolDetailShell, Command: "gh pr create --fill --base main", Output: "Creating pull request for feat/x into main\n\nhttps://github.com/acme/widgets/pull/42\n",
		}}},
		{Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolStatus: protocol.ToolCallRunning, Detail: &protocol.ToolCallDetail{
			Type: protocol.ToolDetailShell, Command: "glab mr create", Output: "https://gitlab.com/acme/rocket/-/merge_requests/9",
		}}},
	}
	got := ChangeRequestMentions(rows)
	if len(got) != 2 {
		t.Fatalf("mentions = %+v", got)
	}
	if got[0].Ref.URL != "https://github.com/acme/widgets/pull/42" || !got[0].Created {
		t.Fatalf("the PR printed by gh pr create is created: %+v", got[0])
	}
	if got[1].Ref.URL != "https://gitlab.com/acme/rocket/-/merge_requests/7" || got[1].Created || got[1].Ref.Forge != "gitlab" {
		t.Fatalf("a merge request only mentioned in prose: %+v", got[1])
	}
}

func TestLastTurnChangeRequestMentions(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		WorkspaceID: "ws-1",
		Cwd:         t.TempDir(),
		Config:      protocol.SessionConfig{Provider: "demo", Mode: "default"},
		Prompt:      "Review https://github.com/acme/widgets/pull/1",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := mgr.WaitForFinish(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "Now check https://gitlab.com/acme/rocket/-/merge_requests/7"}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.WaitForFinish(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	// The demo provider echoes the prompt in its answer; only the latest turn is scanned.
	got, err := mgr.LastTurnChangeRequestMentions(ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Ref.URL != "https://gitlab.com/acme/rocket/-/merge_requests/7" {
		t.Fatalf("last turn mentions = %+v", got)
	}
}

// A pull request opened with gh api counts as opened by the session, like one of gh pr create. What such a call only reads, or names in the text of the new one, does not.
func TestAPullRequestOpenedWithGhAPIIsTheSessionsOwn(t *testing.T) {
	const (
		own    = "https://github.com/acme/widgets/pull/42"
		other  = "https://github.com/acme/widgets/pull/7"
		answer = `{"url":"https://api.github.com/repos/acme/widgets/pulls/42","html_url":"` + own + `","body":"Follows ` + other + `, see \"html_url\":\"` + other + `\"","base":{"repo":{"html_url":"https://github.com/acme/widgets"}}}`
	)
	for name, c := range map[string]struct {
		command, output string
		created         []string
	}{
		"fields":                  {"gh api repos/acme/widgets/pulls -f title=x -f head=fix -f base=main -F body=@/tmp/b.md --jq .html_url", own + "\n", []string{own}},
		"attached fields":         {"gh api /repos/acme/widgets/pulls -ftitle=x --raw-field=head=fix", answer, []string{own}},
		"method":                  {"gh api --method POST repos/{owner}/{repo}/pulls --input pr.json", answer, []string{own}},
		"attached method":         {"gh api -XPOST \"repos/$REPO/pulls\" --input - < pr.json", answer, []string{own}},
		"after other commands":    {"cd /work && git push -u origin fix && gh api repos/acme/widgets/pulls -f title=x -f head=fix", "branch 'fix' set up\n" + answer, []string{own}},
		"in a shell":              {`bash -lc 'gh api repos/acme/widgets/pulls -f title=x -q .html_url'`, own, []string{own}},
		"behind a wrapper":        {"timeout 60 gh api repos/acme/widgets/pulls -f title=x -q .html_url", own, []string{own}},
		"in a substitution":       {`url=$(gh api repos/acme/widgets/pulls -f title=x -q .html_url); echo "$url"`, own, []string{own}},
		"a list":                  {"gh api repos/acme/widgets/pulls", `[` + answer + `]`, nil},
		"a list with parameters":  {"gh api -X GET repos/acme/widgets/pulls -f state=open", `[` + answer + `]`, nil},
		"one that is read":        {"gh api repos/acme/widgets/pulls/42", answer, nil},
		"a comment":               {"gh api repos/acme/widgets/issues/42/comments -f body=/pulls", answer, nil},
		"only printed":            {`echo "gh api repos/acme/widgets/pulls -f title=x"`, own, nil},
		"which one is not clear":  {"gh api repos/acme/widgets/pulls -f title=x -q .html_url; gh pr list", own + "\n" + other, nil},
		"a field that is no flag": {"gh api repos/acme/widgets/pulls -q .[].html_url", own, nil},
	} {
		t.Run(name, func(t *testing.T) {
			rows := []protocol.TimelineRow{{Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: c.command, Output: c.output}}}}
			var created []string
			for _, m := range ChangeRequestMentions(rows) {
				if m.Created {
					created = append(created, m.Ref.URL)
				}
			}
			if !slices.Equal(created, c.created) {
				t.Fatalf("created = %q, want %q", created, c.created)
			}
		})
	}
}
