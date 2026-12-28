//go:build unix && !js && !ios && !android

package daemoncmd

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// newerHostSSH stands in for the ssh client and a host that runs kaji 0.1.0.5; the installer itself always fails there.
const newerHostSSH = `#!/bin/sh
cat >/dev/null
case "$*" in
  *"bash -s"*) echo 'ERROR install_failed stub'; exit 1 ;;
esac
cat <<'OUT'
__KAJI_PROBE_UNAME__
Linux x86_64
__KAJI_PROBE_VERSION__
{"version":"0.1.0.5"}
__KAJI_PROBE_SHA256__
__KAJI_PROBE_STATUS__
{"process":{"running":true,"healthy":true},"rpc":{"version":"0.1.0.5"}}
__KAJI_PROBE_BUSY__
{"busy":false}
__KAJI_PROBE_END__
OUT
`

func TestHostInstallReplacesANewerHostOnlyWhenAsked(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(newerHostSSH), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	home, version := cmdutil.FlagHome, server.Version
	cmdutil.FlagHome, server.Version = t.TempDir(), "0.1.0.4"
	t.Cleanup(func() { cmdutil.FlagHome, server.Version = home, version })
	// With a URL the host downloads kaji itself, so the test needs no release for its platform.
	if err := os.WriteFile(filepath.Join(cmdutil.FlagHome, "config.yaml"), []byte("remote_install:\n  url_template: https://dl.example.com/kaji\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want sshtunnel.BootstrapErrorCode
	}{
		{nil, sshtunnel.ErrDaemonNewer},
		{[]string{"--force"}, sshtunnel.ErrDaemonNewer},
		{[]string{"--downgrade"}, sshtunnel.ErrInstallFailed},
	} {
		cmd := newHostInstallCmd()
		cmd.SetArgs(append(tc.args, "build-box"))
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		err := cmd.Execute()
		var be *sshtunnel.BootstrapError
		if !errors.As(err, &be) || be.Code != tc.want {
			t.Errorf("host install %v: %v, want %s", tc.args, err, tc.want)
		}
	}
}

// newHostSSH stands in for the ssh client and a host that this computer has never seen and that lets it in with a password alone.
const newHostSSH = `#!/bin/sh
case "$*" in
  "-G "*) exit 0 ;;
  *StrictHostKeyChecking=ask*)
    "$SSH_ASKPASS" "The authenticity of host 'new-box (10.0.0.8)' can't be established.
ED25519 key fingerprint is SHA256:newkey.
Are you sure you want to continue connecting (yes/no/[fingerprint])? " > "$HOME/said"
    [ "$(cat "$HOME/said")" != SHA256:newkey ] || { touch "$HOME/known"; echo "Permission denied (password)." >&2; exit 255; }
    echo "Host key verification failed." >&2; exit 255 ;;
  *PubkeyAuthentication=no*)
    "$SSH_ASKPASS" "dev@new-box's password: " > "$HOME/said"
    [ "$(cat "$HOME/said")" != "correct horse" ] || { touch "$HOME/in"; exit 0; }
    echo "dev@new-box: Permission denied (password)." >&2; exit 255 ;;
esac
exit 1
`

type scriptedPerson struct {
	trust     bool
	passwords []string
	asked     []string
}

func (p *scriptedPerson) trusts(key sshtunnel.HostKey) bool {
	p.asked = append(p.asked, key.Fingerprint)
	return p.trust
}

func (p *scriptedPerson) password(host string) (string, error) {
	p.asked = append(p.asked, host)
	next := p.passwords[0]
	p.passwords = p.passwords[1:]
	return next, nil
}

func TestHostInstallAsksAboutANewHost(t *testing.T) {
	bin, home := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(newHostSSH), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", home)
	has := func(name string) bool {
		_, err := os.Stat(filepath.Join(home, name))
		return err == nil
	}
	runs := 0
	install := func() error {
		runs++
		switch {
		case !has("known"):
			return &sshtunnel.BootstrapError{Code: sshtunnel.ErrHostKeyUnverified}
		case !has("in"):
			return &sshtunnel.BootstrapError{Code: sshtunnel.ErrAuthFailed}
		}
		return nil
	}
	target := sshtunnel.Target{Host: "dev@new-box"}
	var be *sshtunnel.BootstrapError
	if err := letIn(t.Context(), target, &scriptedPerson{}, install); !errors.As(err, &be) || be.Code != sshtunnel.ErrHostKeyUnverified || has("known") {
		t.Fatalf("a key that is not trusted: %v", err)
	}
	if err := letIn(t.Context(), target, &scriptedPerson{trust: true, passwords: []string{""}}, install); !errors.As(err, &be) || be.Code != sshtunnel.ErrAuthFailed {
		t.Fatalf("no password: %v", err)
	}
	runs = 0
	person := &scriptedPerson{passwords: []string{"wrong", "correct horse"}}
	if err := letIn(t.Context(), target, person, install); err != nil || runs != 2 || len(person.asked) != 2 {
		t.Fatalf("with the password: %v after %d runs, asked %q", err, runs, person.asked)
	}
}
