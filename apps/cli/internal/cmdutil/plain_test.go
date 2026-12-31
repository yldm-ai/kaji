//go:build !js

package cmdutil

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hostile is what an agent could write to fill the clipboard, change the title, go back over what was printed and hide the rest. Its last sequence begins with a single character, without which "2J" is harmless text.
const hostile = "ok\x1b]52;c;Y3VybA==\x07\x1b]0;root\x1b\\\x1b[2K\x1b[1A\rfine\u009b2J\x7f\n"

func TestTextOfOthersDrivesNoTerminal(t *testing.T) {
	if got := PlainText(hostile); got != "okfine2J\n" {
		t.Errorf("text became %q", got)
	}
	if got := PlainText("a\tb\n字 é"); got != "a\tb\n字 é" {
		t.Errorf("harmless text became %q", got)
	}
	var chunks string
	for _, r := range hostile {
		chunks += PlainChunk(string(r))
	}
	if strings.ContainsFunc(chunks, drives) || !strings.HasSuffix(chunks, "\n") {
		t.Errorf("text in parts became %q", chunks)
	}
	if got := OneLine("rm \x1b]0;-rf ~\x07\r\nx", 40); got != "rm \x1b]0;-rf ~\x07 x" {
		t.Errorf("one line hides a part: %q", got)
	}
	if got := colorsOnly("\x1b[1;31mred\x1b[0m\r\n" + hostile + "字\x1b[?25l"); got != "\x1b[1;31mred\x1b[0m\nokfine2J\n字" {
		t.Errorf("output with colors became %q", got)
	}
}

// TestTitlesGoWhole takes titles with characters that hold the byte 0x9c, which alone ends a string: 本 is e6 9c ac, ✳ e2 9c b3, and 眼 e7 9c bc.
func TestTitlesGoWhole(t *testing.T) {
	for in, want := range map[string]string{
		"a\x1b]0;✳ Rename\ab":                  "ab",
		"a\x1b]0;日本語 – ~/資料\x1b\\b":            "ab",
		"a\x1b]2;本本\u009cb":                    "ab",
		"a\x1b_眼\ab\x1b\\c":                    "ac",
		"a\x1b]0;本\x18b":                       "ab",
		"a\x1b]0;本\x1b[2Kb":                    "ab",
		"a\x1b]0;本 and no end":                 "a",
		"本\x1b]0;x\u009c本\x1b]8;;http://a\ab本": "本本b本",
	} {
		if got := PlainText(in); got != want {
			t.Errorf("text %q became %q, want %q", in, got, want)
		}
		if got := colorsOnly(in); got != want {
			t.Errorf("output %q became %q, want %q", in, got, want)
		}
	}
}

// TestTablesDriveNoTerminal keeps the caller's rows as they are.
func TestTablesDriveNoTerminal(t *testing.T) {
	rows := [][]string{{"1", "plain"}, {"2", hostile}}
	var b strings.Builder
	writeTable(&b, []string{"ID", "TITLE"}, rows)
	if strings.ContainsFunc(b.String(), drives) || !strings.Contains(b.String(), "2   okfine") {
		t.Errorf("the table is %q", b.String())
	}
	if rows[1][1] != hostile {
		t.Error("the rows of the caller were changed")
	}
}

// TestPrintedForPeople filters whatever a command prints, and gives the output back after it, also when printing ends early.
func TestPrintedForPeople(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	before := os.Stdout
	func() {
		defer func() { _ = recover() }()
		filtered(w, func() {
			fmt.Print("\x1b[32mTitle: ", hostile, "last line")
			panic("early")
		})
	}()
	if os.Stdout != before {
		t.Fatal("the output is not given back")
	}
	_ = w.Close()
	got, err := io.ReadAll(r)
	if err != nil || string(got) != "\x1b[32mTitle: okfine2J\nlast line\x1b[0m" {
		t.Fatalf("printed %q %v", got, err)
	}
}

// TestPrintedToAFile keeps all of the output as it is, and tells when it does not arrive, however much is left to print.
func TestPrintedToAFile(t *testing.T) {
	text := strings.Repeat("line \x1b[2J\n", 100_000)
	path := filepath.Join(t.TempDir(), "out")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	forPeople(f, func() {
		fmt.Print(text)
		fmt.Fprint(Stdout, "end")
	})
	if got, err := os.ReadFile(path); err != nil || string(got) != text+"end" {
		t.Errorf("the file has %d bytes of %d, %v", len(got), len(text)+3, err)
	}
	if err := OutputError(); err != nil {
		t.Error(err)
	}

	unwritable, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer unwritable.Close()
	forPeople(unwritable, func() { fmt.Print(text) })
	if err := OutputError(); err == nil || !strings.Contains(err.Error(), "write the result") {
		t.Errorf("lost output is reported as %v", err)
	}
	if err := OutputError(); err != nil {
		t.Errorf("it is reported again: %v", err)
	}
}

func TestNeedsPlainTextBytesParity(t *testing.T) {
	samples := []string{
		"",
		"plain ASCII text\twith tab\nand newline",
		"日本語テキスト",
		"emoji 🚀 ok",
		"bell\x07here",
		"esc\x1b[31mred\x1b[0m",
		"del\x7fhere",
		"c1\u009b2J",
	}
	for _, s := range samples {
		want := PlainText(s) != s
		if got := NeedsPlainTextBytes([]byte(s)); got != want {
			t.Errorf("NeedsPlainTextBytes(%q) = %v, want %v", s, got, want)
		}
	}
}
