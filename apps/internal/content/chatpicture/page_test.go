package chatpicture

import (
	"strings"
	"testing"
)

func TestPageShowsMessagesAndLoadsNothing(t *testing.T) {
	page := Page([]Message{
		{User: true, Text: "Is <b>this</b> **raw**?\nYes."},
		{Text: "# Answer\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n<script>alert(1)</script>\n\n[go](javascript:alert(1)) ![pic](https://example.com/p.png)\n\n```go\nx := 1 < 2\n```"},
	}, Theme{Background: "#101010ff", Text: "#fff"})
	for _, want := range []string{
		`<div class="user">Is &lt;b&gt;this&lt;/b&gt; **raw**?` + "\nYes.</div>",
		"<h1>Answer</h1>", "<td>1</td>", "x := 1 &lt; 2", "--bg:#101010ff;--text:#fff;", "default-src 'none'",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page has no %q:\n%s", want, page)
		}
	}
	for _, bad := range []string{"<script", "javascript:"} {
		if strings.Contains(page, bad) {
			t.Errorf("the page has %q:\n%s", bad, page)
		}
	}
}
