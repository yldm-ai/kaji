package browserauto

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPageAsMarkdown(t *testing.T) {
	page := Page{HTML: `<div><h1>Guide</h1><p>Read <a href="https://example.com/a">this</a> and <strong>that</strong>.</p>
<ul><li>one<ul><li>inner</li></ul></li><li>two</li></ul>
<table><thead><tr><th>Name</th><th>Size</th></tr></thead><tbody><tr><td>a|b</td><td>1</td></tr></tbody></table>
<pre><code class="language-go">func main() {


	run()
}</code></pre><p><del>old</del></p><img src="https://example.com/p.png" alt="A plan"></div>`}
	md, err := page.Markdown()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# Guide", "[this](https://example.com/a)", "**that**", "- one", "  - inner", "| Name", `a\|b`, "```go\nfunc main() {\n\n\n\trun()\n}\n```", "~~old~~", "![A plan](https://example.com/p.png)"} {
		if !strings.Contains(md, want) {
			t.Errorf("the Markdown lacks %q", want)
		}
	}
	if t.Failed() {
		t.Log(md)
	}
}

func TestMarkdownInParts(t *testing.T) {
	line := strings.Repeat("語", 99) + "\n"
	md := strings.Repeat(line, 1000)
	var all strings.Builder
	offset, parts := 0, 0
	for {
		part, length, next := MarkdownPart(md, offset)
		if length != 100_000 {
			t.Fatalf("length = %d", length)
		}
		if n := len([]rune(part)); n > protocol.BrowserReadMaxChars || !strings.HasSuffix(part, "\n") {
			t.Fatalf("part %d has %d characters and does not end with a line", parts, n)
		}
		all.WriteString(part)
		parts++
		if next == 0 {
			break
		}
		offset = next
	}
	if all.String() != md || parts != 3 {
		t.Fatalf("%d parts do not make up the text", parts)
	}
	if part, _, next := MarkdownPart("short", 10); part != "" || next != 0 {
		t.Fatalf("behind the end there is %q, next %d", part, next)
	}
}

// runtimePage is as much of a page as RuntimeScript needs. asked holds the questions that reached the user, and clock is the page's time.
const runtimePage = `
const asked = []; let clock = 1000;
const performance = { now: () => clock };
const window = {
  setTimeout: () => 0, getComputedStyle: () => ({ colorScheme: 'light' }), matchMedia: () => ({ matches: false, addEventListener() {} }), addEventListener() {},
  alert: (m) => { asked.push(m); }, confirm: (m) => { asked.push(m); return 'user'; }, prompt: (m) => { asked.push(m); return 'user'; },
};
window.top = null;
const document = { addEventListener() {}, documentElement: {}, querySelector: () => null };
`

// A confirm or prompt gets the answer given ahead once, a late one shortly after the command too, and the user's own later ones are asked as usual.
func TestDialogsAreAnsweredAhead(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node runs the script")
	}
	begin, end := BeginCommandScript+";", EndCommandScript+";"
	script := runtimePage + RuntimeScript + ";const got = [];" +
		begin + "got.push(window.confirm('a'));" + end + // dismissed
		begin + AnswerDialogScript(true, "") + ";" + end +
		"got.push(window.confirm('b'));" + // the user's own click between the two commands
		begin + "got.push(window.confirm('c'), window.confirm('d'));" + end +
		begin + AnswerDialogScript(true, `it's "me"`) + ";" + end + begin + "got.push(window.prompt('e', 'x'));" + end +
		begin + AnswerDialogScript(true, "") + ";" + end + begin + "got.push(window.prompt('f', 'x'));" + end +
		begin + AnswerDialogScript(true, "") + ";" + end + begin + end + "clock += 5000; got.push(window.confirm('g'));" +
		begin + AnswerDialogScript(true, "") + ";" + end + begin + end + "clock += 11000; got.push(window.confirm('h'));" +
		"process.stdout.write(JSON.stringify({ got, asked }));"
	cmd := exec.Command(node, "-")
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if want := `{"got":[false,"user",true,false,"it's \"me\"","x",true,"user"],"asked":["b","h"]}`; string(out) != want {
		t.Fatalf("got  %s\nwant %s", out, want)
	}
}
