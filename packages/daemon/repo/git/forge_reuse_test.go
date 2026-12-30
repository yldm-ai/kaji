//go:build !js

package git

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// countingGH puts a gh on the PATH that notes every call and answers with the content of the returned file, or fails with it when it starts with "fail ".
func countingGH(t *testing.T) (answer string, calls func() int) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	bin := t.TempDir()
	answer, log := filepath.Join(bin, "answer"), filepath.Join(bin, "calls")
	script := fmt.Sprintf(`#!/bin/sh
echo "$*" >> '%s'
read -r first < '%s'
case "$first" in "fail "*) echo "${first#fail }" >&2; exit 1 ;; esac
cat '%s'
`, log, answer, answer)
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return answer, func() int {
		b, _ := os.ReadFile(log)
		return strings.Count(string(b), "pr view")
	}
}

func branchRepo(t *testing.T) (dir string, git func(args ...string)) {
	t.Helper()
	dir = t.TempDir()
	git = func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@kaji.local"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s (%v)", args, out, err)
		}
	}
	git("init", "-q", "-b", "feat")
	git("commit", "-q", "--allow-empty", "-m", "one")
	return dir, git
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

const openPR = `{"number":7,"title":"t","state":"OPEN","headRefName":"feat","baseRefName":"main"}`

// Watching a checkout must not ask the forge at every look, which used up the quota of the whole account.
func TestWatchedStatusReusesTheForgeAnswer(t *testing.T) {
	answer, calls := countingGH(t)
	write(t, answer, openPR)
	dir, git := branchRepo(t)
	s, ctx := NewService(), context.Background()
	look := func(wantCalls int, wantPR bool) {
		t.Helper()
		st, err := s.WatchStatus(ctx, ctx, dir, "main")
		if err != nil || (st.PullRequest != nil) != wantPR {
			t.Fatalf("status = %+v, %v", st, err)
		}
		if n := calls(); n != wantCalls {
			t.Fatalf("gh was asked %d times, want %d", n, wantCalls)
		}
	}
	look(1, true)
	look(1, true)

	// Somebody who asks for the status gets a new answer, and those who watch share it.
	write(t, answer, "fail no pull requests found for branch feat")
	if st, err := s.ReadStatus(ctx, dir, "main"); err != nil || st.PullRequest != nil {
		t.Fatalf("status = %+v, %v", st, err)
	}
	look(2, false)

	// That there is none counts as an answer until HEAD moves.
	write(t, answer, openPR)
	look(2, false)
	time.Sleep(20 * time.Millisecond)
	git("commit", "-q", "--allow-empty", "-m", "two")
	look(3, true)

	// The poller's answers count too.
	write(t, answer, "fail no pull requests found for branch feat")
	if pr, err := s.PullRequestForCheckout(ctx, dir); err != nil || pr != nil {
		t.Fatalf("pull request = %+v, %v", pr, err)
	}
	look(4, false)
}

// A used up quota stops the lookups of every watched checkout for a while, and what was known stays.
func TestWatchedStatusRestsAfterARateLimit(t *testing.T) {
	answer, calls := countingGH(t)
	write(t, answer, openPR)
	dir, git := branchRepo(t)
	other, _ := branchRepo(t)
	s, ctx := NewService(), context.Background()
	if st, err := s.WatchStatus(ctx, ctx, dir, "main"); err != nil || st.PullRequest == nil {
		t.Fatalf("status = %+v, %v", st, err)
	}
	write(t, answer, "fail GraphQL: API rate limit already exceeded for user ID 1.")
	time.Sleep(20 * time.Millisecond)
	git("commit", "-q", "--allow-empty", "-m", "two")
	for range 3 {
		if st, err := s.WatchStatus(ctx, ctx, dir, "main"); err != nil || st.PullRequest == nil {
			t.Fatalf("status = %+v, %v", st, err)
		}
		if st, err := s.WatchStatus(ctx, ctx, other, "main"); err != nil || st.Branch != "feat" {
			t.Fatalf("status = %+v, %v", st, err)
		}
	}
	if n := calls(); n != 2 {
		t.Fatalf("gh was asked %d times, want 2", n)
	}
}

func TestPullRequestActivity(t *testing.T) {
	answer, _ := countingGH(t)
	write(t, answer, openPR)
	dir, _ := branchRepo(t)
	s, ctx := NewService(), context.Background()
	for ago, want := range map[time.Duration]Activity{time.Minute: ActivityRecent, time.Hour: ActivityEarlier, 5 * time.Hour: ActivityLongAgo} {
		at := time.Now().Add(-ago)
		if err := os.Chtimes(filepath.Join(dir, ".git", "logs", "HEAD"), at, at); err != nil {
			t.Fatal(err)
		}
		if got := s.PullRequestActivity(ctx, dir); got != want {
			t.Errorf("%s after HEAD moved: activity = %d, want %d", ago, got, want)
		}
	}
	at := time.Now().Add(-5 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, ".git", "logs", "HEAD"), at, at); err != nil {
		t.Fatal(err)
	}
	// The first answer after a start of the daemon is no news, another one is.
	for i, want := range []Activity{ActivityLongAgo, ActivityRecent} {
		if i == 1 {
			write(t, answer, strings.Replace(openPR, "OPEN", "MERGED", 1))
		}
		if _, err := s.ReadStatus(ctx, dir, "main"); err != nil {
			t.Fatal(err)
		}
		if got := s.PullRequestActivity(ctx, dir); got != want {
			t.Errorf("after answer %d: activity = %d, want %d", i+1, got, want)
		}
	}
}

// The address of origin hardly ever changes, so a status that is read again and again asks git for it once.
func TestWatchedStatusReusesTheAddressOfOrigin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the counting git is a shell script")
	}
	dir, git := branchRepo(t)
	git("checkout", "-q", "-b", "main")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	write(t, filepath.Join(bin, "git"), fmt.Sprintf("#!/bin/sh\necho \"$*\" >> '%s'\nexec '%s' \"$@\"", log, real))
	if err := os.Chmod(filepath.Join(bin, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	s, ctx := NewService(), context.Background()
	asked := func(what string, read func() bool, origin bool, times int) {
		t.Helper()
		_ = os.Remove(log)
		for range 3 {
			if got := read(); got != origin {
				t.Fatalf("%s: origin %v, want %v", what, got, origin)
			}
		}
		b, _ := os.ReadFile(log)
		if n := strings.Count(string(b), "remote get-url"); n != times {
			t.Errorf("%s: git was asked %d times, want %d", what, n, times)
		}
	}
	watch := func() bool {
		st, err := s.WatchStatus(ctx, ctx, dir, "main")
		if err != nil {
			t.Fatal(err)
		}
		return st.HasOrigin
	}
	asked("without an origin", watch, false, 1)
	git("remote", "add", "origin", "https://example.com/a/b.git")
	asked("after it was added", watch, true, 1)
	asked("for somebody who asks for one status", func() bool {
		st, err := s.ReadStatus(ctx, dir, "main")
		return err == nil && st.HasOrigin
	}, true, 3)
	s.origins.Range(func(key, v any) bool {
		old := v.(knownOrigin)
		old.read = old.read.Add(-originGoodFor)
		s.origins.Store(key, old)
		return true
	})
	asked("after a while", watch, true, 1)
}
