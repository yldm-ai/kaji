//go:build !js

package git

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestStagingAsksAboutSecrets stages nothing while nobody decided about untracked files that look like secrets, and then does what was decided, also from a folder of the checkout. A secret that git has already is an ordinary change.
func TestStagingAsksAboutSecrets(t *testing.T) {
	// A global ignore file may name .env.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	r := newTestRepo(t)
	r.write(".gitignore", "ignored/\n")
	r.write("old/.env", "A=1\n")
	r.commitAll("tracked")
	r.write("old/.env", "A=2\n")
	r.write("ignored/.env", "A=1\n")
	r.write("api/main.go", "package main\n")
	r.write("api/.env.example", "A=\n")
	staged := func() []string { return strings.Fields(r.git("diff", "--cached", "--name-only")) }
	api := r.dir + "/api"
	if err := r.svc.StageAsking(r.ctx, api, nil, protocol.SecretFilesRefuse); err != nil {
		t.Fatalf("no secret is new: %v", err)
	}
	if got := staged(); !slices.Equal(got, []string{"api/.env.example", "api/main.go", "old/.env"}) {
		t.Fatalf("staged %q", got)
	}
	r.git("reset", "-q")

	r.write(".env", "TOKEN=abc\n")
	r.write("api/[id].pem", "-----BEGIN PRIVATE KEY-----\n")
	r.write("api/i.pem", "-----BEGIN CERTIFICATE-----\n")
	err := r.svc.StageAsking(r.ctx, api, nil, protocol.SecretFilesRefuse)
	var ce *protocol.CheckoutError
	if !errors.As(err, &ce) || ce.Code != protocol.CheckoutErrSecretFiles || !slices.Equal(ce.SecretFiles, []string{".env", "api/[id].pem"}) || !strings.Contains(ce.Message, ".env, api/[id].pem look like secrets") {
		t.Fatalf("err = %+v", err)
	}
	if got := staged(); len(got) != 0 {
		t.Fatalf("refused, but staged %q", got)
	}
	if err := r.svc.StageAsking(r.ctx, api, nil, protocol.SecretFilesLeaveOut); err != nil {
		t.Fatal(err)
	}
	if got := staged(); !slices.Equal(got, []string{"api/.env.example", "api/i.pem", "api/main.go", "old/.env"}) {
		t.Fatalf("staged %q", got)
	}
	// Clients that do not know the question go on as before.
	for _, how := range []protocol.SecretFiles{"", protocol.SecretFilesInclude} {
		r.git("reset", "-q")
		if err := r.svc.StageAsking(r.ctx, api, nil, how); err != nil || !slices.Contains(staged(), ".env") {
			t.Fatalf("%q: %v, staged %q", how, err, staged())
		}
	}
}

// TestStagingChosenFilesAsksAboutSecrets asks about the files that were named too, and about no other.
func TestStagingChosenFilesAsksAboutSecrets(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	r := newTestRepo(t)
	r.write("api/main.go", "package main\n")
	r.write("api/gone.go", "package main\n")
	r.commitAll("tracked")
	r.write("api/main.go", "package api\n")
	r.git("rm", "-q", "api/gone.go")
	r.write(".env", "TOKEN=abc\n")
	r.write("api/keys/.npmrc", "//r/:_authToken=abc\n")
	r.write("api/keys/readme.md", "Keys\n")
	staged := func() []string { return strings.Fields(r.git("diff", "--cached", "--name-only")) }
	api := r.dir + "/api"
	if err := r.svc.StageAsking(r.ctx, api, []string{"main.go"}, protocol.SecretFilesRefuse); err != nil {
		t.Fatalf("no secret is chosen: %v", err)
	}
	r.git("reset", "-q", "--", "api/main.go")
	chosen := []string{"main.go", "gone.go", "keys", "../.env"}
	err := r.svc.StageAsking(r.ctx, api, chosen, protocol.SecretFilesRefuse)
	var ce *protocol.CheckoutError
	if !errors.As(err, &ce) || !slices.Equal(ce.SecretFiles, []string{".env", "api/keys/.npmrc"}) {
		t.Fatalf("err = %+v", err)
	}
	if got := staged(); !slices.Equal(got, []string{"api/gone.go"}) {
		t.Fatalf("refused, but staged %q", got)
	}
	if err := r.svc.StageAsking(r.ctx, api, chosen, protocol.SecretFilesLeaveOut); err != nil {
		t.Fatal(err)
	}
	if got := staged(); !slices.Equal(got, []string{"api/gone.go", "api/keys/readme.md", "api/main.go"}) {
		t.Fatalf("staged %q", got)
	}
	if err := r.svc.StageAsking(r.ctx, api, []string{"../.env"}, protocol.SecretFilesLeaveOut); err != nil {
		t.Fatalf("nothing is left: %v", err)
	}
	if err := r.svc.StageAsking(r.ctx, api, []string{"../.env"}, protocol.SecretFilesInclude); err != nil || !slices.Contains(staged(), ".env") {
		t.Fatalf("%v, staged %q", err, staged())
	}
}
