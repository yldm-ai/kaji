//go:build !js && !ios && !android

package devrelease

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/system/control"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TrialEnv is set for a daemon that only shows that its build works. It leaves the computer alone: it neither updates itself nor collects garbage, whose caches are those of the user, and ends by itself when nobody ends it.
const TrialEnv = "KAJI_DAEMON_TRIAL"

// trialStartTimeout is how long a build may take to start. A busy computer needs more than half a minute for a program that it has never run.
const trialStartTimeout = time.Minute

// Connect signs in to inst, the daemon of home, as its owner. One that has a password or listens on every address admits nobody without a credential.
func Connect(ctx context.Context, home string, inst control.Instance) (*client.Client, error) {
	cl := client.New(client.Options{URL: config.LocalWSURL(inst.ListenAddr), AuthToken: config.ReadLocalCredentialForTarget(home, inst.ListenAddr), ClientType: protocol.ClientDesktop}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		return nil, err
	}
	if info := cl.ServerInfo(); info.Version != inst.Version || info.ServerID != inst.ServerID {
		cl.Close()
		return nil, errors.New("daemon identity mismatch")
	}
	return cl, nil
}

func Shutdown(home string, keep bool) error {
	_, err := control.Stop(home, control.StopOptions{Timeout: 12 * time.Second, RequestShutdown: func(ctx context.Context, inst control.Instance) error {
		cl, err := Connect(ctx, home, inst)
		if err != nil {
			return err
		}
		defer cl.Close()
		_, err = cl.ShutdownServer(ctx, keep)
		return err
	}})
	return err
}

// Probe starts both artifacts with a private home and checks their identities before they can serve any user task.
func (l Store) Probe(ctx context.Context, id string) (err error) {
	m, err := l.Verify(id)
	if err != nil {
		return err
	}
	home, err := os.MkdirTemp(l.Root, ".trial-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	var env []string
	for _, line := range os.Environ() {
		if !strings.HasPrefix(line, "KAJI_") {
			env = append(env, line)
		}
	}
	bin := Binary(l.Release(id), "kaji-cli")
	env = append(env, "KAJI_HOME="+home, "KAJI_CLI_PATH="+bin, TrialEnv+"=1")
	if l.Desktop {
		env = append(env, "KAJI_DESKTOP_PROBE=1")
	}
	probe, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	got, err := runIn(probe, home, env, Binary(l.Release(id), "kaji"), "--kaji-development-probe")
	if err != nil {
		return err
	}
	if got != fmt.Sprintf("%s %d", m.Revision, m.Protocol) {
		return errors.New("desktop probe failed")
	}
	defer func() { err = errors.Join(err, Shutdown(home, false)) }()
	res, err := control.Start(control.StartOptions{Home: home, Binary: bin, Args: []string{"--listen", "127.0.0.1:0"}, Env: env, Timeout: trialStartTimeout, EndLate: true})
	if err != nil {
		return err
	}
	cl, err := Connect(ctx, home, res.Instance)
	if err != nil {
		return err
	}
	defer cl.Close()
	info := cl.ServerInfo()
	if info.Version != Version(m) || (info.BuildSHA256 != "" && info.BuildSHA256 != m.Server) {
		return errors.New("server probe failed")
	}
	return nil
}

// ProbeDaemon verifies and starts only kaji-cli in a temporary isolated home to confirm /health, Version, ProtocolVersion, and BuildSHA256.
func (l Store) ProbeDaemon(ctx context.Context, id string) error {
	m, err := l.VerifyDaemon(id)
	if err != nil {
		return err
	}
	bin := Binary(l.Release(id), "kaji-cli")
	info, err := probeBinaryIn(ctx, l.Root, bin, m.Server)
	if err != nil {
		return err
	}
	if info.Version != Version(m) || (info.BuildSHA256 != "" && info.BuildSHA256 != m.Server) {
		return errors.New("server probe failed")
	}
	return nil
}

// ProbeBinary spawns binary in an isolated temporary home on 127.0.0.1:0, verifies /health and WS handshake, and returns its ServerInfo.
func ProbeBinary(ctx context.Context, binary string) (protocol.ServerInfoPayload, error) {
	sum, err := Digest(binary)
	if err != nil {
		return protocol.ServerInfoPayload{}, err
	}
	return probeBinaryIn(ctx, "", binary, sum)
}

func probeBinaryIn(ctx context.Context, parentDir, binary, expectedSHA string) (info protocol.ServerInfoPayload, err error) {
	if parentDir != "" {
		if err = os.MkdirAll(parentDir, 0700); err != nil {
			return protocol.ServerInfoPayload{}, err
		}
	}
	home, err := os.MkdirTemp(parentDir, ".trial-")
	if err != nil {
		return protocol.ServerInfoPayload{}, err
	}
	defer os.RemoveAll(home)
	var env []string
	for _, line := range os.Environ() {
		if !strings.HasPrefix(line, "KAJI_") {
			env = append(env, line)
		}
	}
	env = append(env,
		"KAJI_HOME="+home,
		"KAJI_CLI_PATH="+binary,
		"KAJI_PROVIDER_CATALOG_REFRESH=manual",
		"KAJI_METADATA_GENERATION=manual",
		TrialEnv+"=1",
	)
	defer func() { err = errors.Join(err, Shutdown(home, false)) }()
	res, err := control.Start(control.StartOptions{
		Home:    home,
		Binary:  binary,
		Args:    []string{"--listen", "127.0.0.1:0"},
		Env:     env,
		Timeout: trialStartTimeout,
		EndLate: true,
	})
	if err != nil {
		return protocol.ServerInfoPayload{}, err
	}
	cl, err := Connect(ctx, home, res.Instance)
	if err != nil {
		return protocol.ServerInfoPayload{}, err
	}
	defer cl.Close()
	info = cl.ServerInfo()
	if info.Version == "" {
		return info, errors.New("daemon reported empty version")
	}
	if expectedSHA != "" && info.BuildSHA256 != "" && info.BuildSHA256 != expectedSHA {
		return info, errors.New("server build digest mismatch")
	}
	return info, nil
}
