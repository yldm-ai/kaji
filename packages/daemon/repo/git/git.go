//go:build !js

// Package git works on repositories for the daemon: status, diffs, commits, branches, worktrees, clones and snapshots with the git command, and pull requests, checks and issues at GitHub, GitLab, Gitea, Forgejo and Codeberg, mostly through their command line tools.
package git

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/daemon/internal/gitbin"
	"github.com/yldm-ai/kaji/packages/daemon/internal/heldfolder"
	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/sync/singleflight"
)

// Service executes Git, worktree, and forge (gh, glab, tea) operations safely without shell interpolation.
type Service struct {
	// Log receives what the service works around without failing the caller.
	Log *slog.Logger
	// Home is the daemon's Kaji home, whose files are not opened as content of a checkout around it (see ownFile).
	Home string
	// GitHubToken returns the token of the daemon's own GitHub sign-in, "" when there is none. It is used where GitHub refuses the access the host has by itself (see withGitHubToken).
	GitHubToken func(ctx context.Context) string
	// LinearToken returns the token of the daemon's own Linear sign-in, "" when there is none.
	LinearToken func(ctx context.Context) string
	// GitHubURL replaces https://github.com (tests).
	GitHubURL string
	// WorktreeRoot returns the folder new worktrees go to, "" for beside their repository (see WorktreeDir).
	WorktreeRoot func() string
	// BranchPrefix and Base return the user's protocol.WorktreesConfig.BranchPrefix and Base, "" for none (see AutoBranchName and BaseBranch).
	BranchPrefix func() string
	Base         func() string

	fetches singleflight.Group
	// fetchedAt is when FetchUpstream last brought each remote-tracking branch up to date.
	fetchedMu sync.Mutex
	fetchedAt map[string]time.Time
	signIns   signInCache
	layouts   repoLayoutCache

	commitDiffs      commitDiffCache
	branchDiffs      branchDiffCache
	mergeBases       oidPairCache
	patchVerdicts    sync.Map // map[string]patchVerdict, by checkout (see patchesOnRemote)
	ancestors        ancestorCache
	blobs            blobObjectCache
	lastTrackedDirty sync.Map // map[string]bool (topLevel -> last LocalStatus had tracked changes)
	commitDiffFlight sharedReads
	statusFlight     sharedReads
	diffFlight       sharedReads
	worktreeFlight   sharedReads
	cleanupFlight    sharedReads

	// foundPRs is the pull request each checkout's branch had when the forge last answered, as a foundPR by cwd.
	foundPRs sync.Map
	// forgeLimited is until when, in Unix nanoseconds, the forge refuses lookups because its quota is used up.
	forgeLimited atomic.Int64
	// origins is the address of origin of each checkout as git last gave it, as a knownOrigin by Git directory.
	origins sync.Map
	// unmerged is the last count unmergedCommits made for each checkout, as an unmergedCount by cwd.
	unmerged sync.Map

	folderSearches folderSearches
	// pullCheckouts holds a semaphore by repository, see lockPullCheckout.
	pullCheckouts sync.Map
	// operations holds a semaphore by git directory of a checkout, see Operate.
	operations sync.Map
}

func NewService() *Service { return &Service{Log: slog.Default()} }

var (
	// gitTimeout bounds a git command whose caller set no deadline.
	gitTimeout = 20 * time.Second
	// worktreeRemoveTimeout bounds the removal of a worktree whose caller set no deadline. One with build output holds hundreds of thousands of files.
	worktreeRemoveTimeout = 10 * time.Minute
	// gitGrace is how long git has to stop after it was asked to, and how long a process a hook left running may hold on to git's output.
	gitGrace = 5 * time.Second
	// folderPatience is how long git waits for a folder that does not open before it is not started there.
	folderPatience = 5 * time.Second
	// maxGitAnswer is how much of what git prints is read into memory. A listing of a million files takes about half of it. A longer answer is an error: work that is not saved, or a protected file, may be named in what is missing.
	maxGitAnswer = 256 << 20
	// maxForgeAnswer is maxGitAnswer for the command lines of forges, which answer in pages.
	maxForgeAnswer = 64 << 20
)

// execGit runs git once. The end of ctx asks git and what it started to stop, so git removes its locks, and kills what is still there after gitGrace.
func execGit(ctx context.Context, cwd string, env []string, args ...string) (string, *gitCmdError) {
	// Git would wait for the folder too, and what waits in there may not even be killed.
	if err := heldfolder.Check(ctx, cwd, folderPatience); err != nil {
		return "", &gitCmdError{args: args, err: err}
	}
	cmd := gitbin.Command(ctx, args...)
	cmd.Dir = cwd
	cmd.Env = env
	stdout, stderr := gitbin.NewAnswer(maxGitAnswer), &gitbin.Messages{}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = gitGrace
	j := journalOf(ctx)
	procgroup.StopSession(cmd)
	var err error
	if j != nil {
		j.mu.Lock()
		if !j.closed {
			cmd.ExtraFiles = []*os.File{j.file}
		}
		err = cmd.Start()
		j.mu.Unlock()
		if err == nil {
			err = cmd.Wait()
		}
	} else {
		err = cmd.Run()
	}
	// ErrWaitDelay is a git that succeeded, while a process its hook left in the background still holds the output.
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	if err != nil && ctx.Err() != nil {
		procgroup.KillSession(cmd)
		err = ctx.Err()
	}
	if err = stdout.Err(err); err == nil {
		return stdout.String(), nil
	}
	return stdout.String(), &gitCmdError{args: args, stdout: stdout.String(), stderr: stderr.String(), err: err}
}

func runGit(ctx context.Context, cwd string, args ...string) (string, error) {
	return runGitWith(ctx, cwd, nil, args...)
}

// runGitWith is runGit with more variables in git's environment.
func runGitWith(ctx context.Context, cwd string, env []string, args ...string) (string, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, gitTimeout)
		defer cancel()
	}
	for attempt := 1; ; attempt++ {
		out, err := execGit(ctx, cwd, gitEnv(env...), args...)
		if err == nil {
			return out, nil
		}
		// Another git process holds the index lock for a moment, such as a diff refreshing the index, which git does whenever it can take the lock. git exits before changing anything or running hooks when it cannot take the lock, so the command can run again.
		if (strings.Contains(err.stderr, "index.lock") || err.halfWrittenWorktree()) && waitForOtherGit(ctx, attempt) {
			continue
		}
		return out, err
	}
}

// otherGitAttempts bounds how often a command runs that another git process was in the way of, about 1.5s in all, so a lock left behind by a crashed git still fails soon.
const otherGitAttempts = 6

// waitForOtherGit waits before a command that another git process was in the way of runs again. It is false when attempt was the last one or ctx is over.
func waitForOtherGit(ctx context.Context, attempt int) bool {
	if attempt >= otherGitAttempts || ctx.Err() != nil {
		return false
	}
	select {
	case <-time.After(time.Duration(attempt) * 100 * time.Millisecond):
		return true
	case <-ctx.Done():
		return false
	}
}

var (
	halfWrittenWorktreeRe = regexp.MustCompile(`(?m)^fatal: (?:failed to read .*[/\\]worktrees[/\\].*[/\\]commondir\b|bad object worktrees/.*/HEAD$)`)
	prunedWorktreeRe      = regexp.MustCompile(`(?m)^fatal: (?:could not (?:create directory of|open) '.*[/\\]worktrees[/\\].*|Invalid path '.*[/\\]worktrees'): No such file or directory$|^fatal: gitfile does not point to a valid repository: `)
)

// halfWrittenWorktree reports that git gave up because another git process was adding a worktree to the repository. git reads the records of all worktrees when it creates or deletes a branch or a worktree, and one that is being written has an empty commondir file for a moment, and then a HEAD that is no commit yet, which a fetch trips over.
func (e *gitCmdError) halfWrittenWorktree() bool {
	return halfWrittenWorktreeRe.MatchString(e.stderr)
}

// prunedWorktree reports that git worktree add gave up because the record it was writing was gone. For a moment a worktree that is being added looks like one whose folder was deleted, and another git process that prunes worktrees then takes its record away. Since Git 2.54 every commit can start such a prune in the background (git maintenance).
func (e *gitCmdError) prunedWorktree() bool {
	return prunedWorktreeRe.MatchString(e.stderr)
}

// gitEnv is the environment for the daemon's git commands. GIT_OPTIONAL_LOCKS=0 keeps status from refreshing the index, which takes index.lock: a background status would otherwise make a user's commit, stage or checkout fail with "Unable to create index.lock". diff still refreshes the index whenever it can take the lock (diff.autoRefreshIndex, which also keeps stat-only changes out of its output), so runGit runs a command whose lock was taken again. Commands that must write the index still lock it. LANGUAGE=C keeps git's messages in English whatever the user's locale, because failures are recognized by their text; unlike LC_ALL it leaves the encoding that hooks run with alone.
func gitEnv(extra ...string) []string {
	return append(append(childenv.Environ(), "GIT_OPTIONAL_LOCKS=0", "LANGUAGE=C"), extra...)
}

// gitCmdError is a failed git command. It keeps both output streams so failures such as hook output or push rejections can be classified and handed on.
type gitCmdError struct {
	args           []string
	stdout, stderr string
	err            error
}

func (e *gitCmdError) Error() string {
	msg := strings.TrimSpace(e.stderr)
	if msg == "" {
		msg = strings.TrimSpace(e.stdout)
	}
	if errors.Is(e.err, context.DeadlineExceeded) {
		msg = strings.TrimSuffix("it took too long and was stopped: "+msg, ": ")
	}
	if errors.Is(e.err, gitbin.ErrLongAnswer) {
		msg = strings.TrimSuffix(e.err.Error()+": "+msg, ": ")
	}
	if msg == "" {
		msg = e.err.Error()
	}
	// An address among the arguments, or one that git repeats, may carry the login it is used with.
	return addressLoginRe.ReplaceAllString(fmt.Sprintf("git %s: %s", strings.Join(e.args, " "), msg), "://")
}

func (e *gitCmdError) Unwrap() error { return e.err }

// output is everything the command printed: git prints some failures (nothing to commit) on stdout and redirects hook output to stderr.
func (e *gitCmdError) output() string {
	return strings.TrimSpace(strings.TrimSpace(e.stdout) + "\n" + strings.TrimSpace(e.stderr))
}

// IsGitRepo reports whether cwd sits inside a git work tree.
func (s *Service) IsGitRepo(ctx context.Context, cwd string) bool {
	_, ok := s.repoLayout(ctx, cwd)
	return ok
}

