//go:build !js

package store

import (
	"maps"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTaskPullRequestsOutliveTheDaemon(t *testing.T) {
	home := t.TempDir()
	s, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	open := protocol.TaskPullRequest{URL: "https://github.com/acme/app/pull/1", Number: 1, State: "open"}
	lost := protocol.TaskPullRequest{URL: "https://github.com/acme/app/pull/2", Number: 2, Failure: protocol.ForgeFailureNotFound}
	if err := s.SaveTaskPullRequests([]protocol.TaskPullRequest{open, lost}); err != nil {
		t.Fatal(err)
	}
	open.State, open.MergeCommit = "merged", "abc"
	if err := s.SaveTaskPullRequests([]protocol.TaskPullRequest{open}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(home); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.TaskPullRequests()
	if want := map[string]protocol.TaskPullRequest{open.URL: open, lost.URL: lost}; err != nil || !maps.Equal(got, want) {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
}
