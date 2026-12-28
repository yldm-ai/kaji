//go:build !js && !ios && !android

package sshtunnel

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestMain(m *testing.M) {
	if AnswerSSH() {
		return
	}
	os.Exit(m.Run())
}

// sshServer is a host that takes a password or a key it was given, and runs commands in a home of its own.
type sshServer struct {
	target Target
	home   string
	// method is how it asks for the password.
	method string

	mu        sync.Mutex
	key       ssh.Signer
	passwords []string
}

func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

// startSSHServer serves with the real ssh client in front, whose config, keys and known hosts are in a home of the test.
func startSSHServer(t *testing.T, method, config string) *sshServer {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("runs a shell script as ssh")
	}
	real, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("ssh not installed")
	}
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	// ssh takes its home from the user database and not from the environment.
	cfg := filepath.Join(home, "config")
	mine := config + "\nHost *\n  UserKnownHostsFile \"" + filepath.Join(home, "known_hosts") + "\"\n  GlobalKnownHostsFile /dev/null\n  IdentityAgent none\n  IdentityFile \"" + filepath.Join(home, ".ssh", "id_ed25519") + "\"\n"
	if err := os.WriteFile(cfg, []byte(mine), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\nexec '"+real+"' -F '"+cfg+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	s := &sshServer{home: t.TempDir(), method: method, key: newSigner(t), target: Target{Host: "dev@127.0.0.1", SSHPort: ln.Addr().(*net.TCPAddr).Port}}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s
}

func (s *sshServer) tried(password string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.passwords = append(s.passwords, password)
	if password != "correct horse" {
		return errors.New("wrong password")
	}
	return nil
}

func (s *sshServer) serve(conn net.Conn) {
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		installed, _ := os.ReadFile(filepath.Join(s.home, ".ssh", "authorized_keys"))
		if !bytes.Contains(installed, bytes.TrimSpace(ssh.MarshalAuthorizedKey(key))) {
			return nil, errors.New("unknown key")
		}
		return nil, nil
	}}
	switch s.method {
	case "password":
		cfg.PasswordCallback = func(_ ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			return nil, s.tried(string(password))
		}
	case "keyboard-interactive":
		cfg.KeyboardInteractiveCallback = func(_ ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			answers, err := ask("", "", []string{"Password: "}, []bool{false})
			if err != nil {
				return nil, err
			}
			return nil, s.tried(answers[0])
		}
	}
	s.mu.Lock()
	cfg.AddHostKey(s.key)
	s.mu.Unlock()
	_, channels, requests, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(requests)
	for c := range channels {
		ch, reqs, err := c.Accept()
		if err != nil {
			return
		}
		go func() {
			for r := range reqs {
				_ = r.Reply(r.Type == "exec", nil)
				if r.Type != "exec" {
					continue
				}
				var command struct{ Text string }
				_ = ssh.Unmarshal(r.Payload, &command)
				cmd := exec.Command("/bin/sh", "-c", command.Text)
				cmd.Env = []string{"HOME=" + s.home, "PATH=" + os.Getenv("PATH")}
				cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = s.home, ch, ch, ch.Stderr()
				status := uint32(0)
				if err := cmd.Run(); err != nil {
					status = uint32(cmd.ProcessState.ExitCode())
				}
				_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
				ch.Close()
			}
		}()
	}
}

func TestNewHostKeyIsAskedAndAChangedOneRefused(t *testing.T) {
	s := startSSHServer(t, "password", "")
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	strict := AskingFirst(ctx, s.target)
	if _, err := Run(ctx, strict, "echo hi"); !hasCode(err, ErrHostKeyUnverified) {
		t.Fatalf("a new host: %v", err)
	}
	key, err := UnknownHostKey(ctx, s.target, HostKey{})
	if err != nil || key.Fingerprint != ssh.FingerprintSHA256(s.key.PublicKey()) || key.Type != "ED25519" || !strings.Contains(key.Host, "127.0.0.1") {
		t.Fatalf("the question is %+v, %v", key, err)
	}
	// An answer that is about another key does not count.
	if again, err := UnknownHostKey(ctx, s.target, HostKey{Host: key.Host, Type: key.Type, Fingerprint: "SHA256:other"}); err != nil || again != key {
		t.Fatalf("after trust in another key: %+v, %v", again, err)
	}
	if left, err := UnknownHostKey(ctx, s.target, key); err != nil || left != (HostKey{}) {
		t.Fatalf("after trust: %+v, %v", left, err)
	}
	if _, err := Run(ctx, strict, "echo hi"); !hasCode(err, ErrAuthFailed) {
		t.Fatalf("a host that is trusted now: %v", err)
	}

	s.mu.Lock()
	s.key = newSigner(t)
	s.mu.Unlock()
	if key, err := UnknownHostKey(ctx, s.target, key); !hasCode(err, ErrHostKeyChanged) || key != (HostKey{}) {
		t.Fatalf("a changed key: %+v, %v", key, err)
	}
	if err := SignInOnce(ctx, s.target, "correct horse"); !hasCode(err, ErrHostKeyChanged) {
		t.Fatalf("signing in where the key changed: %v", err)
	}
	if len(s.passwords) > 0 {
		t.Fatal("a host that is not the one that was trusted got the password")
	}
}