// RepoRoot returns the top-level directory of the git repository containing cwd.
func (s *Service) RepoRoot(ctx context.Context, cwd string) (string, error) {
	if layout, ok := s.repoLayout(ctx, cwd); ok {
		return layout.topLevel, nil
	}
	out, err := runGit(ctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// DirInRepo returns the path of cwd below the root of its repository, with slashes, and "" at the root or outside a repository.
func (s *Service) DirInRepo(ctx context.Context, cwd string) string {
	if layout, ok := s.repoLayout(ctx, cwd); ok {
		return layout.dirInRepo
	}
	return ""
}

// RemoteURL returns the origin remote URL if configured.
func (s *Service) RemoteURL(ctx context.Context, cwd string) string {
	origin, _ := remoteURL(ctx, cwd)
	return origin
}

func remoteURL(ctx context.Context, cwd string) (string, error) {
	// Only git knows all the settings that rewrite an address (url.<base>.insteadOf), such as the user's own and those of the computer.
	out, err := runGit(ctx, cwd, "remote", "get-url", "origin")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// originGoodFor is how long a status that is read again and again takes the last address of origin. The configuration of the repository is looked at each time, but that of the user and of the computer can change an address too.
const originGoodFor = 10 * time.Minute

type knownOrigin struct {
	url              string
	config, worktree fastFileIdentity
	read             time.Time
}

// knownRemoteURL is RemoteURL, answered from what git said lately while the configuration of the repository is the same.
func (s *Service) knownRemoteURL(ctx context.Context, cwd string) string {
	layout, ok := s.repoLayout(ctx, cwd)
	if !ok {
		return s.RemoteURL(ctx, cwd)
	}
	now := knownOrigin{config: fastStatIdentity(layout.configPath), worktree: fastStatIdentity(filepath.Join(layout.gitDir, "config.worktree")), read: time.Now()}
	if v, ok := s.origins.Load(layout.gitDir); ok {
		was := v.(knownOrigin)
		same := func(a, b fastFileIdentity) bool { return a.sameVersion(b) || !a.exists && !b.exists }
		if now.read.Sub(was.read) < originGoodFor && same(was.config, now.config) && same(was.worktree, now.worktree) {
			return was.url
		}
	}
	var err error
	// Without an origin git ends with an error of its own. One that was stopped or did not start says nothing.
	if now.url, err = remoteURL(ctx, cwd); err == nil || isNoSuchRemote(err) {
		s.origins.Store(layout.gitDir, now)
	}
	return now.url
}

func isNoSuchRemote(err error) bool {
	failed, ok := errors.AsType[*gitCmdError](err)
	return ok && strings.Contains(failed.stderr, "No such remote")
}

// BranchRemote is the remote branch tracks, origin when it tracks none.
func (s *Service) BranchRemote(ctx context.Context, cwd, branch string) string {
	if out, err := runGit(ctx, cwd, "config", "--get", "branch."+branch+".remote"); err == nil {
		if remote := strings.TrimSpace(out); remote != "" && remote != "." {
			return remote
		}
	}
	return "origin"
}

// WithoutRemote reports that the repository of cwd is known to have no remote.
func (s *Service) WithoutRemote(ctx context.Context, cwd string) bool {
	out, err := runGit(ctx, cwd, "remote")
	return err == nil && strings.TrimSpace(out) == ""
}

// DefaultBranch guesses the repository's default branch (origin/HEAD -> main -> master -> current).
func (s *Service) DefaultBranch(ctx context.Context, cwd string) string {
	if layout, ok := s.repoLayout(ctx, cwd); ok {
		if branch, ok := readDirectDefaultBranch(layout); ok {
			return branch
		}
	}
	return s.defaultBranchViaGit(ctx, cwd)
}

func (s *Service) defaultBranchViaGit(ctx context.Context, cwd string) string {
	if out, err := runGit(ctx, cwd, "for-each-ref", "--format=%(refname)%09%(symref)", "refs/remotes/origin/HEAD", "refs/heads/main", "refs/heads/master"); err == nil {
		var hasMain, hasMaster bool
		for line := range strings.SplitSeq(out, "\n") {
			ref, sym, _ := strings.Cut(line, "\t")
			switch ref {
			case "refs/remotes/origin/HEAD":
				if branch, ok := strings.CutPrefix(strings.TrimSpace(sym), "refs/remotes/origin/"); ok && branch != "" {
					return branch
				}
			case "refs/heads/main":
				hasMain = true
			case "refs/heads/master":
				hasMaster = true
			}
		}
		if hasMain {
			return "main"
		}
		if hasMaster {
			return "master"
		}
	}
	if branch := s.CurrentBranch(ctx, cwd); branch != "" {
		return branch
	}
	if headCommit(ctx, cwd) != "" {
		return "HEAD"
	}
	return "main"
}

// Status inspects git status, ahead/behind, diff stats, and optional PR info for cwd.
func (s *Service) Status(ctx context.Context, cwd string, baseBranch string) protocol.CheckoutStatus {
	st, _ := s.ReadStatus(ctx, cwd, baseBranch)
	return st
}

// ReadStatus is Status for a caller that replaces what is known about cwd: the error says that git could not finish, so the status shows less than there is. A forge that does not answer is no error; the branch keeps the pull request it was last seen with.
func (s *Service) ReadStatus(ctx context.Context, cwd string, baseBranch string) (protocol.CheckoutStatus, error) {
	return s.readStatus(ctx, ctx, cwd, baseBranch, false)
}

// WatchStatus is ReadStatus for a status that is read again and again, or for many checkouts at once. It takes what the forge said lately and asks only when HEAD moved since or the answer is old, and never longer than forge lasts.
func (s *Service) WatchStatus(ctx, forge context.Context, cwd string, baseBranch string) (protocol.CheckoutStatus, error) {
	return s.readStatus(ctx, forge, cwd, baseBranch, true)
}

func (s *Service) readStatus(ctx, forge context.Context, cwd string, baseBranch string, reuse bool) (protocol.CheckoutStatus, error) {
	st, err := s.localStatus(ctx, cwd, baseBranch)
	if err != nil || !st.IsGitRepo {
		return st, err
	}
	return s.withForge(ctx, forge, st, reuse)
}

// RenewStatus is WatchStatus for a checkout in which nothing changed since st was read. It starts no git for the working tree and only brings what can change elsewhere up to date, such as the pull request.
func (s *Service) RenewStatus(ctx, forge context.Context, st protocol.CheckoutStatus) (protocol.CheckoutStatus, error) {
	if !st.IsGitRepo {
		return st, ctx.Err()
	}
	st.ConflictFiles = slices.Clone(st.ConflictFiles)
	st.PullRequest, st.Unmerged = nil, 0
	return s.withForge(ctx, forge, st, true)
}

// withForge adds to st what goes beyond the working tree: the forge, the pull request and the commits that are not merged.
func (s *Service) withForge(ctx, forge context.Context, st protocol.CheckoutStatus, reuse bool) (protocol.CheckoutStatus, error) {
	cwd := st.Cwd
	var err error
	// Best-effort change request detection through the forge that hosts origin (gh, glab, or tea). When origin is not on a recognized forge, gh still gets a chance to resolve the PR, as it did before forges were resolved per remote.
	origin := ""
	if reuse {
		origin = s.knownRemoteURL(ctx, cwd)
	} else {
		origin = s.RemoteURL(ctx, cwd)
	}
	st.HasOrigin = origin != ""
	st.Forge = s.forgeOf(ctx, origin)
	if ctx.Err() != nil {
		return st, ctx.Err()
	}
	if st.Branch != "" && st.Branch != st.BaseBranch && st.Branch != "(detached)" {
		known := s.knownPR(cwd, st.Branch)
		pr := known.pr
		if !reuse || !s.reusable(ctx, cwd, known) {
			var found *protocol.PullRequestInfo
			if st.Forge != nil {
				found, err = s.currentPR(forge, cwd, st.Forge)
			} else {
				found, err = s.lookupGitHubPR(forge, cwd)
				found = stampPR(found, "github")
			}
			if err == nil {
				pr = found
				s.noteFoundPR(cwd, st.Branch, pr)
			} else {
				s.noteForgeFailed(cwd, st.Branch, err)
			}
		}
		if pr != nil {
			last := *pr
			pr = stampPR(&last, "github")
		}
		st.PullRequest = pr
	}
	// A merge on the forge shows here before the base branch is fetched.
	if pr := st.PullRequest; pr == nil || !strings.EqualFold(pr.State, "merged") || pr.HeadSHA == "" || pr.HeadSHA != st.HeadSHA {
		st.Unmerged = s.unmergedCommits(ctx, st)
	}
	return st, nil
}

// LocalStatus is Status without the forge lookup: branch, ahead/behind, working tree counts and diff stats, read from git alone.
func (s *Service) LocalStatus(ctx context.Context, cwd string, baseBranch string) protocol.CheckoutStatus {
	st, _ := s.localStatus(ctx, cwd, baseBranch)
	return st
}

// localStatus is LocalStatus, with an error when git status failed or ctx ended before everything was read.
func (s *Service) localStatus(ctx context.Context, cwd string, baseBranch string) (protocol.CheckoutStatus, error) {
	st := protocol.CheckoutStatus{
		Cwd:       cwd,
		UpdatedAt: time.Now().UTC(),
	}
	// The layout of a repository stays known after git was removed, and would make it one without changes.
	if gitbin.Missing() {
		st.GitMissing = true
		return st, ctx.Err()
	}
	layout, ok := s.repoLayout(ctx, cwd)
	if !ok {
		return st, ctx.Err()
	}
	if ctx.Err() != nil {
		return s.localStatusUncached(ctx, cwd, layout, baseBranch)
	}
	key := filepath.Clean(cwd) + "\x00" + baseBranch
	val, err := s.statusFlight.do(ctx, key, func(ctx context.Context) (any, error) {
		return s.localStatusUncached(ctx, cwd, layout, baseBranch)
	})
	out, ok := val.(protocol.CheckoutStatus)
	if !ok {
		return st, err
	}
	out.Cwd = cwd
	out.ConflictFiles = slices.Clone(out.ConflictFiles)
	return out, err
}

func (s *Service) localStatusUncached(ctx context.Context, cwd string, layout repoLayout, baseBranch string) (protocol.CheckoutStatus, error) {
	st := protocol.CheckoutStatus{
		Cwd:       cwd,
		UpdatedAt: time.Now().UTC(),
		IsGitRepo: true,
		Dir:       layout.dirInRepo,
	}
	if baseBranch == "" {
		if branch, ok := readDirectDefaultBranch(layout); ok {
			baseBranch = branch
		} else {
			baseBranch = s.defaultBranchViaGit(ctx, cwd)
		}
	}
	st.BaseBranch = baseBranch

	var (
		untrackedPaths  []string
		hasUntrackedDir bool
		out             string
		err             error
		trackedAdd      int
		trackedDel      int
		preDiffDone     bool
	)
	speculateDiff := false
	if v, ok := s.lastTrackedDirty.Load(layout.topLevel); ok && v.(bool) {
		speculateDiff = true
	}
	var preHead string
	var preHeadOK bool
	if speculateDiff {
		preHead, preHeadOK = readDirectHeadOrEmptyTree(layout)
	}
	if preHeadOK {
		var pwg sync.WaitGroup
		pwg.Add(2)
		go func() {
			defer pwg.Done()
			out, err = runGit(ctx, cwd, "--no-optional-locks", "status", "--porcelain=v2", "--branch", "--untracked-files=normal", "-z")
		}()
		go func() {
			defer pwg.Done()
			if statOut, derr := runGit(ctx, cwd, "--no-optional-locks", "diff", preHead, "--numstat"); derr == nil {
				trackedAdd, trackedDel = parseNumstatTotals(statOut)
				preDiffDone = true
			}
		}()
		pwg.Wait()
	} else {
		out, err = runGit(ctx, cwd, "--no-optional-locks", "status", "--porcelain=v2", "--branch", "--untracked-files=normal", "-z")
	}
	upstreamExists := false
	if err == nil {
		// The status is kept with its workspace, so what goes into it is copied: a part of out would keep the whole listing in memory.
		for pos := 0; pos < len(out); {
			var line string
			if idx := strings.IndexByte(out[pos:], 0); idx >= 0 {
				line = out[pos : pos+idx]
				pos += idx + 1
			} else {
				line = out[pos:]
				pos = len(out)
			}
			if len(line) < 2 {
				continue
			}
			switch {
			case strings.HasPrefix(line, "# branch.oid "):
				if oid := strings.TrimSpace(line[len("# branch.oid "):]); oid != "(initial)" {
					st.HeadSHA = strings.Clone(oid)
				}
			case strings.HasPrefix(line, "# branch.head "):
				st.Branch = strings.Clone(strings.TrimSpace(line[len("# branch.head "):]))
			case strings.HasPrefix(line, "# branch.upstream "):
				st.Upstream = strings.Clone(strings.TrimSpace(line[len("# branch.upstream "):]))
			case strings.HasPrefix(line, "# branch.ab "):
				upstreamExists = true
				rest := strings.TrimSpace(line[len("# branch.ab "):])
				if sp := strings.IndexByte(rest, ' '); sp > 0 {
					aStr := strings.TrimPrefix(rest[:sp], "+")
					bStr := strings.TrimPrefix(strings.TrimSpace(rest[sp+1:]), "-")
					if sp2 := strings.IndexByte(bStr, ' '); sp2 >= 0 {
						bStr = bStr[:sp2]
					}
					st.Ahead, _ = strconv.Atoi(aStr)
					st.Behind, _ = strconv.Atoi(bStr)
				}
			case (line[0] == '1' || line[0] == '2') && line[1] == ' ':
				st.ChangedFiles++
				// Format: "1 <XY> ..." or "2 <XY> ..."
				if len(line) >= 5 && line[4] == ' ' {
					if line[2] != '.' {
						st.StagedCount++
					}
					if line[3] != '.' {
						st.ModifiedCount++
					}
				} else if fields := strings.Fields(line); len(fields) >= 2 && len(fields[1]) == 2 {
					xy := fields[1]
					if xy[0] != '.' {
						st.StagedCount++
					}
					if xy[1] != '.' {
						st.ModifiedCount++
					}
				}
				if line[0] == '2' {
					// The old path of a rename is a record of its own.
					if idx := strings.IndexByte(out[pos:], 0); idx >= 0 {
						pos += idx + 1
					} else {
						pos = len(out)
					}
				}
			case line[0] == '?' && line[1] == ' ':
				st.ChangedFiles++
				st.Untracked++
				p := line[2:]
				if strings.HasSuffix(p, "/") {
					hasUntrackedDir = true
				} else if !hasUntrackedDir && layout.dirInRepo == "" {
					untrackedPaths = append(untrackedPaths, p)
				}
			case line[0] == 'u' && line[1] == ' ':
				st.ChangedFiles++
				// u <XY> <sub> <m1> <m2> <m3> <mW> <h1> <h2> <h3> <path>
				spaces := 0
				for k := 0; k < len(line); k++ {
					if line[k] == ' ' {
						spaces++
						if spaces == 10 {
							st.ConflictFiles = append(st.ConflictFiles, strings.Clone(line[k+1:]))
							break
						}
					}
				}
			}
		}
	}
	if !upstreamExists {
		// git names the upstream that is configured also when the remote has no such branch, as after the clone of an empty repository, and then counts nothing. The commits are not pushed.
		st.Upstream = ""
	}
	st.Dirty = st.StagedCount > 0 || st.ModifiedCount > 0 || st.Untracked > 0 || len(st.ConflictFiles) > 0
	sort.Strings(st.ConflictFiles)
	// Also without a conflict left: a rebase waits for git rebase --continue once its files are resolved, and the commits after it are not in the checkout yet.
	st.Operation = operationIn(layout.gitDir)

	needTrackedNumstat := st.StagedCount > 0 || st.ModifiedCount > 0 || len(st.ConflictFiles) > 0
	s.lastTrackedDirty.Store(layout.topLevel, needTrackedNumstat)
	needUntracked := st.Untracked > 0

	var untrackedAdd int
	var numstatErr error
	var wg sync.WaitGroup
	if needTrackedNumstat && !preDiffDone {
		head := "HEAD"
		if st.HeadSHA == "" {
			head = emptyTree(ctx, cwd)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if statOut, derr := runGit(ctx, cwd, "--no-optional-locks", "diff", head, "--numstat"); derr == nil {
				trackedAdd, trackedDel = parseNumstatTotals(statOut)
			} else if errors.Is(derr, context.DeadlineExceeded) {
				numstatErr = derr
			}
		}()
	}
	if needUntracked {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !hasUntrackedDir && layout.dirInRepo == "" && len(untrackedPaths) > 0 {
				untrackedAdd = s.countUntrackedPathLines(ctx, cwd, untrackedPaths)
			} else {
				untrackedAdd = s.untrackedLines(ctx, cwd)
			}
		}()
	}
	wg.Wait()
	if !needTrackedNumstat {
		trackedAdd, trackedDel = 0, 0
	}
	st.Additions += trackedAdd + untrackedAdd
	st.Deletions += trackedDel
	return st, cmp.Or(err, numstatErr, ctx.Err())
}

const (
	// untrackedMaxFiles and untrackedMaxBytes bound what a status reads to count the lines of new files, as it runs on every change of the working tree. Files over them are not counted.
	untrackedMaxFiles = 2000
	untrackedMaxBytes = 32 << 20
)

// untrackedLines counts the lines of the files git does not track and .gitignore does not exclude, by the rules of untrackedFiles: binary and too large ones have none. git diff HEAD leaves these files out.
func (s *Service) untrackedLines(ctx context.Context, cwd string) int {
	out, err := runGit(ctx, cwd, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return 0
	}
	return s.countUntrackedPathLines(ctx, cwd, nulList(out))
}

func (s *Service) countUntrackedPathLines(ctx context.Context, cwd string, paths []string) int {
	lines, files, left := 0, 0, int64(untrackedMaxBytes)
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return 0
	}
	defer root.Close()
	hf := s.newHomeFilter(cwd)
	for _, rel := range paths {
		if rel == "" {
			continue
		}
		if files++; files > untrackedMaxFiles || ctx.Err() != nil {
			break
		}
		info, err := root.Lstat(rel)
		if err != nil || info.Mode().Type()&^os.ModeSymlink != 0 || info.Size() > perFileDiffMaxBytes || info.Size() > left {
			continue
		}
		left -= info.Size()
		if hf.isOwn(filepath.Join(cwd, rel)) {
			continue
		}
		if raw, err := readWorkingFileFromRoot(root, rel); err == nil && !isBinaryContent(raw) {
			lines += countLines(raw)
		}
	}
	return lines
}

// countLines counts the lines of a file, the last of which may lack its newline.
func countLines(raw []byte) int {
	n := bytes.Count(raw, []byte("\n"))
	if len(raw) > 0 && raw[len(raw)-1] != '\n' {
		n++
	}
	return n
}

func parseNumstatTotals(out string) (int, int) {
	var add, del int
	for len(out) > 0 {
		var line string
		if nl := strings.IndexByte(out, '\n'); nl >= 0 {
			line, out = out[:nl], out[nl+1:]
		} else {
			line, out = out, ""
		}
		// Skip leading whitespace.
		i := 0
		n := len(line)
		for i < n && (line[i] == ' ' || line[i] == '\t' || line[i] == '\r') {
			i++
		}
		if i >= n {
			continue
		}
		f1Start := i
		for i < n && line[i] != ' ' && line[i] != '\t' && line[i] != '\r' {
			i++
		}
		f1End := i
		for i < n && (line[i] == ' ' || line[i] == '\t' || line[i] == '\r') {
			i++
		}
		if i >= n {
			continue
		}
		f2Start := i
		for i < n && line[i] != ' ' && line[i] != '\t' && line[i] != '\r' {
			i++
		}
		f2End := i
		for i < n && (line[i] == ' ' || line[i] == '\t' || line[i] == '\r') {
			i++
		}
		// Require a third field (the path).
		if i >= n {
			continue
		}
		if a, err := strconv.Atoi(line[f1Start:f1End]); err == nil {
			add += a
		}
		if d, err := strconv.Atoi(line[f2Start:f2End]); err == nil {
			del += d
		}
	}
	return add, del
}

// Diff returns per-file diffs with OldContent, NewContent, and unified Patch.
func (s *Service) Diff(ctx context.Context, cwd string, mode protocol.CheckoutDiffMode, baseRef string) ([]protocol.CheckoutDiffFile, error) {
	resp, err := s.DiffWithOptions(ctx, cwd, DiffOptions{Mode: mode, BaseRef: baseRef})
	return resp.Files, err
}

// readWorkingFile reads the working tree file rel of the checkout at top the way Git stores it: the content of a symbolic link is the path it points at, never the file behind it, which may lie outside the repository. The checkout is held open, so a link that takes the place of the file, or of a folder on the way, after Git listed it leads nowhere outside either.
func readWorkingFile(top, rel string) ([]byte, error) {
	root, err := os.OpenRoot(top)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return readWorkingFileFromRoot(root, rel)
}

func readWorkingFileFromRoot(root *os.Root, rel string) ([]byte, error) {
	info, err := root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := root.Readlink(rel)
		return []byte(filepath.ToSlash(target)), err
	}
	return root.ReadFile(rel)
}

