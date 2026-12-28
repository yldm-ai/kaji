//go:build !js

package prompts

import (
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestALongValueIsNotWrittenOver renders templates that write a long value many times, each of which is refused in the end.
func TestALongValueIsNotWrittenOver(t *testing.T) {
	const uses = 200
	long := strings.Repeat("word ", 200_000)
	for name, body := range map[string]string{
		"a field":                    strings.Repeat("{{a}}", uses),
		"a variable":                 strings.Repeat("{{branch}}", uses),
		"a field beside helpers":     "{{#with b}}{{/with}}" + strings.Repeat("{{a}}", uses),
		"a variable beside helpers":  "{{#with b}}{{/with}}" + strings.Repeat("{{branch}}", uses),
		"a value with a wide middle": strings.Repeat("{{b}}", uses),
		"a value after wide space":   strings.Repeat("{{selection}}", uses),
		"a value before wide space":  "{{#with b}}{{/with}}" + strings.Repeat("{{workspace}}", uses),
	} {
		p := protocol.SavedPrompt{Name: "p", Body: body, Fields: []protocol.PromptField{{Name: "a"}, {Name: "b"}}}
		space := strings.Repeat(" ", len(long))
		values := map[string]string{"a": long, "b": "x" + space + "x"}
		// Only fields lose the space around them before.
		vars := map[string]string{protocol.PromptVarBranch: long, protocol.PromptVarSelection: space + "x", protocol.PromptVarWorkspace: "x" + space}
		// Reading the template takes memory of its own, so it is read before.
		if _, err := Render(p, nil, nil); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		out, err := Render(p, values, vars)
		runtime.ReadMemStats(&after)
		if err == nil || !strings.Contains(err.Error(), "more than 10000 characters") {
			t.Errorf("%s: renders %d characters, error %v", name, len(out), err)
		}
		// Written in full, the values take a gigabyte.
		used := after.TotalAlloc - before.TotalAlloc
		t.Logf("%s: took %d MB", name, used>>20)
		if used > 128<<20 {
			t.Errorf("%s: took %d MB", name, used>>20)
		}
	}
}

// TestALongValueThatIsOnlyAskedFor renders templates that ask whether there is a long value, and that write one of the most characters a prompt has.
func TestALongValueThatIsOnlyAskedFor(t *testing.T) {
	most := strings.Repeat("界", protocol.PromptBodyMaxChars)
	for _, c := range []struct{ body, value, want string }{
		{"{{#if a}}yes{{/if}}", strings.Repeat("x", 1<<20), "yes"},
		{"{{#with b}}{{/with}}{{#if a}}yes{{/if}}", strings.Repeat("x", 1<<20), "yes"},
		{"{{a}}", most, most},
		{"{{#with b}}{{/with}}{{a}}", most, most},
		{"{{selection}}", strings.Repeat(" ", 1<<20) + "x", "x"},
		{"{{#with b}}{{/with}}{{selection}}", "x" + strings.Repeat("\n", 1<<20), "x"},
	} {
		p := protocol.SavedPrompt{Name: "p", Body: c.body, Fields: []protocol.PromptField{{Name: "a"}, {Name: "b"}}}
		if got, err := Render(p, map[string]string{"a": c.value}, map[string]string{protocol.PromptVarSelection: c.value}); err != nil || got != c.want {
			t.Errorf("%s renders %d characters, error %v", c.body, len(got), err)
		}
	}
}
