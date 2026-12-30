//go:build !js

package chatapp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yuin/goldmark/ast"
)

func TestTelegramBlocks(t *testing.T) {
	for _, c := range []struct{ name, text, want string }{
		{"nothing to format", "Two lines\nand 3 * 4 = 12, see https://example.com/a_b_c.", `null`},
		{"heading", "#### Done & dusted\nThe rest", `[{"type":"heading","text":["Done & dusted"],"size":4},{"type":"paragraph","text":["The rest"]}]`},
		{"words", "a **b *c*** ~~d~~ `e *f*`\n\\*g\\* &lt;", `[{"type":"paragraph","text":["a ",{"type":"bold","text":["b ",{"type":"italic","text":["c"]}]}," ",{"type":"strikethrough","text":["d"]}," ",{"type":"code","text":"e *f*"},"\n*g* <"]}]`},
		{"code", "```go\nif a {\n\tb()\n}\n```", `[{"type":"pre","text":"if a {\n\tb()\n}","language":"go"}]`},
		{"table", "| A | B |\n|---|:-:|\n| `x` | |", `[{"type":"table","cells":[[{"text":["A"],"is_header":true,"align":"left","valign":"top"},{"text":["B"],"is_header":true,"align":"center","valign":"top"}],[{"text":[{"type":"code","text":"x"}],"align":"left","valign":"top"},{"text":"","align":"center","valign":"top"}]],"is_bordered":true}]`},
		{"lists", "3. a\n4. b\n   - [x] c\n   - [ ] d", `[{"type":"list","items":[{"blocks":[{"type":"paragraph","text":["a"]}],"value":3,"type":"1"},{"blocks":[{"type":"paragraph","text":["b"]},{"type":"list","items":[{"blocks":[{"type":"paragraph","text":["c"]}],"has_checkbox":true,"is_checked":true},{"blocks":[{"type":"paragraph","text":["d"]}],"has_checkbox":true}]}],"value":4,"type":"1"}]}]`},
		{"quote and line", "> a\n\n---", `[{"type":"blockquote","blocks":[{"type":"paragraph","text":["a"]}]},{"type":"divider"}]`},
		{"links", "[site](https://example.com) and [main.go](/src/main.go)", `[{"type":"paragraph","text":[{"type":"url","text":["site"],"url":"https://example.com"}," and main.go (/src/main.go)"]}]`},
		// None of these may load something, call a person or show a button.
		{"what acts by itself", "**x** ![p](https://example.com/p.png) [you](tg://user?id=7) <tg-button type=\"url\">b</tg-button>", `[{"type":"paragraph","text":[{"type":"bold","text":["x"]}," p (https://example.com/p.png) you (tg://user?id=7) <tg-button type=\"url\">b</tg-button>"]}]`},
	} {
		var b strings.Builder
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(telegramBlocks(c.text)); err != nil {
			t.Fatal(err)
		}
		var got, want any
		if json.Unmarshal([]byte(b.String()), &got) != nil || json.Unmarshal([]byte(strings.NewReplacer("\n", `\n`, "\t", `\t`).Replace(c.want)), &want) != nil {
			t.Fatalf("%s: %s", c.name, b.String())
		}
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		if string(g) != string(w) {
			t.Errorf("%s:\n got %s\nwant %s", c.name, g, w)
		}
	}
}

func TestDiscordMarkdown(t *testing.T) {
	for _, c := range []struct{ name, text, want string }{
		{"as it is", "# A\n### B\n**c** `d`\n\n- e", "# A\n### B\n**c** `d`\n\n- e"},
		{"small headings", "#### A\nb\n###### C", "### A\nb\n### C"},
		{"table", "Before\n\n| Name | Size |\n|---|--:|\n| 日本 | 10 |\n| **b** | 5 |\n\nAfter", "Before\n\n```\nName  Size\n----  ----\n日本    10\nb        5\n```\n\nAfter"},
		{"table right after words", "Before\n| A | B |\n|---|---|\n| 1 | 2 |", "Before\n```\nA  B\n-  -\n1  2\n```"},
		{"table without rows", "| A |\n|---|\n\nAfter", "```\nA\n-\n```\n\nAfter"},
		{"table that would end its own block", "| A |\n|---|\n| ``` |", "| A |\n|---|\n| ``` |"},
		{"in code", "```\n#### A\n| A |\n|---|\n```", "```\n#### A\n| A |\n|---|\n```"},
	} {
		if got := discordMarkdown(c.text); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

func TestAsMarkdown(t *testing.T) {
	const nothing = ""
	for _, c := range []struct{ name, text, feishu, dingtalk string }{
		{"words", "a\nb", nothing, nothing},
		{"lines", "**a**\nb\n\nc", "**a**  \nb\n\nc", "**a**  \nb\n\nc"},
		{"list and quote", "- a\n  - *b*\n\n> c\n> d", "- a\n  - *b*\n\n> c  \n> d", "- a\n  - *b*\n\n> c  \n> d"},
		{"code", "```go\na\nb\n```", "```go\na\nb\n```", nothing},
		{"word of code", "run `ls -l`", "run `ls -l`", "run `ls -l`"},
		{"word of code with a star", "run `ls *`", "run `ls *`", nothing},
		{"table", "| a |\n|---|\n| b |", "| a |\n|---|\n| b |", nothing},
		{"table of one column", "Name\n:--\nKaji", "Name\n:--\nKaji", nothing},
		{"struck", "~~a~~", "~~a~~", nothing},
		{"link", "[a](https://example.com)", "[a](https://example.com)", "[a](https://example.com)"},
		{"link into an app", "**a** [b](dtmd://dingtalkclient/sendMessage?content=yes)", nothing, nothing},
		{"picture", "**a** ![b](https://example.com/b.png)", nothing, nothing},
		{"HTML", "**a** <font color=red>b</font>", nothing, nothing},
		{"underlined heading", "a\n---\n\nb", nothing, nothing},
	} {
		got, _ := asMarkdown(c.text, func(ast.Node, []byte) bool { return true })
		if got != c.feishu {
			t.Errorf("%s for Feishu: %q, want %q", c.name, got, c.feishu)
		}
		if got, _ = asMarkdown(c.text, dingtalkShows); got != c.dingtalk {
			t.Errorf("%s for DingTalk: %q, want %q", c.name, got, c.dingtalk)
		}
	}
	if got := firstWords("\n# All **good**\n\nmore", 8); got != "All good" {
		t.Errorf("first words = %q", got)
	}
}

func TestSplitMarkdownKeepsCodeTogether(t *testing.T) {
	text := "Look:\n```go\n" + strings.Repeat("\tcall(1, 2, 3)\n", 60) + "```\nDone, and " + strings.Repeat("more words ", 40)
	parts := splitMarkdown(text, 500)
	if len(parts) < 3 {
		t.Fatalf("%d parts", len(parts))
	}
	calls := 0
	for i, p := range parts {
		if n := unitsEnd(p, 500); n < len(p) {
			t.Errorf("part %d has %d characters", i, len(p))
		}
		if strings.Count(p, fence)%2 != 0 {
			t.Errorf("part %d has an open code block: %q", i, p)
		}
		calls += strings.Count(p, "\n\tcall(1, 2, 3)")
	}
	if !strings.HasPrefix(parts[1], "```go\n\tcall") || calls != 60 {
		t.Errorf("second part begins with %q, %d of 60 lines whole", parts[1][:20], calls)
	}
}