type homeFilter struct {
	homeInfo os.FileInfo
	root     string
	dirCache map[string]bool
}

func (s *Service) newHomeFilter(root string) *homeFilter {
	if s.Home == "" {
		return nil
	}
	info, err := os.Stat(s.Home)
	if err != nil {
		return nil
	}
	return &homeFilter{homeInfo: info, root: filepath.Clean(root), dirCache: make(map[string]bool, 16)}
}

func (hf *homeFilter) isOwn(path string) bool {
	if hf == nil {
		return false
	}
	return hf.isOwnDir(filepath.Dir(path))
}

func (hf *homeFilter) isOwnDir(dir string) bool {
	if !within(hf.root, dir) {
		return false
	}
	if own, ok := hf.dirCache[dir]; ok {
		return own
	}
	own := false
	if info, err := os.Stat(dir); err == nil && os.SameFile(info, hf.homeInfo) {
		own = true
	} else if dir != hf.root {
		own = hf.isOwnDir(filepath.Dir(dir))
	}
	hf.dirCache[dir] = own
	return own
}

// ownFile reports whether path, in the checkout at root, is in the daemon's own home, which the checkout then holds. Closing any file of the process drops the locks SQLite has on it, so after reading kaji.db the next other process to close it, such as the CLI, deletes the write-ahead log still in use, and with it what was saved. A checkout inside the home, such as a bot's, is not affected.
func (s *Service) ownFile(root, path string) bool {
	if s.Home == "" {
		return false
	}
	home, err := os.Stat(s.Home)
	if err != nil {
		return false
	}
	root = filepath.Clean(root)
	for dir := filepath.Dir(path); within(root, dir); dir = filepath.Dir(dir) {
		// Not a comparison of names, which can differ in case or by a link.
		if info, err := os.Stat(dir); err == nil && os.SameFile(info, home) {
			return true
		}
		if dir == root {
			break
		}
	}
	return false
}

