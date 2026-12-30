package workspace

import (
	"strings"
	"testing"
)

func TestMergeConsoleKeepsTheOrderOfTime(t *testing.T) {
	own := []ConsoleLine{{Text: "> 1+1", At: 20}, {Text: "2", At: 20}}
	page := []ConsoleLine{{Text: "loaded", At: 10}, {Text: "failed", At: 30}}
	if got := consoleWords(MergeConsole(own, page)); got != "loaded\n> 1+1\n2\nfailed" {
		t.Fatalf("lines = %q", got)
	}
	if own[0].Text != "> 1+1" || page[1].Text != "failed" {
		t.Fatal("the lines they came from changed")
	}
}

// consoleWords is lines as one text.
func consoleWords(lines []ConsoleLine) string {
	words := make([]string, len(lines))
	for i, l := range lines {
		words[i] = l.Text
	}
	return strings.Join(words, "\n")
}

func TestMergeConsoleIsStableAndSortsWhatIsNot(t *testing.T) {
	// mergeConsole stability & unsorted fallback.
	words := func(lines []ConsoleLine) string {
		var texts []string
		for _, l := range lines {
			texts = append(texts, l.Text)
		}
		return strings.Join(texts, "\n")
	}
	own := []ConsoleLine{{Text: "o1", At: 10}, {Text: "o2", At: 20}}
	page := []ConsoleLine{{Text: "p1", At: 10}, {Text: "p2", At: 15}}
	if got := words(MergeConsole(own, page)); got != "o1\np1\np2\no2" {
		t.Fatalf("mergeConsole stable = %q, want o1\\np1\\np2\\no2", got)
	}
	unsorted := []ConsoleLine{{Text: "b", At: 30}, {Text: "a", At: 10}}
	if got := words(MergeConsole(nil, unsorted)); got != "a\nb" {
		t.Fatalf("mergeConsole unsorted = %q, want a\\nb", got)
	}
}
