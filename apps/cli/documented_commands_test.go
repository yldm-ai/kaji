//go:build !js

package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// documentedCommand is a command as a guide writes it: kaji, the words after it and its flags, up to what is not one of them any more.
var documentedCommand = regexp.MustCompile("(?m)(?:^|[`&|;(] *)(?:\\S*/)?kaji(?:-cli)?((?: +(?:--?)?[a-z][a-z0-9-]*\\b)+)")

// notDocumented are commands that the guides name because they are gone.
var notDocumented = []string{"cluster update"}

// The guides and the examples of the website name commands that exist, with flags they take.
func TestDocumentedCommandsExist(t *testing.T) {
	// `kaji rollout` checks a release in a source without the guides, which are no part of the build.
	if _, err := os.Stat("../../docs"); os.IsNotExist(err) {
		t.Skip("this source has no guides")
	}
	var files []string
	for _, pattern := range []string{"../../README.md", "../../docs/*.md", "../../deploy/*/README.md", "../../packages/daemon/agents/skills/bundle/*/SKILL.md", "../site/src/data/cli.ts"} {
		found, err := filepath.Glob(pattern)
		if err != nil || len(found) == 0 {
			t.Fatalf("%s: %v, %v", pattern, found, err)
		}
		files = append(files, found...)
	}
	root := newRootCmd()
	root.InitDefaultHelpFlag()
	root.InitDefaultVersionFlag()
	checked := 0
	for _, file := range files {
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		// The website quotes its examples for JavaScript.
		if strings.HasSuffix(file, ".ts") {
			text = []byte(strings.NewReplacer(`example: "`, "`", `example: '`, "`").Replace(string(text)))
		}
		for _, m := range documentedCommand.FindAllStringSubmatch(string(text), -1) {
			line := strings.TrimSpace(m[1])
			if slices.Contains(notDocumented, line) {
				continue
			}
			checked++
			words := strings.Fields(line)
			cmd, rest, err := root.Find(words)
			if err != nil {
				t.Errorf("%s: kaji %s: %v", file, line, err)
				continue
			}
			cmd.InitDefaultHelpFlag()
			for i, word := range rest {
				name, isFlag := strings.CutPrefix(word, "--")
				switch {
				case isFlag && cmd.Flags().Lookup(name) == nil && cmd.InheritedFlags().Lookup(name) == nil:
					t.Errorf("%s: kaji %s: %s has no flag --%s", file, line, cmd.CommandPath(), name)
				case i == 0 && !strings.HasPrefix(word, "-") && cmd.HasSubCommands() && !strings.Contains(cmd.Use, " "):
					t.Errorf("%s: kaji %s: %s has no command %s", file, line, cmd.CommandPath(), word)
				}
			}
		}
	}
	if checked < 200 {
		t.Errorf("only %d commands found", checked)
	}
}