// readUntracked is readWorkingFile for the untracked file rel of the checkout at root, except that it leaves the daemon's own files alone.
func (s *Service) readUntracked(root, rel string) ([]byte, error) {
	if s.ownFile(root, filepath.Join(root, rel)) {
		return nil, errOwnFile
	}
	return readWorkingFile(root, rel)
}

var errOwnFile = errors.New("the file belongs to Kaji itself")

// homeIn lists the daemon's home relative to the checkout at root, "." when it is the root itself: by the name it goes by and, where that is a link, by the one it leads to. The list is empty when the home lies elsewhere.
func (s *Service) homeIn(root string) []string {
	top, err := os.Stat(root)
	if err != nil || s.Home == "" {
		return nil
	}
	var names []string
	for _, home := range []string{filepath.Clean(s.Home), realPath(s.Home)} {
		for dir := home; ; dir = filepath.Dir(dir) {
			if info, err := os.Stat(dir); err == nil && os.SameFile(info, top) {
				if rel, err := filepath.Rel(dir, home); err == nil && !slices.Contains(names, filepath.ToSlash(rel)) {
					names = append(names, filepath.ToSlash(rel))
				}
				break
			}
			if dir == filepath.Dir(dir) {
				break
			}
		}
	}
	return names
}

// exceptPaths are the pathspecs that leave out names, which are relative to the root of the checkout.
func exceptPaths(names []string) []string {
	specs := make([]string, len(names))
	for i, name := range names {
		specs[i] = ":(exclude,top,literal,icase)" + name
	}
	return specs
}

// ignorePattern escapes a path for a gitignore pattern.
var ignorePattern = strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`, " ", `\ `)

// Commits returns a page of commit history with parent hashes and refs for the commit graph, 60 commits when the request names no limit and 500 at most.
func (s *Service) Commits(ctx context.Context, req protocol.CheckoutCommitsRequest) ([]protocol.GitCommit, error) {
	cwd, limit := req.Cwd, req.Limit
	if gitbin.Missing() || !s.IsGitRepo(ctx, cwd) {
		return nil, nil
	}
	limit = pageLimit(limit, 60, 500)
	const sep = "\x1f"
	const recSep = "\x1e"
	format := "%H" + sep + "%h" + sep + "%P" + sep + "%s" + sep + "%an" + sep + "%ae" + sep + "%D" + sep + "%cI" + recSep
	// Full ref names tell the branch feat/x from a branch x of the remote feat.
	args := []string{"log", "-n", strconv.Itoa(limit), "--skip", strconv.Itoa(max(req.Skip, 0)), "--decorate=full", "--format=" + format}
	if req.AllBranches {
		// Not --all, which has the stash and refs of tools too.
		args = append(args, "HEAD", "--branches", "--remotes")
	}
	out, err := runGit(ctx, cwd, args...)
	if err != nil {
		if ctx.Err() == nil && s.headOrEmptyTree(ctx, cwd) != "HEAD" {
			// Nothing has been committed yet.
			return nil, nil
		}
		return nil, err
	}
	var commits []protocol.GitCommit
	if nRecs := strings.Count(out, recSep); nRecs > 0 {
		commits = make([]protocol.GitCommit, 0, nRecs)
	}
	for rest := out; len(rest) > 0; {
		var rec string
		if idx := strings.IndexByte(rest, '\x1e'); idx >= 0 {
			rec, rest = rest[:idx], rest[idx+1:]
		} else {
			rec, rest = rest, ""
		}
		rec = strings.TrimSpace(rec)
		if rec == "" {
			continue
		}
		var fields [8]string
		rem := rec
		ok := true
		for fi := range 7 {
			sepIdx := strings.IndexByte(rem, '\x1f')
			if sepIdx < 0 {
				ok = false
				break
			}
			fields[fi] = rem[:sepIdx]
			rem = rem[sepIdx+1:]
		}
		if !ok {
			continue
		}
		if sepIdx := strings.IndexByte(rem, '\x1f'); sepIdx >= 0 {
			fields[7] = rem[:sepIdx]
		} else {
			fields[7] = rem
		}
		var parents []string
		if p := strings.TrimSpace(fields[2]); p != "" {
			if strings.IndexByte(p, ' ') < 0 && strings.IndexByte(p, '\t') < 0 {
				parents = []string{p}
			} else {
				parents = strings.Fields(p)
			}
		}
		refs, refList := parseDecoration(fields[6])
		ts, _ := time.Parse(time.RFC3339, strings.TrimSpace(fields[7]))
		commits = append(commits, protocol.GitCommit{
			Hash:      fields[0],
			ShortHash: fields[1],
			Parents:   parents,
			Subject:   fields[3],
			Author:    fields[4],
			Email:     fields[5],
			Refs:      refs,
			RefList:   refList,
			Timestamp: ts,
		})
	}
	return commits, nil
}

// parseDecoration reads the refs of a commit from git log's %D with full names. short has them the way git shortens them, which clients that do not know list read.
func parseDecoration(decoration string) (short []string, list []protocol.GitRef) {
	decoration = strings.TrimSpace(decoration)
	if decoration == "" {
		return nil, nil
	}
	// A ref name cannot hold a space, but it can hold a comma.
	for rest := decoration; len(rest) > 0; {
		var r string
		if idx := strings.Index(rest, ", "); idx >= 0 {
			r, rest = rest[:idx], rest[idx+2:]
		} else {
			r, rest = rest, ""
		}
		name, current := strings.CutPrefix(r, "HEAD -> ")
		name, tag := strings.CutPrefix(name, "tag: ")
		ref := protocol.GitRef{Current: current}
		switch {
		case name == "":
			continue
		case name == "HEAD":
			ref.Name, ref.Kind, ref.Current = name, protocol.GitRefHead, true
		case strings.HasPrefix(name, "refs/heads/"):
			ref.Name, ref.Kind = name[len("refs/heads/"):], protocol.GitRefBranch
		case strings.HasPrefix(name, "refs/remotes/"):
			ref.Name, ref.Kind = name[len("refs/remotes/"):], protocol.GitRefRemote
		case strings.HasPrefix(name, "refs/tags/"):
			ref.Name, ref.Kind = name[len("refs/tags/"):], protocol.GitRefTag
		default:
			ref.Name = name
		}
		label := ref.Name
		if tag {
			label = "tag: " + label
		}
		if current {
			label = "HEAD -> " + label
		}
		short = append(short, label)
		if ref.Kind != "" {
			list = append(list, ref)
		}
	}
	return short, list
}

// pageLimit is how many entries a list request gets: def when it names no number, and most when it asks for more.
func pageLimit(asked, def, most int) int {
	if asked <= 0 {
		return def
	}
	return min(asked, most)
}

// Branches returns all local branch names.
func (s *Service) Branches(ctx context.Context, cwd string) ([]string, error) {
	out, err := runGit(ctx, cwd, "branch", "--format=%(refname)")
	if err != nil {
		return nil, err
	}
	var branches []string
	for _, line := range strings.Split(out, "\n") {
		// git lists a detached HEAD here too, as "(HEAD detached at v1)".
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "refs/heads/"); ok {
			branches = append(branches, name)
		}
	}
	return branches, nil
}

// SwitchBranch switches to an existing branch or creates a new branch. A name that only a remote branch has makes the local branch that tracks it.
func (s *Service) SwitchBranch(ctx context.Context, cwd, branch string, create bool) error {
	// The files, LFS downloads and hook of a large repository take as long here as for a new worktree. A client that goes away does not stop git halfway.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), worktreeAddTimeout)
	defer cancel()
	if create {
		if err := checkBranchName(ctx, branch); err != nil {
			return err
		}
		// Not checkout -b, which drops a merge, cherry-pick or revert in progress without a word.
		_, err := runGit(ctx, cwd, "switch", "-c", branch)
		return err
	}
	if strings.HasPrefix(branch, "-") && branch != "-" {
		return fmt.Errorf("invalid branch name %q", branch)
	}
	// Not checkout, which takes a name that is no branch as a file and throws away its changes, and leaves the branch for a tag, a commit or a remote branch.
	_, err := runGit(ctx, cwd, "switch", branch)
	if err != nil && strings.Contains(err.Error(), "a branch is expected") {
		// git takes a tag before the branch of that name that only a remote has.
		if remote := strings.Fields(runGitOut(ctx, cwd, "for-each-ref", "--format=%(refname)", "refs/remotes/*/"+branch)); len(remote) == 1 && branch != "HEAD" {
			_, err := runGit(ctx, cwd, "switch", "-c", branch, "--track", remote[0])
			return err
		}
		if _, name, ok := strings.Cut(branch, "/"); ok && s.refExists(ctx, cwd, "refs/remotes/"+branch) {
			return fmt.Errorf("%s is the remote's branch: switch to %s, which follows it", branch, name)
		}
		return fmt.Errorf("%s is a tag or a commit, not a branch", branch)
	}
	return err
}

// literalPaths are the pathspecs of files named by the user, relative to the working directory. A plain path is a pattern to git, so [id].tsx would also match i.tsx.
func literalPaths(paths []string) []string {
	specs := make([]string, len(paths))
	for i, p := range paths {
		specs[i] = ":(literal)" + p
	}
	return specs
}

func (s *Service) Stage(ctx context.Context, cwd string, paths []string) error {
	mctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	if len(paths) == 0 {
		_, err := runGit(mctx, cwd, "add", "-A")
		return err
	}
	add := func(paths []string) error {
		_, err := runGit(mctx, cwd, append([]string{"add", "--"}, literalPaths(paths)...)...)
		return err
	}
	err := add(paths)
	if err == nil {
		return nil
	}
	// git refuses all of them when one is neither in the index nor in the folder, as a file whose deletion is staged already.
	left, lerr := s.withoutStagedDeletions(mctx, cwd, paths)
	switch {
	case lerr != nil || len(left) == len(paths):
		return err
	case len(left) == 0:
		return nil
	}
	return add(left)
}

// withoutStagedDeletions are the paths that are not files whose deletion the index already holds.
func (s *Service) withoutStagedDeletions(ctx context.Context, cwd string, paths []string) ([]string, error) {
	layout, ok := s.repoLayout(ctx, cwd)
	if !ok {
		return paths, nil
	}
	out, err := runGit(ctx, layout.topLevel, "--no-optional-locks", "diff", "--cached", "--name-only", "--no-renames", "--diff-filter=D", "-z")
	if err != nil {
		return nil, err
	}
	gone := nulList(out)
	return slices.DeleteFunc(slices.Clone(paths), func(p string) bool {
		name := layout.nameOf(p)
		if !slices.Contains(gone, name) {
			return false
		}
		_, err := os.Lstat(filepath.Join(layout.topLevel, name))
		return errors.Is(err, fs.ErrNotExist)
	}), nil
}

// earlierNames are the names that the files of paths had before the renames in the index.
func (s *Service) earlierNames(ctx context.Context, cwd string, paths []string) ([]string, error) {
	layout, ok := s.repoLayout(ctx, cwd)
	if !ok {
		return nil, nil
	}
	out, err := runGit(ctx, layout.topLevel, "--no-optional-locks", "diff", "--cached", "--name-status", "--find-renames", "--diff-filter=R", "-z")
	if err != nil {
		return nil, err
	}
	var names []string
	for r := nulList(out); len(r) >= 3; r = r[3:] {
		if slices.ContainsFunc(paths, func(p string) bool { return layout.nameOf(p) == r[2] }) {
			names = append(names, r[1])
		}
	}
	return names, nil
}

// Unstage takes the named files and folders out of the index, everything when none is named. A file staged as renamed is one change with two names, and both leave the index.
func (s *Service) Unstage(ctx context.Context, cwd string, paths []string) error {
	mctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	// Everything is named too, because a reset without a path also ends a merge or cherry-pick in progress.
	specs := []string{":/"}
	if len(paths) > 0 {
		specs = literalPaths(paths)
		earlier, err := s.earlierNames(mctx, cwd, paths)
		if err != nil {
			return err
		}
		for _, name := range earlier {
			specs = append(specs, rootPath(name))
		}
	}
	// HEAD is left out because it does not resolve before the first commit.
	_, err := runGit(mctx, cwd, append([]string{"reset", "--"}, specs...)...)
	return err
}

// Discard throws away the unstaged changes of the named files and folders and deletes the untracked ones, everything below cwd when none is named. A name that matches nothing fails before anything is touched. The daemon's own home stays as it is, and naming it fails.
func (s *Service) Discard(ctx context.Context, cwd string, paths []string) error {
	ctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	all := len(paths) == 0
	if all {
		paths = []string{"."}
	}
	root, err := s.RepoRoot(ctx, cwd)
	if err != nil {
		return err
	}
	home := s.homeIn(root)
	except := exceptPaths(home)
	var ignore []string
	for _, name := range home {
		ignore = append(ignore, "-e", "/"+ignorePattern.Replace(name))
	}
	for _, p := range paths {
		path := realPath(p)
		if !filepath.IsAbs(p) {
			path = filepath.Join(realPath(cwd), p)
		}
		if len(home) > 0 && s.ownFile(root, filepath.Join(path, "file")) {
			return fmt.Errorf("%s belongs to Kaji itself, which is using it; nothing was discarded", path)
		}
	}
	var tracked, untracked []string
	for _, spec := range literalPaths(paths) {
		known, err := runGit(ctx, cwd, append([]string{"ls-files", "-z", "--", spec}, except...)...)
		if err != nil {
			return err
		}
		if known != "" {
			tracked = append(tracked, spec)
		}
		would, err := runGit(ctx, cwd, slices.Concat([]string{"clean", "-nd"}, ignore, []string{"--", spec})...)
		if err != nil {
			return err
		}
		if strings.Contains(would, "Would remove ") {
			untracked = append(untracked, spec)
		} else if known == "" && !all {
			return fmt.Errorf("%s matches no file git knows and no untracked file; nothing was discarded", strings.TrimPrefix(spec, ":(literal)"))
		}
	}
	var ignored map[string]bool
	if len(tracked) > 0 {
		if len(untracked) > 0 {
			if ignored, err = ignoredEntries(ctx, root); err != nil {
				return err
			}
		}
		if _, err := runGit(ctx, cwd, slices.Concat([]string{"checkout", "--"}, tracked, except)...); err != nil {
			return err
		}
	}
	if len(untracked) > 0 {
		kept, err := keepIgnored(ctx, root, ignored)
		if err != nil {
			return err
		}
		ignore = append(ignore, kept...)
		if _, err := runGit(ctx, cwd, slices.Concat([]string{"clean", "-fd"}, ignore, []string{"--"}, untracked)...); err != nil {
			return err
		}
	}
	return nil
}

// Commit commits the staged changes. Hooks may run long, so it gets the mutation timeout; a failure is classified into COMMIT_HOOK_FAILED or MERGE_CONFLICT where it can be.
func (s *Service) Commit(ctx context.Context, cwd, message string) error {
	if strings.TrimSpace(message) == "" {
		return errors.New("commit message cannot be empty")
	}
	mctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	if _, err := runGit(mctx, cwd, "commit", "-m", message); err != nil {
		return s.commitFailure(mctx, cwd, err)
	}
	return nil
}

// renamedUpstreamText is how git refuses to push a branch whose upstream has another name.
const renamedUpstreamText = "upstream branch of your current branch does not match"

// Push pushes the current branch, setting its upstream when it has none or one of another name, as a renamed branch does. A rejection or pre-push hook failure becomes PUSH_REJECTED.
func (s *Service) Push(ctx context.Context, cwd string) error {
	mctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	// The user's own push.default would decide otherwise: "current" pushes without ever setting an upstream, and "upstream" pushes a branch that tracks the base it started from into that base.
	if _, err := s.runPush(mctx, cwd, "-c", "push.default=simple", "push"); err != nil {
		if strings.Contains(err.Error(), "no upstream") || strings.Contains(err.Error(), "set-upstream") {
			_, err2 := s.runPush(mctx, cwd, "push", "-u", "origin", "HEAD")
			return pushFailure(err2)
		}
		if strings.Contains(err.Error(), renamedUpstreamText) {
			_, err2 := s.runPush(mctx, cwd, "push", "-u", s.BranchRemote(mctx, cwd, s.CurrentBranch(mctx, cwd)), "HEAD")
			return pushFailure(err2)
		}
		return pushFailure(err)
	}
	return nil
}

// ForcePush replaces the branch of the same name on the remote with the current branch, never one of another name: a branch that tracks the base it started from would otherwise replace that base. Only a checked out pull request goes to the branch it came from. It uses --force-with-lease, which git refuses when the remote branch moved since this checkout last fetched it. Kaji fetches by itself, so --force-if-includes also refuses commits that were fetched but never part of this branch.
func (s *Service) ForcePush(ctx context.Context, cwd string) error {
	mctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	// The user's own push.default would decide otherwise: "upstream" pushes into the branch that is tracked, and "matching" pushes every branch.
	args := []string{"-c", "push.default=current", "push", "--force-with-lease"}
	branch, dest, tip := pullRequestPushTarget(mctx, cwd)
	if dest != "" {
		// git looks for the fetched commits in the reflog of the local branch named like the remote one, which is not the branch pushed here.
		if !everInBranch(mctx, cwd, branch, tip) {
			return &protocol.CheckoutError{Code: protocol.CheckoutErrPushRejected, Message: behindRemoteMessage}
		}
		_, err := s.runPush(mctx, cwd, "push", "--force-with-lease="+dest+":"+tip)
		return pushFailure(err)
	}
	if upstream := strings.TrimSpace(runGitOut(mctx, cwd, "config", "--get", "branch."+branch+".merge")); upstream != "" && upstream != "refs/heads/"+branch {
		// Push does the same: from here on the branch is compared with its own.
		args = append(args, "-u")
	}
	_, err := s.runPush(mctx, cwd, append(args, "--force-if-includes")...)
	if err != nil && strings.Contains(err.Error(), "unknown option `force-if-includes") {
		// git before 2.30 has only the lease.
		_, err = s.runPush(mctx, cwd, args...)
	}
	return pushFailure(err)
}

