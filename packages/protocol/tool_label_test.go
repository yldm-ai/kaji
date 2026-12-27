package protocol

import "testing"

func TestToolLabel(t *testing.T) {
	for name, want := range map[string]string{
		"mcp__browser__take_screenshot":          "Take screenshot · browser",
		"mcp__chrome-devtools__list-pages":       "List pages · chrome-devtools",
		"mcp__tracker__getIssue":                 "Get Issue · tracker",
		"mcp__forge__listPRs":                    "List PRs · forge",
		"mcp__pages__page.open":                  "Page open · pages",
		"mcp__plugin_docs_docs__find":            "Find · plugin_docs_docs",
		"mcp__db__run__query":                    "Run query · db",
		"mcp__karte__öffne_karte":                "Öffne karte · karte",
		"mcp__web_search":                        "mcp__web_search",
		"mcp____find":                            "mcp____find",
		"mcp__db____":                            "mcp__db____",
		"Bash":                                   "Bash",
		"web_search":                             "web_search",
		"Read the file mcp__browser__screenshot": "Read the file mcp__browser__screenshot",
		"":                                       "",
	} {
		if got := ToolLabel(name); got != want {
			t.Errorf("ToolLabel(%q) = %q, want %q", name, got, want)
		}
	}
	if n := testing.AllocsPerRun(100, func() { ToolLabel("Bash") }); n != 0 {
		t.Errorf("the name of a built-in tool costs %v allocations", n)
	}
}