func TestSignInOnceInstallsTheKey(t *testing.T) {
	for _, method := range []string{"password", "keyboard-interactive"} {
		t.Run(method, func(t *testing.T) {
			s := startSSHServer(t, method, "")
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			if err := SignInOnce(ctx, s.target, "correct horse"); !hasCode(err, ErrHostKeyUnverified) || len(s.passwords) > 0 {
				t.Fatalf("before the host's key is known: %v, sent %d passwords", err, len(s.passwords))
			}
			key, err := UnknownHostKey(ctx, s.target, HostKey{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := UnknownHostKey(ctx, s.target, key); err != nil {
				t.Fatal(err)
			}
			if err := SignInOnce(ctx, s.target, "wrong"); !hasCode(err, ErrAuthFailed) {
				t.Fatalf("a wrong password: %v", err)
			}
			if len(s.passwords) != 1 {
				t.Fatalf("the password went out %d times", len(s.passwords))
			}
			// The last line of the file has no end, and must not run into the new one.
			if err := os.MkdirAll(filepath.Join(s.home, ".ssh"), 0o700); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(s.home, ".ssh", "authorized_keys")
			if err := os.WriteFile(file, []byte("ssh-ed25519 AAAAold somebody"), 0o600); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := SignInOnce(ctx, s.target, "correct horse"); err != nil {
					t.Fatal(err)
				}
			}
			mine, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".ssh", "id_ed25519.pub"))
			if err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(file); err != nil || string(got) != "ssh-ed25519 AAAAold somebody\n"+string(mine) {
				t.Fatalf("authorized_keys is %q, %v", got, err)
			}
			if out, err := Run(ctx, AskingFirst(ctx, s.target), "echo hi"); err != nil || out != "hi" {
				t.Fatalf("with the key: %q, %v", out, err)
			}
		})
	}
}

// TestAJumpHostDoesNotGetThePassword lets the way lead through a host that asks for a password too.
func TestAJumpHostDoesNotGetThePassword(t *testing.T) {
	jump := startSSHServer(t, "password", "Host target-box\n  ProxyJump dev@jump-box\nHost jump-box\n  HostName 127.0.0.1\n  Port JUMPPORT\n")
	cfg := filepath.Join(os.Getenv("HOME"), "config")
	raw, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, bytes.Replace(raw, []byte("JUMPPORT"), []byte(strconv.Itoa(jump.target.SSHPort)), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	target := Target{Host: "target-box"}
	key, err := UnknownHostKey(ctx, target, HostKey{})
	if err != nil || key.Fingerprint != ssh.FingerprintSHA256(jump.key.PublicKey()) {
		t.Fatalf("the key of the jump host: %+v, %v", key, err)
	}
	if left, err := UnknownHostKey(ctx, target, key); !hasCode(err, ErrAuthFailed) || left != (HostKey{}) {
		t.Fatalf("a way that ends at the jump host: %+v, %v", left, err)
	}
	if err := SignInOnce(ctx, target, "correct horse"); !hasCode(err, ErrAuthFailed) {
		t.Fatalf("signing in past the jump host: %v", err)
	}
	if len(jump.passwords) > 0 {
		t.Fatalf("the jump host got %d passwords", len(jump.passwords))
	}
}

func TestOwnConfigMayAcceptNewHosts(t *testing.T) {
	s := startSSHServer(t, "password", "Host 127.0.0.1\n  StrictHostKeyChecking accept-new\n")
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if err := SignInOnce(ctx, s.target, "correct horse"); err != nil {
		t.Fatal(err)
	}
	if out, err := Run(ctx, AskingFirst(ctx, s.target), "echo hi"); err != nil || out != "hi" {
		t.Fatalf("%q, %v", out, err)
	}
}

func TestHostKeyAsked(t *testing.T) {
	for name, prompt := range map[string]string{
		"9":  "The authenticity of host 'box (10.0.0.7)' can't be established.\nED25519 key fingerprint is SHA256:abc+/9.\nThis key is not known by any other names\nAre you sure you want to continue connecting (yes/no/[fingerprint])? ",
		"10": "The authenticity of host 'box (10.0.0.7)' can't be established.\nED25519 key fingerprint is: SHA256:abc+/9\nThis key is not known by any other names.\nAre you sure you want to continue connecting (yes/no/[fingerprint])? ",
	} {
		if key, ok := hostKeyAsked(prompt); !ok || key != (HostKey{Host: "box (10.0.0.7)", Type: "ED25519", Fingerprint: "SHA256:abc+/9"}) {
			t.Fatalf("OpenSSH %s: %+v, %v", name, key, ok)
		}
	}
	for _, prompt := range []string{"dev@box's password: ", "(dev@box) The authenticity of host 'x' can't be established.\nED25519 key fingerprint is SHA256:abc.\n"} {
		if _, ok := hostKeyAsked(prompt); ok {
			t.Fatalf("%q is not about a host key", prompt)
		}
	}
}

// TestAQuestionWithoutTheTokenGetsNoAnswer lets another program of this user ask on the socket.
func TestAQuestionWithoutTheTokenGetsNoAnswer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runs a shell script as ssh")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\n" + askpassTokenVar + "=other \"$SSH_ASKPASS\" question\necho \"$?\"\n\"$SSH_ASKPASS\" question\n"
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	asked := 0
	out, _, err := runAsking(t.Context(), nil, "", func(bool, string) (string, bool) {
		asked++
		return "secret", true
	})
	if err != nil || out != "1\nsecret" || asked != 1 {
		t.Fatalf("got %q after %d questions, %v", out, asked, err)
	}
}
