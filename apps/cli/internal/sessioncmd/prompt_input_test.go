package sessioncmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadPromptInput(t *testing.T) {
	file := filepath.Join(t.TempDir(), "prompt.md")
	if err := os.WriteFile(file, []byte("from a file"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name         string
		in           string
		args         []string
		prompt, file string
		attached     bool
		want, fails  string
	}{
		{name: "arguments", in: "not asked for", args: []string{"fix", "it"}, want: "fix it"},
		{name: "a dash inside", args: []string{"a", "-", "b"}, want: "a - b"},
		{name: "input alone", in: "all of it\n", args: []string{"-"}, want: "all of it\n"},
		{name: "input behind the arguments", in: "+ a line", args: []string{"Review this", "-"}, want: "Review this\n\n+ a line"},
		{name: "input behind a file", in: "+ a line", args: []string{"-"}, file: file, want: "from a file\n\n+ a line"},
		{name: "input as the file", in: "piped", file: "-", want: "piped"},
		{name: "a file", file: file, want: "from a file"},
		{name: "files to look at", attached: true},
		{name: "nothing", fails: "provide exactly one"},
		{name: "two sources", args: []string{"a"}, prompt: "b", fails: "provide exactly one"},
		{name: "input twice", in: "x", args: []string{"-"}, file: "-", fails: "only once"},
		{name: "empty input", in: " \n", args: []string{"Review this", "-"}, fails: "standard input is empty"},
		{name: "an empty file", in: "\n", file: "-", fails: "message is empty"},
		{name: "no text", in: "a\xff\xfe", args: []string{"-"}, fails: "not UTF-8"},
		{name: "too much", in: strings.Repeat("x", stdinPromptLimit+1), args: []string{"-"}, fails: "larger than 1 MB"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := readPromptInput(strings.NewReader(c.in), c.args, c.prompt, c.file, c.attached)
			if c.fails != "" {
				if err == nil || !strings.Contains(err.Error(), c.fails) {
					t.Fatalf("err = %v, want %q", err, c.fails)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("message = %q, %v, want %q", got, err, c.want)
			}
		})
	}
}
