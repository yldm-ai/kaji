//go:build !js

package worktree

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkRenderIssuePrompt(b *testing.B) {
	issue := protocol.ForgeIssue{
		Provider: "github",
		Number:   412,
		Title:    "Reduce allocation overhead in worktree issue prompt rendering",
		Body:     "  When spawning issue workspaces in batch, RenderIssuePrompt allocates a fresh strings.NewReplacer per call.\n\nAcceptance:\n- Preserve single-pass semantics.\n- Keep {{title}} literals inside issue body untouched.\n",
		URL:      "https://github.com/acme/repo/issues/412",
	}
	tmpl := "Resolve {{provider}} issue {{ref}} ({{url}}): {{title}}\n\n{{body}}"
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := RenderIssuePrompt(tmpl, issue)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func TestPass8RenderIssuePromptParity(t *testing.T) {
	refRender := func(tmpl string, issue protocol.ForgeIssue) string {
		r := strings.NewReplacer(
			"{{provider}}", issue.Provider,
			"{{ref}}", IssueRef(issue),
			"{{title}}", issue.Title,
			"{{body}}", strings.TrimSpace(issue.Body),
			"{{url}}", issue.URL,
		)
		return strings.TrimSpace(r.Replace(tmpl))
	}

	issues := []protocol.ForgeIssue{
		{Provider: "github", Number: 12, Title: "Crash on {{body}}", Body: "  Steps: {{title}}\n", URL: "https://github.com/acme/shop/issues/12"},
		{Provider: "linear", Identifier: "ENG-42", Title: "Simple", Body: "", URL: ""},
	}
	templates := []string{
		DefaultIssuePrompt,
		"No placeholders at all  ",
		"{{{title}}}",
		"{{{{ref}}}}",
		"{{unknown}} {{provider}} {{ref}} {{title}} {{body}} {{url}} {{",
		"{{ref}} and {{ref}} again",
	}
	for _, issue := range issues {
		for _, tmpl := range templates {
			got := RenderIssuePrompt(tmpl, issue)
			want := refRender(tmpl, issue)
			if got != want {
				t.Fatalf("RenderIssuePrompt(%q, %+v) = %q, want %q", tmpl, issue, got, want)
			}
		}
	}
}
