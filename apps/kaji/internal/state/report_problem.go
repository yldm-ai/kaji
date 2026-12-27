package state

import (
	"fmt"
	"net/url"
	"runtime"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// ProblemPage is where Kaji's problems are collected, in public.
const ProblemPage = "https://github.com/yldm-ai/kaji/issues/new"

// ReportProblem opens a new issue in the system's browser with the versions filled in. Nothing is sent: the user writes the rest and submits it there.
func (s *AppState) ReportProblem() {
	s.Scope.OpenURL(s.ProblemURL(), nil)
}

// ProblemURL is the page of a new issue about this app. It names versions and platforms only: no host, account, folder or conversation.
func (s *AppState) ProblemURL() string {
	info := core.App()
	app := info.Name + " " + info.Version
	if info.Build != "" && info.Build != info.Version {
		app += " (" + info.Build + ")"
	}
	if rev := s.LocalRevision(); rev != "" {
		app += " " + rev[:min(10, len(rev))]
	}
	lines := []string{app, strings.Join(strings.Fields(runtime.GOOS+" "+s.osVersion()+" "+runtime.GOARCH), " ")}
	if srv := s.ServerInfo.GetUntracked(); srv.Version != "" {
		lines = append(lines, "daemon "+srv.Version)
	}
	body := fmt.Sprintf("### What happened\n\n\n\n### What you expected\n\n\n\n### Steps to see it again\n\n1. \n\n### Versions\n\n- %s\n", strings.Join(lines, "\n- "))
	return ProblemPage + "?" + url.Values{"body": {body}}.Encode()
}

func (s *AppState) osVersion() string {
	var v core.OSVersion
	s.Scope.Untrack(func() { v = s.Scope.Env().OSVersion() })
	if v == (core.OSVersion{}) {
		return ""
	}
	return v.String()
}