// pullRequestPushTarget returns the current branch and, for a checked out pull request whose branch has another name on its remote (configurePullRequestRemotes), the remote ref it is pushed to and the commit its upstream has that ref at. dest is empty otherwise.
func pullRequestPushTarget(ctx context.Context, cwd string) (branch, dest, tip string) {
	config := func(key string) string {
		return strings.TrimSpace(runGitOut(ctx, cwd, "config", "--get", key))
	}
	branch = currentBranch(ctx, cwd)
	upstream := config("branch." + branch + ".merge")
	if branch == "" || upstream == "" || upstream == "refs/heads/"+branch {
		return branch, "", ""
	}
	if config("remote."+config("branch."+branch+".pushRemote")+".push") != "HEAD:"+upstream {
		return branch, "", ""
	}
	tip, err := revParse(ctx, cwd, "@{upstream}")
	if err != nil {
		return branch, "", ""
	}
	return branch, upstream, tip
}

// everInBranch reports whether commit is or was part of the local branch, which its reflog tells after a rewrite.
func everInBranch(ctx context.Context, cwd, branch, commit string) bool {
	ref := "refs/heads/" + branch
	had := strings.Fields(runGitOut(ctx, cwd, "rev-list", "--walk-reflogs", "--max-count=1000", ref, "--"))
	missing, err := runGit(ctx, cwd, append([]string{"rev-list", "--max-count=1", commit, "--not", ref}, had...)...)
	return err == nil && strings.TrimSpace(missing) == ""
}

func (s *Service) Pull(ctx context.Context, cwd string) error {
	mctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	err := s.pull(mctx, cwd, []string{"pull", "--ff-only"}, []string{"merge", "--ff-only", "@{upstream}"})
	if err != nil {
		if st := s.LocalStatus(mctx, cwd, ""); st.Ahead > 0 && st.Behind > 0 {
			return NewCheckoutError(protocol.CheckoutErrDiverged, fmt.Sprintf("%s and %s have different commits (%d only here, %d only there), so the branch cannot simply move forward", st.Branch, st.Upstream, st.Ahead, st.Behind))
		}
	}
	return err
}

// PullRebase replays the local commits onto the upstream branch of a diverged checkout. A rebase that stops on conflicts stays paused, so the checkout status reports it for a session to resolve.
func (s *Service) PullRebase(ctx context.Context, cwd string) error {
	mctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	return s.pull(mctx, cwd, []string{"pull", "--rebase"}, []string{"rebase", "@{upstream}"})
}

