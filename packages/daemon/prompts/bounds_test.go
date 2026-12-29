//go:build !js

package prompts

import (
	"context"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func renderBody(body string) (string, error) {
	return Render(protocol.SavedPrompt{Name: "p", Body: body, Fields: []protocol.PromptField{{Name: "a", Default: "v"}, {Name: "b"}, {Name: "yes", Type: protocol.PromptFieldBool, Default: "true"}}}, nil, map[string]string{protocol.PromptVarBranch: "main"})
}

// TestATemplateThatNeverEnds renders templates that raymond follows until the stack is full, which ends the process: without the check the first of them ends this test.
func TestATemplateThatNeverEnds(t *testing.T) {
	for _, body := range []string{
		"{{#if a}}{{if a}}{{/if}}",
		"{{#if a}}{{equal a a}}{{/if}}",
		"{{#if a}}{{#if yes}}{{{if yes}}}{{/if}}{{/if}}",
		"{{#if b}}{{else}}{{if b}}{{/if}}",
		"{{^b}}{{unless a}}{{/b}}",
		"{{#each @root}}{{with a}}{{/each}}",
		"{{#if a}}{{lookup (equal a a) \"b\"}}{{/if}}",
		"{{#if a}}{{lookup a (if a)}}{{/if}}",
		"{{#if a}}{{lookup a \"b\" c=(if a)}}{{/if}}",
		"{{#if a}}{{> (if a)}}{{/if}}",
		"{{#if a}}{{> x c=(if a)}}{{/if}}",
	} {
		if out, err := renderBody(body); err == nil || !strings.Contains(err.Error(), "needs a block of its own") {
			t.Errorf("%s renders %q, error %v", body, out, err)
		}
	}
	_, err := renderBody("One\n{{#if a}}\n{{if yes}}\n{{/if}}")
	if want := "prompt p: line 3: {{if …}} inside a block needs a block of its own: {{#if …}}…{{/if}}"; err == nil || err.Error() != want {
		t.Errorf("error = %v, want %s", err, want)
	}
}

// TestAWrongHelperIsAnError renders helpers whose values the library reads through a nil pointer, a panic it lets through.
func TestAWrongHelperIsAnError(t *testing.T) {
	for _, body := range []string{"{{#if not draft}}x{{/if}}", "{{#with a missing}}x{{/with}}", "{{#each @root missing}}x{{/each}}", "{{lookup @root \"a\" missing}}"} {
		if out, err := renderBody(body); err == nil {
			t.Errorf("%s renders %q", body, out)
		}
	}
}

// TestATemplateThatRepeats renders short templates whose work grows with every level: each doubles, or multiplies by the number of values, what is in it.
func TestATemplateThatRepeats(t *testing.T) {
	for name, body := range map[string]string{
		"parentheses": strings.Repeat("{{#if (if a)}}", 40) + "x" + strings.Repeat("{{/if}}", 40),
		"named":       strings.Repeat("{{#if a c=(if a)}}", 40) + "x" + strings.Repeat("{{/if}}", 40),
		"each":        strings.Repeat("{{#each @root}}", 30) + "x" + strings.Repeat("{{/each}}", 30),
		"other half":  strings.Repeat("{{#unless (if a)}}y{{else}}", 40) + "x" + strings.Repeat("{{/unless}}", 40),
	} {
		start := time.Now()
		if out, err := renderBody(body); err == nil || !strings.Contains(err.Error(), "repeats its parts too often") {
			t.Errorf("%s: renders %d characters, error %v", name, len(out), err)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%s: took %s", name, d)
		}
	}
}

func TestTemplatesWithHelpersStillRender(t *testing.T) {
	for body, want := range map[string]string{
		`{{#if (equal a "v")}}same{{else}}other{{/if}}`:                         "same",
		`{{#if (equal a "w")}}same{{else}}other{{/if}}`:                         "other",
		`{{#equal a "v"}}same{{/equal}}`:                                        "same",
		`{{#with a}}<{{this}}>{{/with}}`:                                        "<v>",
		`{{#each @root}}.{{/each}}`:                                             "....",
		`{{lookup @root "a"}} {{#if a}}{{lookup @root "branch"}}{{/if}}`:        "v main",
		`{{[a]}} {{#if [b]}}yes{{else}}{{[branch]}}{{/if}}`:                     "v main",
		`<{{equal a a}}>`:                                                       "<>",
		strings.Repeat("{{#if a}}", 200) + "x" + strings.Repeat("{{/if}}", 200): "x",
	} {
		if got, err := renderBody(body); err != nil || got != want {
			t.Errorf("%.60s renders %q, error %v, want %q", body, got, err, want)
		}
	}
}

// TestAnyTemplateEnds renders templates put together at random from all the language has.
func TestAnyTemplateEnds(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	pick := func(s ...string) string { return s[r.IntN(len(s))] }
	var value func(depth int) string
	value = func(depth int) string {
		if depth < 3 && r.IntN(4) == 0 {
			call := "(" + pick("if", "unless", "with", "each", "equal", "lookup", "log", "a")
			for range r.IntN(3) {
				call += " " + value(depth+1)
			}
			return call + ")"
		}
		return pick("a", "b", "yes", "this", ".", "..", "../a", "@root", "@key", "@index", "@root.a", "@../key", "[a]", "a.b", `"a"`, "1", "true", "null", "if", "p")
	}
	var text func(depth int) string
	text = func(depth int) string {
		var b strings.Builder
		for range 1 + r.IntN(4) {
			switch k := r.IntN(12); {
			case k < 2 || depth > 4 && k > 4:
				b.WriteString(pick(" x\n", "é", "}}", "{", "\\{{a}}", "{{! c }}", "{{!-- d --}}"))
			case k < 5:
				open, end := pick("{{", "{{~", "{{{", "{{&"), "}}"
				if open == "{{{" {
					end = "}}}"
				}
				b.WriteString(open + pick("a", "b", "if a", "equal a a", "lookup", "log", "each", value(0), "a "+value(0), "lookup "+value(0)+" "+value(0)) + end)
			case k == 5:
				b.WriteString(pick("{{", "{{#if a}}", "{{/if}}", "{{else}}", "{{> x}}", "{{> ("+pick("if", "equal")+" a)}}", "{{{{if a}}}} {{b}} {{{{/if}}}}", "{{^}}"))
			default:
				name := pick("if", "if", "unless", "with", "each", "each", "equal", "a", "b", "lookup", "log")
				head := name + " " + value(0)
				if name == "a" || name == "b" {
					head = name
				}
				if name == "equal" || name == "lookup" {
					head += " " + value(0)
				}
				head += pick("", "", " x="+value(0), " includeZero=true", " as |p|", " as |p q|")
				b.WriteString("{{#" + head + "}}" + text(depth+1) + pick("", "{{else}}"+text(depth+1), "{{else if "+value(0)+"}}"+text(depth+1)) + "{{/" + name + "}}")
			}
		}
		return b.String()
	}
	rendered := 0
	var slowest time.Duration
	for range 4000 {
		body := text(0)
		start := time.Now()
		if _, err := renderBody(body); err == nil {
			rendered++
		}
		if d := time.Since(start); d > slowest {
			slowest = d
			if d > 5*time.Second {
				t.Fatalf("%q took %s", body, d)
			}
		}
	}
	t.Logf("%d of 4000 rendered, the slowest took %s", rendered, slowest)
	if rendered < 200 {
		t.Fatalf("only %d of 4000 templates rendered, so most of the language was not tried", rendered)
	}
}

// TestLibraryRefusesATemplateThatNeverEnds saves such a prompt, and reads one from the files of a repository, where nobody has saved it.
func TestLibraryRefusesATemplateThatNeverEnds(t *testing.T) {
	lib, st, _ := newTestLibrary(t)
	repo := t.TempDir()
	dir := filepath.Join(repo, ".kaji", "prompts")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "review.md"), []byte("{{#if selection}}{{if selection}}{{/if}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-1", Cwd: repo, Kind: protocol.WorkspaceKindDirectory, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Save(protocol.SavedPrompt{Name: "loop", Body: "{{#if branch}}{{if branch}}{{/if}}"}); err == nil || !strings.Contains(err.Error(), "needs a block of its own") {
		t.Fatalf("saved, error %v", err)
	}
	if _, err := lib.Render(context.Background(), protocol.PromptRenderRequest{WorkspaceID: ws.ID, Name: "review", Selection: "x"}); err == nil || !strings.Contains(err.Error(), "needs a block of its own") {
		t.Fatalf("rendered, error %v", err)
	}
}

// The parser of the library leaves a goroutine behind for each template it gives up on. A broken prompt is parsed each time it is listed, saved or rendered.
func TestABrokenTemplateIsParsedOnce(t *testing.T) {
	body := "{{#if draft}}draft{{/unless}} " + t.Name() + strings.Repeat(" {{title}} text", 20)
	p := protocol.SavedPrompt{Name: "broken", Body: body}
	before := runtime.NumGoroutine()
	var first error
	for range 100 {
		_, err := cachedTemplate(body)
		if err == nil {
			t.Fatal("the template parsed")
		}
		if first == nil {
			first = err
		} else if err.Error() != first.Error() {
			t.Fatalf("the error changed from %q to %q", first, err)
		}
		if err := check(p); err != nil {
			t.Fatal(err)
		}
	}
	if after := runtime.NumGoroutine(); after > before+5 {
		t.Fatalf("%d goroutines, %d before", after, before)
	}
}
