//go:build !js

package cloud

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// fakeGH answers like the gh CLI, with the deploy keys of a repository by their ID.
type fakeGH struct {
	keys map[string]string
	err  error
}

func (f *fakeGH) run(_ context.Context, args ...string) (string, error) {
	line := strings.Join(args, " ")
	if f.err != nil {
		return "", f.err
	}
	out := ""
	switch {
	case strings.HasPrefix(line, "api --paginate"):
		for id, title := range f.keys {
			out += id + "\t" + title + "\n"
		}
	case strings.HasSuffix(line, "--jq .permissions.admin"):
		out = "true\n"
	case strings.HasPrefix(line, "api -X DELETE"):
		delete(f.keys, filepath.Base(args[3]))
	}
	return out, nil
}

func TestDeployKeysOfANode(t *testing.T) {
	f := &fakeGH{keys: map[string]string{"1": "ci", "2": "kaji-node-a", "3": "kaji-node-a"}}
	g := GitHub{Run: f.run}
	if err := g.RemoveKey(t.Context(), "acme/app", "kaji-node-a"); err != nil || len(f.keys) != 1 {
		t.Fatalf("left keys = %v, %v", f.keys, err)
	}
	if ok, err := g.Administers(t.Context(), "acme/app"); !ok || err != nil {
		t.Fatalf("administers: %v, %v", ok, err)
	}
	f.err = errors.New("gh: Not Found (HTTP 404)")
	if ok, err := g.Administers(t.Context(), "acme/gone"); ok || err != nil {
		t.Fatalf("administers a repository that is not there: %v, %v", ok, err)
	}
	if err := g.RemoveKey(t.Context(), "acme/app", "kaji-node-a"); err != nil {
		t.Fatalf("a deleted repository keeps the node: %v", err)
	}
}

// TestRefusedDeployKeySaysWhy: "Validation Failed" alone does not tell that an organization turned deploy keys off.
func TestRefusedDeployKeySaysWhy(t *testing.T) {
	for _, answer := range []string{
		`{"message":"Validation Failed","errors":[{"resource":"PublicKey","code":"custom","message":"Deploy keys are off"}],"status":"422"}`,
		`{"message":"Validation Failed","errors":["Deploy keys are off"]}`,
	} {
		g := GitHub{Run: func(context.Context, ...string) (string, error) {
			return answer, errors.New("gh: Validation Failed (HTTP 422)")
		}}
		if err := g.AddKey(t.Context(), "acme/app", "a", "k"); err == nil || err.Error() != "gh: Validation Failed (HTTP 422): Deploy keys are off" {
			t.Fatal(err)
		}
	}
}

func TestGitHubRepo(t *testing.T) {
	for address, want := range map[string]string{
		"https://github.com/Acme/App.git":      "acme/app",
		"git@github.com:acme/app":              "acme/app",
		"acme/app":                             "acme/app",
		"https://gitlab.com/acme/app":          "",
		"https://example.com/acme/app.git":     "",
		"acme":                                 "",
		"/srv/git/app":                         "",
		"https://github.com/acme/$(id).git":    "",
		"acme/app; rm -rf ~":                   "",
		"ssh://git@github.com/acme/app.v2.git": "acme/app.v2",
	} {
		if got := gitHubRepo(address); got != want {
			t.Errorf("%s = %q, want %q", address, got, want)
		}
	}
	if got := SpelledRepo("https://github.com/Acme/App.git"); got != "Acme/App" {
		t.Errorf("spelled %q", got)
	}
}