// branchStash is the newest stash made on the branch that cwd has checked out, or "" when there are no stashes at all. All worktrees of a repository share their stashes, so the newest one can be the work of another.
func branchStash(ctx context.Context, cwd string) (string, error) {
	out, err := runGit(ctx, cwd, "stash", "list", "--format=%gs")
	if err != nil || out == "" {
		return "", err
	}
	branch := currentBranch(ctx, cwd)
	if branch == "" {
		branch = "(no branch)"
	}
	stashes := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	for i, subject := range stashes {
		made, ok := strings.CutPrefix(subject, "WIP on ")
		if !ok {
			if made, ok = strings.CutPrefix(subject, "On "); !ok {
				continue
			}
		}
		made, _, _ = strings.Cut(made, ": ")
		// git before 2.36 writes only what follows the last slash.
		if made == branch || strings.HasSuffix(branch, "/"+made) && !localBranchExists(ctx, cwd, made) {
			return fmt.Sprintf("stash@{%d}", i), nil
		}
	}
	return "", fmt.Errorf("no stash was made on the current branch. The newest is %q; `git stash pop stash@{0}` applies it here anyway", stashes[0])
}

// Stash runs git stash push / pop / list. Push leaves the daemon's own home out and refuses while a merge, rebase, cherry-pick or revert is unfinished, which git would drop, and pop takes the newest stash of the current branch.
func (s *Service) Stash(ctx context.Context, cwd, action, message string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "pop":
		mctx, cancel := withMutationTimeout(ctx)
		defer cancel()
		before := unmergedFiles(mctx, cwd)
		args := []string{"stash", "pop"}
		if entry, err := branchStash(mctx, cwd); err != nil {
			return "", err
		} else if entry != "" {
			args = append(args, entry)
		}
		out, err := runGit(mctx, cwd, args...)
		if files := unmergedFiles(context.WithoutCancel(ctx), cwd); err != nil && len(before) == 0 && len(files) > 0 {
			return out, &protocol.CheckoutError{Code: protocol.CheckoutErrMergeConflict, Message: "The stash conflicts with the current files, which now hold conflict markers. The stash entry is kept", ConflictFiles: files}
		}
		return out, err
	case "list":
		return runGit(ctx, cwd, "stash", "list")
	default:
		mctx, cancel := withMutationTimeout(ctx)
		defer cancel()
		args := []string{"stash", "push", "-u"}
		if strings.TrimSpace(message) != "" {
			args = append(args, "-m", message)
		}
		root, err := s.RepoRoot(mctx, cwd)
		if err != nil {
			return "", err
		}
		if err := refuseUnfinished(mctx, cwd); err != nil {
			return "", err
		}
		if home := s.homeIn(root); slices.Contains(home, ".") {
			return "", fmt.Errorf("%s belongs to Kaji itself, which is using it; nothing was stashed", root)
		} else if len(home) > 0 {
			args = append(append(args, "--", ":/"), exceptPaths(home)...)
		}
		return runGit(mctx, cwd, args...)
	}
}

// CreateWorktree creates a new git worktree on a new or existing branch. A new branch starts from WorktreeStart.
func (s *Service) CreateWorktree(ctx context.Context, repoRoot, branch, baseBranch, targetDir string) (string, error) {
	return s.AddWorktree(ctx, repoRoot, branch, s.WorktreeStart(ctx, repoRoot, branch, baseBranch), targetDir)
}

// WorktreeStart returns the revision a new worktree on branch starts from. A base branch is fetched from origin first, and the commit origin has is the start when the local base is merely behind it or missing. The local base itself is never moved, and stays the start when it has commits origin lacks or origin cannot be reached. An existing branch, or a base that is not a branch, needs no fetch and returns baseBranch.
func (s *Service) WorktreeStart(ctx context.Context, repoRoot, branch, baseBranch string) string {
	if baseBranch == "" || baseBranch == "HEAD" || strings.HasPrefix(baseBranch, "-") || s.LocalBranchExists(ctx, repoRoot, branch) || s.RemoteURL(ctx, repoRoot) == "" {
		return baseBranch
	}
	s.fetchMissingCommit(ctx, repoRoot, baseBranch)
	local, remote := "refs/heads/"+baseBranch, "refs/remotes/origin/"+baseBranch
	hasLocal := s.refExists(ctx, repoRoot, local)
	if !hasLocal && !s.refExists(ctx, repoRoot, remote) && s.resolvesToCommit(ctx, repoRoot, baseBranch) {
		return baseBranch
	}
	if err := s.FetchBranch(ctx, repoRoot, baseBranch); err != nil {
		s.Log.Info("new worktree starts from the local base branch: fetching it from origin failed", "repo", repoRoot, "base", baseBranch, "err", err)
		return baseBranch
	}
	if hasLocal && (!s.IsAncestor(ctx, repoRoot, local, remote) || s.IsAncestor(ctx, repoRoot, remote, local)) {
		return baseBranch
	}
	// A commit rather than origin/<base>, which would become the new branch's upstream.
	commit, err := revParse(ctx, repoRoot, remote)
	if err != nil {
		return baseBranch
	}
	return commit
}

// WorktreeStartCommit is the commit of WorktreeStart for a new branch from baseBranch, empty when there is none.
func (s *Service) WorktreeStartCommit(ctx context.Context, repoRoot, baseBranch string) string {
	commit, err := revParse(ctx, repoRoot, s.WorktreeStart(ctx, repoRoot, "", baseBranch)+"^{commit}")
	if err != nil {
		return ""
	}
	return commit
}

// AddWorktree creates a new git worktree on branch, which starts from the revision start (HEAD when empty) unless it exists already. flags are more options for git worktree add.
func (s *Service) AddWorktree(ctx context.Context, repoRoot, branch, start, targetDir string, flags ...string) (string, error) {
	if branch == "" {
		branch = s.AutoBranchName("workspace")
	}
	if err := s.CheckNewWorktree(ctx, branch, start); err != nil {
		return "", err
	}
	if targetDir == "" {
		targetDir = s.WorktreeDir(repoRoot, branch)
	}
	if err := os.MkdirAll(filepath.Dir(targetDir), 0o755); err != nil {
		return "", err
	}
	// Check if branch already exists.
	_, existsErr := runGit(ctx, repoRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	if existsErr == nil {
		if err := s.addWorktree(ctx, repoRoot, targetDir, branch, false, slices.Concat(flags, []string{targetDir, branch})...); err != nil {
			return "", err
		}
		return targetDir, nil
	}
	newBranch := branchMissing(ctx, repoRoot, branch)
	args := slices.Concat(flags, []string{"-b", branch})
	if _, remoteBranch, _ := strings.Cut(start, "/"); remoteBranch != branch {
		// A start like origin/main would become the upstream, which the new branch must not be pushed to.
		args = append(args, "--no-track")
	}
	args = append(args, targetDir)
	if start != "" {
		args = append(args, s.branchRef(ctx, repoRoot, start))
	}
	if err := s.addWorktree(ctx, repoRoot, targetDir, branch, newBranch, args...); err != nil {
		return "", err
	}
	return targetDir, nil
}

// RemoveWorktree removes a git worktree cleanly. Shared directory links are unlinked first so even a forced removal never deletes what they point at in the main checkout, and are put back when git refuses the removal. Commits that only a detached HEAD holds need force like uncommitted files do, and so does the work of a repository inside the worktree, which git deletes without a word when its folder is ignored.
// Once git had begun to delete files it fails with a *PartialRemovalError.
func (s *Service) RemoveWorktree(ctx context.Context, repoRoot, worktreeDir string, force bool) error {
	if _, ok := ctx.Deadline(); !ok {
		// A client that goes away would leave the worktree half deleted.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), worktreeRemoveTimeout)
		defer cancel()
	}
	if !force {
		if err := s.refuseLosingWorkGitIgnores(ctx, repoRoot, worktreeDir); err != nil {
			return err
		}
	}
	links, err := s.unlinkSharedDirectories(ctx, worktreeDir)
	if err != nil {
		return err
	}
	// git looks for new files the way git status does, so a user who has it leave them out would lose them.
	args := []string{"-c", "status.showUntrackedFiles=normal", "worktree", "remove"}
	if !force {
		if force, err = s.submodulesMayGo(ctx, repoRoot, worktreeDir); err != nil {
			restoreSharedLinks(links)
			return err
		}
	}
	if force {
		args = append(args, "--force")
	}
	args = append(args, worktreeDir)
	record := worktreeRecord(worktreeDir)
	if _, err := runGit(ctx, repoRoot, args...); err != nil {
		restoreSharedLinks(links)
		if ctx.Err() != nil {
			return &PartialRemovalError{Err: fmt.Errorf("git worktree remove did not finish: %w", ctx.Err())}
		}
		// git refuses before it touches anything. When a file will not go it still drops its record of the worktree at the end.
		if _, statErr := os.Stat(record); record != "" && errors.Is(statErr, fs.ErrNotExist) {
			return &PartialRemovalError{Err: err}
		}
		return err
	}
	if !filepath.IsAbs(worktreeDir) {
		worktreeDir = filepath.Join(repoRoot, worktreeDir)
	}
	s.forgetCheckout(worktreeDir)
	return nil
}

// forgetCheckout drops what is known about the pull requests and commits of a checkout that is gone, or of folders in it.
func (s *Service) forgetCheckout(dir string) {
	for _, known := range []*sync.Map{&s.foundPRs, &s.unmerged} {
		known.Range(func(cwd, _ any) bool {
			if within(dir, cwd.(string)) {
				known.Delete(cwd)
			}
			return true
		})
	}
}

// submodulesMayGo reports whether the worktree at worktreeDir has submodules, for which git removes it only by force, and fails when it has the changes for which git would refuse any other worktree. The work inside the submodules was looked for before.
func (s *Service) submodulesMayGo(ctx context.Context, repoRoot, worktreeDir string) (bool, error) {
	if !filepath.IsAbs(worktreeDir) {
		worktreeDir = filepath.Join(repoRoot, worktreeDir)
	}
	// git also takes the last part of a worktree's path as its name. It answers for one that is not there.
	if _, err := os.Stat(worktreeDir); err != nil {
		return false, nil
	}
	subs, err := submodules(ctx, worktreeDir)
	if err != nil || len(subs) == 0 {
		return false, nil
	}
	status, err := runGit(ctx, worktreeDir, "--no-optional-locks", "status", "--porcelain", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(status) != "" {
		return false, fmt.Errorf("worktree %s contains modified or untracked files, use force to delete it", filepath.Base(worktreeDir))
	}
	return true, nil
}

// refuseLosingWorkGitIgnores fails when the worktree at worktreeDir has work that git removes without a word: commits of a detached HEAD that no branch or tag holds, with the reflog that still names them, repositories inside it, and changed files it was told to skip.
func (s *Service) refuseLosingWorkGitIgnores(ctx context.Context, repoRoot, worktreeDir string) error {
	entries, err := s.ListWorktrees(ctx, repoRoot)
	if err != nil {
		return err
	}
	abs := worktreeDir
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(repoRoot, abs)
	}
	for _, e := range entries {
		// git takes the last part of a worktree's path as its name too.
		if e.Main || !samePath(e.Path, abs) && !strings.HasSuffix(e.Path, "/"+filepath.ToSlash(worktreeDir)) {
			continue
		}
		if err := s.RefuseLosingRepositories(ctx, e.Path); err != nil {
			return err
		}
		if hidden, err := s.HiddenChanges(ctx, e.Path); err != nil {
			return err
		} else if len(hidden) > 0 {
			return fmt.Errorf("worktree %s has changes in %s that git was told to skip; copy them elsewhere or remove it with force", filepath.Base(e.Path), strings.Join(hidden[:min(3, len(hidden))], ", "))
		}
		if e.Branch != "" {
			continue
		}
		out, err := runGit(ctx, repoRoot, "rev-list", "--max-count=1", e.Head, "--not", "--branches", "--remotes", "--tags")
		if err != nil {
			return err
		}
		if commit := strings.TrimSpace(out); commit != "" {
			return fmt.Errorf("worktree %s has no branch checked out, and no branch or tag holds its commit %.12s; create a branch there or remove it with force", filepath.Base(e.Path), commit)
		}
	}
	return nil
}

// PartialRemovalError is a removal of a worktree that failed after files of it may have been deleted. git no longer removes what is left, FinishWorktreeRemoval does, and RestorePartialWorktree makes it whole again.
type PartialRemovalError struct{ Err error }

func (e *PartialRemovalError) Error() string { return e.Err.Error() }
func (e *PartialRemovalError) Unwrap() error { return e.Err }

// worktreeRecord is the directory in the main repository that makes worktreeDir a worktree of it, "" when worktreeDir is none.
func worktreeRecord(worktreeDir string) string {
	b, err := os.ReadFile(filepath.Join(worktreeDir, ".git"))
	record, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
	if err != nil || !ok {
		return ""
	}
	if !filepath.IsAbs(record) {
		record = filepath.Join(worktreeDir, record)
	}
	return record
}

// WorktreeForgotten reports whether git no longer knows worktreeDir as a worktree, as after a removal that failed on a file: git drops its record at the end, and cannot tell the files left there apart any more.
func WorktreeForgotten(worktreeDir string) bool {
	record := worktreeRecord(worktreeDir)
	if record == "" {
		record = filepath.Join(worktreeDir, ".git")
	}
	_, err := os.Stat(record)
	return errors.Is(err, fs.ErrNotExist)
}

// FinishWorktreeRemoval deletes what a removal that failed with a *PartialRemovalError left at worktreeDir. A link to a shared directory goes, what it leads to stays. Without force it refuses while git still finds changed or new files.
func (s *Service) FinishWorktreeRemoval(ctx context.Context, repoRoot, worktreeDir string, force bool) error {
	// Only a checkout of its own has a directory there. git refuses to remove one, but a removal that ran out of time does not tell why it ended.
	if fi, err := os.Lstat(filepath.Join(worktreeDir, ".git")); err == nil && fi.IsDir() {
		return fmt.Errorf("%s is a repository, not a worktree", worktreeDir)
	}
	// git may have been stopped while it was still looking for work that would be lost, and files may have changed since. Without its record git has been through the files.
	if record := worktreeRecord(worktreeDir); !force && record != "" {
		if _, err := os.Stat(record); err == nil {
			if err := s.refuseLosingWork(ctx, worktreeDir); err != nil {
				return &PartialRemovalError{Err: err}
			}
		}
	}
	entries, err := os.ReadDir(worktreeDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return &PartialRemovalError{Err: err}
	}
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return &PartialRemovalError{Err: fmt.Errorf("deleting the worktree did not finish: %w", err)}
		}
		if err := os.RemoveAll(filepath.Join(worktreeDir, e.Name())); err != nil {
			return &PartialRemovalError{Err: err}
		}
	}
	if err := os.Remove(worktreeDir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return &PartialRemovalError{Err: err}
	}
	return s.ForgetWorktree(ctx, repoRoot, worktreeDir)
}

