//go:build !js

package git

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestForgeCLIFailureNamesWhatIsMissing(t *testing.T) {
	for _, c := range []struct {
		bin, said, forge string
		code             protocol.CheckoutErrorCode
	}{
		{"gh", "no git remotes found", "github", protocol.CheckoutErrNoForge},
		{"gh", "failed to run git: fatal: not a git repository (or any of the parent directories): .git", "github", protocol.CheckoutErrNotGitRepo},
		{"gh", "none of the git remotes configured for this repository point to a known GitHub host. To tell gh about a new GitHub host, please use `gh auth login`", "github", protocol.CheckoutErrForgeUnknownHost},
		{"gh", "To get started with GitHub CLI, please run:  gh auth login", "github", protocol.CheckoutErrForgeSignedOut},
		{"gh", "HTTP 401: Bad credentials (https://api.github.com/graphql)", "github", protocol.CheckoutErrForgeSignedOut},
		{"glab", "GET https://gitlab.com/api/v4/user: 401 Unauthorized", "gitlab", protocol.CheckoutErrForgeSignedOut},
		{"gh", "Your token has not been granted the required scopes. To request it, run:  gh auth refresh -s read:project", "", ""},
		{"gh", "HTTP 404: Not Found", "", ""},
	} {
		err := forgeCLIFailure(t.Context(), "", c.bin, "repo view", c.said)
		if want := c.bin + " repo view: " + c.said; err.Error() != want {
			t.Errorf("the message is %q, want %q", err, want)
		}
		refused, _ := errors.AsType[*protocol.CheckoutError](err)
		if c.code == "" {
			if refused != nil {
				t.Errorf("%q has the code %s", c.said, refused.Code)
			}
			continue
		}
		if refused == nil || refused.Code != c.code || refused.Forge != c.forge {
			t.Errorf("%q: %+v, want %s of %s", c.said, refused, c.code, c.forge)
		}
	}
}

// A self-hosted server has to be named in the command that signs in, so the refusal says which one it was.
func TestASignedOutForgeNamesItsHost(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the command line is a shell script")
	}
	const signIn = "To get started with GitHub CLI, please run:  gh auth login"
	for _, c := range []struct{ name, bin, origin, said, host string }{
		{"GitLab of one's own", "glab", "git@gitlab.acme.com:acme/rocket.git", "GET https://gitlab.acme.com/api/v4/user: 401 Unauthorized", "gitlab.acme.com"},
		{"a port", "glab", "", "GET https://gitlab.acme.com:8443/api/v4/user: 401 Unauthorized", "gitlab.acme.com:8443"},
		{"GitHub Enterprise by the repository", "gh", "https://github.acme.com/acme/rocket.git", signIn, "github.acme.com"},
		{"another server than that of the repository", "gh", "https://github.com/acme/rocket.git", "HTTP 401: Bad credentials (https://github.acme.com/api/graphql)", "github.acme.com"},
		{"the API of GitHub", "gh", "https://github.com/acme/rocket.git", "HTTP 401: Bad credentials (https://api.github.com/graphql)", "github.com"},
		{"a tenant of GitHub", "gh", "", "HTTP 401: Bad credentials (https://api.acme.ghe.com/graphql)", "acme.ghe.com"},
		{"no repository and no address", "gh", "", signIn, ""},
	} {
		dir := t.TempDir()
		if c.origin != "" {
			dir, _ = newForgeRepo(t, c.origin, "work")
		}
		bin := t.TempDir()
		if err := os.WriteFile(filepath.Join(bin, c.bin), []byte("#!/bin/sh\necho '"+c.said+"' >&2\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		_, err := runForgeCLI(t.Context(), dir, c.bin, "api", "user")
		if refused, _ := errors.AsType[*protocol.CheckoutError](err); refused == nil || refused.Code != protocol.CheckoutErrForgeSignedOut || refused.Host != c.host {
			t.Errorf("%s: %+v, want the host %q", c.name, refused, c.host)
		}
	}
}

func TestARateLimitSaysWhenItEnds(t *testing.T) {
	at := time.Now().Add(time.Hour)
	limited := &RateLimitError{ResetAt: at}
	refused := ToCheckoutError(limited)
	if refused.Code != protocol.CheckoutErrForgeRateLimited || refused.Forge != "github" || refused.RetryAt == nil || !refused.RetryAt.Equal(at) || refused.Message != limited.Error() {
		t.Fatalf("%+v", refused)
	}
}
