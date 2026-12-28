package state

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
	"mvdan.cc/sh/v3/syntax"
)

// TerminalProfileLines are the profiles as Settings shows them, a line "name: command" for each. The default one is left out: it is the user's login shell.
func TerminalProfileLines(profiles []protocol.TerminalProfile) string {
	lines := make([]string, 0, len(profiles))
	for _, p := range profiles {
		if !p.Default {
			lines = append(lines, terminalProfileLine(p))
		}
	}
	return strings.Join(lines, "\n")
}

func terminalProfileLine(p protocol.TerminalProfile) string {
	var line strings.Builder
	line.WriteString(cmp.Or(p.Name, p.ID))
	line.WriteByte(':')
	if p.Shell == "" {
		return line.String()
	}
	for _, word := range append([]string{p.Shell}, p.Args...) {
		// A leading ~ has to stay outside the quotes to mean the home directory.
		home, rest := "", word
		if after, ok := strings.CutPrefix(word, "~/"); ok {
			home, rest = "~/", after
		}
		if quoted, err := syntax.Quote(rest, syntax.LangPOSIX); err == nil && !(home != "" && rest == "") {
			rest = quoted
		}
		line.WriteString(" " + home + rest)
	}
	return line.String()
}

// ParseTerminalProfiles is the reverse of TerminalProfileLines over the profiles there are: one that keeps its name keeps its ID and its variables, and an unchanged line changes nothing. The error is the line that is not a profile.
func ParseTerminalProfiles(text string, current []protocol.TerminalProfile) ([]protocol.TerminalProfile, error) {
	var next, others []protocol.TerminalProfile
	for _, p := range current {
		if p.Default {
			next = append(next, p)
		} else {
			others = append(others, p)
		}
	}
	take := func(match func(protocol.TerminalProfile) bool) (protocol.TerminalProfile, bool) {
		i := slices.IndexFunc(others, match)
		if i < 0 {
			return protocol.TerminalProfile{}, false
		}
		p := others[i]
		others = slices.Delete(others, i, i+1)
		return p, true
	}
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if p, ok := take(func(p protocol.TerminalProfile) bool { return terminalProfileLine(p) == line }); ok {
			next = append(next, p)
			continue
		}
		name, command, _ := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		shell, args, err := ParseCustomACPCommand(command)
		if err != nil || name == "" {
			return nil, errors.New(line)
		}
		p, ok := take(func(p protocol.TerminalProfile) bool { return cmp.Or(p.Name, p.ID) == name })
		if !ok {
			p.ID = uuid.NewString()
		}
		p.Name, p.Shell, p.Args = name, shell, args
		next = append(next, p)
	}
	return next, nil
}