// refuseLosingWork fails when worktreeDir, whose removal was cut short, has changed or new files. A tracked file that is missing went with the removal, which git begins only once it has found no such files; a .gitignore may be gone too then, so new files say nothing any more.
func (s *Service) refuseLosingWork(ctx context.Context, worktreeDir string) error {
	links, err := s.unlinkSharedDirectories(ctx, worktreeDir)
	if err != nil {
		return err
	}
	out, err := runGit(ctx, worktreeDir, "status", "--porcelain", "--untracked-files=normal")
	var begun, changed, untracked bool
	for line := range strings.Lines(out) {
		switch {
		case strings.HasPrefix(line, " D "):
			begun = true
		case strings.HasPrefix(line, "?? "):
			untracked = true
		default:
			changed = true
		}
	}
	if err == nil && (changed || untracked && !begun) {
		err = errors.New("the worktree has modified or untracked files")
	}
	if err != nil {
		restoreSharedLinks(links)
	}
	return err
}

var nonSlugRe = regexp.MustCompile(`[^a-z0-9]+`)

// maxSlug is how long the part of a worktree directory's name that comes from its branch can be.
const maxSlug = 40

func sanitizeSlug(input string) string {
	s := strings.ToLower(strings.TrimSpace(input))
	s = nonSlugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > maxSlug {
		s = strings.TrimRight(s[:maxSlug], "-")
	}
	if s == "" {
		return "task"
	}
	return s
}

// AutoBranchName derives a clean branch name from a task title or prompt, behind the prefix the user chose or kaji/. Tasks with the same title get different names, and the name is short enough that sanitizeSlug keeps its random end when it names the worktree directory.
func (s *Service) AutoBranchName(prompt string) string {
	prefix, id := s.chosenBranchPrefix(), uuid.NewString()[:8]
	if prefix == "" {
		prefix = protocol.DefaultBranchPrefix
	}
	slug, room := sanitizeSlug(prompt), maxSlug-len(id)-1-len(prefix)
	if len(slug) > room {
		slug = strings.TrimRight(slug[:max(room, 0)], "-")
	}
	if slug == "" {
		return prefix + id
	}
	return prefix + slug + "-" + id
}

// PrefixedBranchName is name behind the prefix the user chose, and name itself without one.
func (s *Service) PrefixedBranchName(name string) string {
	prefix := s.chosenBranchPrefix()
	return prefix + strings.TrimPrefix(name, prefix)
}

func (s *Service) chosenBranchPrefix() string {
	if s.BranchPrefix == nil {
		return ""
	}
	return s.BranchPrefix()
}

// BaseBranch is the branch new work in repo starts from when nobody names one: the one the user chose when repo has it, else the repository's default branch.
func (s *Service) BaseBranch(ctx context.Context, repo string) string {
	if base := s.ChosenBase(ctx, repo); base != "" {
		return base
	}
	return s.DefaultBranch(ctx, repo)
}

// ChosenBase is the branch the user chose for new work when repo has it, else "".
func (s *Service) ChosenBase(ctx context.Context, repo string) string {
	if s.Base == nil {
		return ""
	}
	base := s.Base()
	if base == "" || !s.HasBranch(ctx, repo, base) {
		return ""
	}
	return base
}

// CheckBranchName refuses a name git does not take for a branch. It is about no repository, and check-ref-format --branch reads the one around the folder the daemon was started in and fails for every name when that one is damaged or gone. What only --branch refuses is refused here.
func (s *Service) CheckBranchName(ctx context.Context, name string) error {
	return checkBranchName(ctx, name)
}

// CheckNewWorktree refuses the name of a branch, and a base for it to start from, that git would not take for one. A name like --force is an option to git.
func (s *Service) CheckNewWorktree(ctx context.Context, branch, base string) error {
	if strings.HasPrefix(base, "-") {
		return fmt.Errorf("invalid base branch %q", base)
	}
	return checkBranchName(ctx, branch)
}

func checkBranchName(ctx context.Context, name string) error {
	if name == "HEAD" || strings.HasPrefix(name, "-") {
		return fmt.Errorf("invalid branch name %q", name)
	}
	if _, err := runGit(ctx, "", "check-ref-format", "refs/heads/"+name); err != nil {
		return fmt.Errorf("invalid branch name %q", name)
	}
	return nil
}

// CheckBranchDefaults refuses a branch prefix or a base branch in next that differs from the one in current and that git would refuse once new work starts. It takes the space around both away.
func CheckBranchDefaults(ctx context.Context, next *protocol.WorktreesConfig, current protocol.WorktreesConfig) error {
	next.BranchPrefix, next.Base = strings.TrimSpace(next.BranchPrefix), strings.TrimSpace(next.Base)
	if prefix := next.BranchPrefix; prefix != "" && prefix != strings.TrimSpace(current.BranchPrefix) {
		if len(prefix) > protocol.MaxBranchPrefix {
			return fmt.Errorf("the prefix of new branches can have %d characters: %s", protocol.MaxBranchPrefix, prefix)
		}
		if checkBranchName(ctx, prefix+"a") != nil {
			return fmt.Errorf("a branch cannot begin with %q", prefix)
		}
	}
	if next.Base != "" && next.Base != strings.TrimSpace(current.Base) {
		return checkBranchName(ctx, next.Base)
	}
	return nil
}

