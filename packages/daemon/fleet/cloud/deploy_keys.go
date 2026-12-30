//go:build !js

package cloud

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/packages/daemon/repo/gitremote"
)

// DeployKeys gives a node access to single GitHub repositories, with keys that end with the node. The account behind them never leaves this computer.
type DeployKeys interface {
	// Administers reports whether a repository is there and the account may give keys to it.
	Administers(ctx context.Context, repo string) (bool, error)
	// AddKey lets a public key read and write one repository, named owner/repo.
	AddKey(ctx context.Context, repo, title, publicKey string) error
	// RemoveKey removes the keys called title from a repository; it succeeds when there is none.
	RemoveKey(ctx context.Context, repo, title string) error
}

// GitHub manages deploy keys with the gh CLI of this computer, under the account that is signed in there.
type GitHub struct {
	// Run replaces the CLI (tests).
	Run func(ctx context.Context, args ...string) (string, error)
}

// NewGitHub uses the installed CLI.
func NewGitHub() GitHub { return GitHub{Run: runGH} }

func runGH(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "gh", args...).Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		if text := strings.TrimSpace(string(exit.Stderr)); text != "" {
			err = errors.New(text)
		}
	}
	return string(out), err
}

func (g GitHub) gh(ctx context.Context, args ...string) (string, error) {
	out, err := g.Run(ctx, append([]string{"api"}, args...)...)
	if errors.Is(err, exec.ErrNotFound) {
		return "", errors.New("the gh CLI is not installed on this computer")
	}
	return out, err
}

func (g GitHub) Administers(ctx context.Context, repo string) (bool, error) {
	out, err := g.gh(ctx, "repos/"+repo, "--jq", ".permissions.admin")
	if err != nil && strings.Contains(err.Error(), "HTTP 404") {
		return false, nil
	}
	return strings.TrimSpace(out) == "true", err
}

func (g GitHub) AddKey(ctx context.Context, repo, title, publicKey string) error {
	out, err := g.gh(ctx, "repos/"+repo+"/keys", "-f", "title="+title, "-f", "key="+publicKey, "-F", "read_only=false")
	if why := refusal(out); err != nil && why != "" {
		return fmt.Errorf("%w: %s", err, why)
	}
	return err
}

// refusal returns the reasons in an answer of GitHub that turned a request down. gh prints only its headline as an error, such as "Validation Failed".
func refusal(answer string) string {
	if !gjson.Valid(answer) {
		return ""
	}
	errs := gjson.Get(answer, "errors")
	if !errs.IsArray() {
		return ""
	}
	var sb strings.Builder
	errs.ForEach(func(_, item gjson.Result) bool {
		var msg string
		switch {
		case item.IsObject():
			if m := item.Get("message"); m.Type == gjson.String {
				msg = m.Str
			}
		case item.Type == gjson.String:
			msg = item.Str
		}
		if msg != "" {
			if sb.Len() > 0 {
				sb.WriteString("; ")
			}
			sb.WriteString(msg)
		}
		return true
	})
	return sb.String()
}

func (g GitHub) RemoveKey(ctx context.Context, repo, title string) error {
	out, err := g.gh(ctx, "--paginate", "repos/"+repo+"/keys", "--jq", ".[] | [.id, .title] | @tsv")
	if err != nil {
		if strings.Contains(err.Error(), "HTTP 404") {
			return nil // the repository is gone, and its keys with it
		}
		return err
	}
	for line := range strings.Lines(out) {
		if id, name, _ := strings.Cut(strings.TrimRight(line, "\r\n"), "\t"); name == title {
			if _, e := g.gh(ctx, "-X", "DELETE", "repos/"+repo+"/keys/"+id); e != nil && !strings.Contains(e.Error(), "HTTP 404") {
				err = errors.Join(err, e)
			}
		}
	}
	return err
}

func isGitHubName(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// GitHubRepo is gitHubRepo for other packages.
func GitHubRepo(address string) string { return gitHubRepo(address) }

// SpelledRepo is gitHubRepo in the letters of the address. Git compares addresses letter by letter.
func SpelledRepo(address string) string {
	repo := gitHubRepo(address)
	if i := strings.LastIndex(strings.ToLower(address), repo); repo != "" && i >= 0 {
		return address[i : i+len(repo)]
	}
	return repo
}

// gitHubRepo returns the owner/repo of a GitHub address, which may also be written that short, or "" for any other.
func gitHubRepo(address string) string {
	owner, repo := "", ""
	if r, ok := gitremote.Parse(address); ok && !r.Local() {
		if !gitremote.Same(address, "https://github.com/"+r.Owner()+"/"+r.Repo()) {
			return ""
		}
		owner, repo = r.Owner(), r.Repo()
	} else {
		owner, repo, _ = strings.Cut(strings.TrimSuffix(strings.Trim(address, "/"), ".git"), "/")
	}
	if !isGitHubName(owner) || !isGitHubName(repo) {
		return ""
	}
	var buf [128]byte
	total := len(owner) + 1 + len(repo)
	var out []byte
	if total <= len(buf) {
		out = buf[:total]
	} else {
		out = make([]byte, total)
	}
	for i := 0; i < len(owner); i++ {
		c := owner[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		out[i] = c
	}
	out[len(owner)] = '/'
	off := len(owner) + 1
	for i := 0; i < len(repo); i++ {
		c := repo[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		out[off+i] = c
	}
	return string(out)
}
