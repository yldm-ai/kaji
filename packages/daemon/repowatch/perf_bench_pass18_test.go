//go:build !js

package repowatch

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkWatcherPulls_100(b *testing.B) {
	w := &Watcher{repos: make(map[string]*repo, 4)}
	now := time.Now().UTC()
	mergeable := true
	behind := false
	for rIdx := range 4 {
		r := &repo{
			Name:   fmt.Sprintf("acme/repo-%d", rIdx),
			ReadAt: now,
			Pulls:  make(map[int]*pull, 25),
		}
		for pIdx := range 25 {
			r.Pulls[pIdx+1] = &pull{
				HookPullRequest: protocol.HookPullRequest{
					ChangeRequestRef: protocol.ChangeRequestRef{
						Host:        gitHubHost,
						ProjectPath: r.Name,
						Number:      pIdx + 1,
					},
					State: stateOpen,
					Title: fmt.Sprintf("PR #%d", pIdx+1),
				},
				RunsETag:       "etag-1",
				Settled:        true,
				Mergeable:      &mergeable,
				Behind:         &behind,
				FailedRuns:     []failedCheck{{Name: "unit-test"}},
				FailedStatuses: []failedCheck{{Name: "lint"}},
			}
		}
		w.repos[r.Name] = r
	}
	b.ReportAllocs()
	for b.Loop() {
		got := w.Pulls()
		if len(got) != 100 {
			b.Fatalf("len=%d", len(got))
		}
	}
}

func BenchmarkWatcherSaveAndLoad(b *testing.B) {
	dir := b.TempDir()
	file := filepath.Join(dir, "state.json")
	w := &Watcher{
		deps:  Deps{File: file, Logf: func(string, ...any) {}},
		repos: make(map[string]*repo, 4),
	}
	now := time.Now().UTC()
	for rIdx := range 4 {
		r := &repo{
			Name:   fmt.Sprintf("acme/repo-%d", rIdx),
			ReadAt: now,
			UsedAt: now,
			Pulls:  make(map[int]*pull, 20),
		}
		for pIdx := range 20 {
			r.Pulls[pIdx+1] = &pull{
				HookPullRequest: protocol.HookPullRequest{
					ChangeRequestRef: protocol.ChangeRequestRef{
						Host:        gitHubHost,
						ProjectPath: r.Name,
						Number:      pIdx + 1,
					},
					State: stateOpen,
					Title: fmt.Sprintf("PR #%d", pIdx+1),
				},
				UpdatedAt:  now,
				FailedRuns: []failedCheck{{Name: "test"}},
			}
		}
		w.repos[r.Name] = r
	}
	w.saveLocked()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		loaded := New(Deps{File: file, Logf: func(string, ...any) {}})
		if len(loaded.repos) != 4 {
			b.Fatalf("repos=%d", len(loaded.repos))
		}
	}
}