// lookupGitHubPR reads the pull request of the branch checked out at cwd, and returns nil without an error when gh says that there is none.
func (s *Service) lookupGitHubPR(ctx context.Context, cwd string) (*protocol.PullRequestInfo, error) {
	out, err := runGHTimeout(ctx, cwd, 4*time.Second, "pr", "view", "--json", "number,title,body,state,url,isDraft,headRefName,headRefOid,baseRefName,author,statusCheckRollup,autoMergeRequest,mergedAt")
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "no pull requests found") {
			return nil, nil
		}
		if isForgeRateLimit(err) {
			if pr, restErr := s.lookupGitHubPRREST(ctx, cwd); restErr == nil {
				return pr, nil
			} else if !errors.Is(restErr, errNoGitHubRemote) {
				return nil, restErr
			}
		}
		return nil, err
	}
	var raw struct {
		Number           int        `json:"number"`
		Title            string     `json:"title"`
		Body             string     `json:"body"`
		State            string     `json:"state"`
		URL              string     `json:"url"`
		IsDraft          bool       `json:"isDraft"`
		MergedAt         *time.Time `json:"mergedAt"`
		HeadRefName      string     `json:"headRefName"`
		HeadRefOid       string     `json:"headRefOid"`
		AutoMergeRequest any        `json:"autoMergeRequest"`
		BaseRefName      string     `json:"baseRefName"`
		Author           struct {
			Login string `json:"login"`
		} `json:"author"`
		StatusCheckRollup ghStatusRollup `json:"statusCheckRollup"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	if raw.Number == 0 {
		return nil, nil
	}
	pr := &protocol.PullRequestInfo{
		Number:     raw.Number,
		Title:      raw.Title,
		Body:       raw.Body,
		State:      strings.ToLower(raw.State),
		URL:        raw.URL,
		Author:     raw.Author.Login,
		HeadBranch: raw.HeadRefName,
		HeadSHA:    raw.HeadRefOid,
		MergedAt:   raw.MergedAt,
		AutoMerge:  raw.AutoMergeRequest != nil,
		BaseBranch: raw.BaseRefName,
		Draft:      raw.IsDraft,
		UpdatedAt:  time.Now().UTC(),
	}
	pr.Checks = raw.StatusCheckRollup.checks()
	return pr, nil
}

var githubPRURL = regexp.MustCompile(`https?://\S+/pull/(\d+)`)

// CreatePR opens a GitHub pull request via gh CLI. A pull request that cannot be read back right away is described from the URL gh printed.
func (s *Service) CreatePR(ctx context.Context, cwd, title, body, base string, draft bool) (*protocol.PullRequestInfo, error) {
	args := []string{"pr", "create", "--title", title, "--body", body}
	if base != "" {
		args = append(args, "--base", base)
	}
	if draft {
		args = append(args, "--draft")
	}
	stdout, msg, err := runGitHubCLI(ctx, cwd, args...)
	if errors.Is(err, errNoGitHubCLI) {
		return nil, err
	}
	out := strings.TrimSpace(msg + "\n" + string(stdout))
	if err != nil {
		return nil, forgeCLIFailure(ctx, cwd, "gh", "pr create", cmp.Or(out, err.Error()))
	}
	if pr, err := s.lookupGitHubPR(ctx, cwd); err == nil && pr != nil {
		return pr, nil
	}
	m := githubPRURL.FindStringSubmatch(out)
	if m == nil {
		return nil, errors.New("gh reported a created pull request but returned no URL")
	}
	n, _ := strconv.Atoi(m[1])
	return &protocol.PullRequestInfo{Number: n, Title: title, Body: body, State: "open", URL: m[0], BaseBranch: base, Draft: draft}, nil
}

// MergePR squash-merges a pull request via gh CLI.
func (s *Service) MergePR(ctx context.Context, cwd string, number int) error {
	return s.MergePRWithMethod(ctx, cwd, number, protocol.MergeMethodSquash)
}

// MergeBranch merges branch into the currently checked-out branch of cwd (used by Arena Winner Adoption). It refuses while no branch is checked out or another operation is unfinished there or tracked files have uncommitted changes, and a failed merge leaves cwd as it was.
func (s *Service) MergeBranch(ctx context.Context, cwd, branch string) (string, error) {
	if strings.TrimSpace(branch) == "" {
		return "", errors.New("branch is required")
	}
	if err := s.readyToMerge(ctx, cwd); err != nil {
		return "", err
	}
	if s.CurrentBranch(ctx, cwd) == "" {
		return "", NewCheckoutError(protocol.CheckoutErrNoTargetBranch, cwd+" has no branch checked out, so no branch would get the work: check out the one to merge into first")
	}
	mctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	head := headCommit(mctx, cwd)
	out, err := runGit(mctx, cwd, "merge", "--no-edit", mergeName(mctx, cwd, "refs/heads/"+branch))
	if err != nil {
		err = s.undoMerge(ctx, cwd, head, "refs/heads/"+branch, true, err, "merge conflict")
		var conflict *protocol.CheckoutError
		if errors.As(err, &conflict) && len(conflict.ConflictFiles) > 0 {
			conflict.Message += " in " + strings.Join(conflict.ConflictFiles, ", ")
		}
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// ListGitHubIssues returns GitHub issues for the repository at cwd via the gh CLI (GitHub only).
func (s *Service) ListGitHubIssues(ctx context.Context, cwd, state string, limit int) ([]protocol.ForgeIssue, error) {
	if state == "" {
		state = "open"
	}
	limit = pageLimit(limit, 30, 100)
	out, err := runGHTimeout(ctx, cwd, 8*time.Second, "issue", "list",
		"--state", state,
		"--limit", strconv.Itoa(limit),
		"--json", "number,title,body,state,url,author,labels,updatedAt",
	)
	if err != nil {
		if isForgeRateLimit(err) {
			if issues, restErr := s.listGitHubIssuesREST(ctx, cwd, state, limit); restErr == nil {
				return issues, nil
			} else if !errors.Is(restErr, errNoGitHubRemote) {
				return nil, restErr
			}
		}
		return nil, err
	}
	var raw []struct {
		Number    int       `json:"number"`
		Title     string    `json:"title"`
		Body      string    `json:"body"`
		State     string    `json:"state"`
		URL       string    `json:"url"`
		UpdatedAt time.Time `json:"updatedAt"`
		Author    struct {
			Login string `json:"login"`
		} `json:"author"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	res := make([]protocol.ForgeIssue, 0, len(raw))
	for _, r := range raw {
		labels := make([]string, 0, len(r.Labels))
		for _, l := range r.Labels {
			if l.Name != "" {
				labels = append(labels, l.Name)
			}
		}
		res = append(res, protocol.ForgeIssue{
			Provider:   "github",
			Number:     r.Number,
			Identifier: fmt.Sprintf("#%d", r.Number),
			Title:      r.Title,
			Body:       r.Body,
			State:      strings.ToLower(r.State),
			URL:        r.URL,
			Author:     r.Author.Login,
			Labels:     labels,
			UpdatedAt:  r.UpdatedAt,
		})
	}
	return res, nil
}

// trackerClient asks Linear and Jira.
var trackerClient = &http.Client{Timeout: 20 * time.Second}

// linearAPIURL is replaced by tests.
var linearAPIURL = "https://api.linear.app/graphql"

// ListLinearIssues reads the host's Linear task feed through the official GraphQL API.
// The token is kept in the daemon environment so it never crosses the client RPC.
func (s *Service) ListLinearIssues(ctx context.Context, state string, limit int) ([]protocol.ForgeIssue, error) {
	token := ""
	if s.LinearToken != nil {
		token = strings.TrimSpace(s.LinearToken(ctx))
	}
	if token == "" {
		token = strings.TrimSpace(os.Getenv("LINEAR_API_TOKEN"))
	}
	if token == "" {
		return nil, errors.New("Linear is not connected: sign in to it under Settings > Integrations, or set LINEAR_API_TOKEN for the daemon")
	}
	limit = pageLimit(limit, 30, 100)
	query := `query($first:Int!,$filter:IssueFilter){issues(first:$first,orderBy:updatedAt,filter:$filter){nodes{identifier,title,description,url,updatedAt,creator{name},state{name,type},labels{nodes{name}}}}}`
	open := state == "" || state == "open"
	variables := map[string]any{"first": limit}
	if open {
		// Leaving them out only afterwards would fill the page with what was finished lately.
		variables["filter"] = map[string]any{"state": map[string]any{"type": map[string]any{"nin": []string{"completed", "canceled"}}}}
	}
	body, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, linearAPIURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	// Linear takes OAuth tokens as bearer tokens and refuses its personal API keys written that way.
	if !strings.HasPrefix(token, "lin_api_") && !strings.HasPrefix(strings.ToLower(token), "bearer ") {
		token = "Bearer " + token
	}
	req.Header.Set("Authorization", token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := trackerClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("linear issues: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("linear issues: HTTP %s", resp.Status)
	}
	var payload struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
		Data struct {
			Issues struct {
				Nodes []struct {
					Identifier string    `json:"identifier"`
					Title      string    `json:"title"`
					Body       string    `json:"description"`
					URL        string    `json:"url"`
					UpdatedAt  time.Time `json:"updatedAt"`
					Creator    struct {
						Name string `json:"name"`
					} `json:"creator"`
					State  struct{ Name, Type string } `json:"state"`
					Labels struct {
						Nodes []struct {
							Name string `json:"name"`
						} `json:"nodes"`
					} `json:"labels"`
				} `json:"nodes"`
			} `json:"issues"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	if len(payload.Errors) > 0 {
		return nil, errors.New(payload.Errors[0].Message)
	}
	out := make([]protocol.ForgeIssue, 0, len(payload.Data.Issues.Nodes))
	for _, item := range payload.Data.Issues.Nodes {
		labels := make([]string, 0, len(item.Labels.Nodes))
		for _, label := range item.Labels.Nodes {
			if label.Name != "" {
				labels = append(labels, label.Name)
			}
		}
		out = append(out, protocol.ForgeIssue{
			Provider:   "linear",
			Identifier: item.Identifier,
			Title:      item.Title,
			Body:       item.Body,
			State:      strings.ToLower(item.State.Type),
			URL:        item.URL,
			Author:     item.Creator.Name,
			Labels:     labels,
			UpdatedAt:  item.UpdatedAt,
		})
	}
	if open {
		filtered := out[:0]
		for _, item := range out {
			if item.State != "completed" && item.State != "canceled" && item.State != "cancelled" {
				filtered = append(filtered, item)
			}
		}
		out = filtered
	}
	return out, nil
}

// ListJiraIssues reads Jira's standard issue search endpoint when Jira is configured.
func (s *Service) ListJiraIssues(ctx context.Context, state string, limit int) ([]protocol.ForgeIssue, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("JIRA_BASE_URL")), "/")
	token := strings.TrimSpace(os.Getenv("JIRA_API_TOKEN"))
	user := strings.TrimSpace(os.Getenv("JIRA_USER"))
	if baseURL == "" || token == "" || user == "" {
		return nil, errors.New("JIRA_BASE_URL, JIRA_USER, and JIRA_API_TOKEN are not configured")
	}
	limit = pageLimit(limit, 30, 100)
	query := `project is not EMPTY ORDER BY updated DESC`
	if state == "open" {
		query = `project is not EMPTY AND statusCategory != Done ORDER BY updated DESC`
	}
	// Atlassian removed /rest/api/3/search; its replacement returns only issue IDs unless fields are named.
	endpoint := baseURL + "/rest/api/3/search/jql?fields=summary,status,updated&jql=" + url.QueryEscape(query) + "&maxResults=" + strconv.Itoa(limit)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(user, token)
	req.Header.Set("Accept", "application/json")
	resp, err := trackerClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("jira issues: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("jira issues: HTTP %s", resp.Status)
	}
	var payload struct {
		Issues []struct {
			Key    string `json:"key"`
			Fields struct {
				Summary string `json:"summary"`
				Updated string `json:"updated"`
				Status  struct {
					Name string `json:"name"`
				} `json:"status"`
			} `json:"fields"`
		} `json:"issues"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	out := make([]protocol.ForgeIssue, 0, len(payload.Issues))
	for _, issue := range payload.Issues {
		status := strings.ToLower(issue.Fields.Status.Name)
		// Jira writes the zone as +0900, which RFC 3339 does not allow.
		updated, _ := time.Parse("2006-01-02T15:04:05.999-0700", issue.Fields.Updated)
		out = append(out, protocol.ForgeIssue{Provider: "jira", Identifier: issue.Key, Title: issue.Fields.Summary, State: status, URL: baseURL + "/browse/" + issue.Key, UpdatedAt: updated})
	}
	return out, nil
}
