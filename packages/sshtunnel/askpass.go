//go:build !js && !ios && !android

package sshtunnel

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	"mvdan.cc/sh/v3/syntax"
)

const (
	// askpassVar names the socket on which the Kaji that started ssh answers its questions.
	askpassVar = "KAJI_SSH_ASKPASS"
	// askpassTokenVar has what a question must carry. Only that ssh and what it starts know it, so another program of this user that finds the socket gets no answer.
	askpassTokenVar = "KAJI_SSH_ASKPASS_TOKEN"
)

// sshQuestion is what an ssh process wants to know. PID is that process: ssh starts another one for a jump host, which inherits the environment and asks for itself.
type sshQuestion struct {
	Token  string
	PID    int
	Prompt string
}

type sshAnswer struct {
	Text  string
	Known bool
}

// AnswerSSH makes this process the program that ssh runs to ask its user something: it hands the question to the Kaji that started ssh and prints the answer. It reports false in every other process. Each program that signs in to hosts calls it first in main.
func AnswerSSH() bool {
	socket := os.Getenv(askpassVar)
	if socket == "" || len(os.Args) != 2 {
		return false
	}
	conn, err := net.Dial("unix", socket)
	if err != nil {
		os.Exit(1)
	}
	defer conn.Close()
	var answer sshAnswer
	if jsonv2.MarshalEncode(jsontext.NewEncoder(conn, sshJSONMarshalOpts), &sshQuestion{Token: os.Getenv(askpassTokenVar), PID: os.Getppid(), Prompt: os.Args[1]}) != nil ||
		jsonv2.UnmarshalDecode(jsontext.NewDecoder(conn, sshJSONUnmarshalOpts), &answer) != nil || !answer.Known {
		os.Exit(1)
	}
	fmt.Println(answer.Text)
	return true
}

// runAsking runs ssh and lets answer reply to its questions; own is false for those of a jump host's ssh. The one that asks something without an answer ends there, because it would otherwise try with nothing, several times; the result is then ErrAuthFailed. The answers pass through a socket in a folder of this user alone and appear in no argument, environment or file.
func runAsking(ctx context.Context, args []string, stdin string, answer func(own bool, prompt string) (string, bool)) (stdout, stderr string, err error) {
	bin, err := exec.LookPath("ssh")
	if err != nil {
		return "", "", errors.New("ssh client not found on PATH")
	}
	self, err := os.Executable()
	if err != nil {
		return "", "", err
	}
	dir, err := os.MkdirTemp("", "kaji-ssh-")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "ask")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return "", "", err
	}
	defer ln.Close()
	cmd := exec.CommandContext(ctx, bin, args...)
	token := rand.Text()
	cmd.Env = append(os.Environ(), askpassVar+"="+socket, askpassTokenVar+"="+token, "SSH_ASKPASS="+self, "SSH_ASKPASS_REQUIRE=force")
	cmd.Stdin = strings.NewReader(stdin)
	var out, problems limitedBuffer
	cmd.Stdout, cmd.Stderr = &out, &problems
	// The ssh of a jump host may hold stderr open for a while.
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return "", "", err
	}
	var asked sync.Mutex
	unanswered := ""
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				var q sshQuestion
				if jsonv2.UnmarshalDecode(jsontext.NewDecoder(conn, sshJSONUnmarshalOpts), &q) != nil || subtle.ConstantTimeCompare([]byte(q.Token), []byte(token)) != 1 {
					return
				}
				asked.Lock()
				defer asked.Unlock()
				text, known := answer(q.PID == cmd.Process.Pid, q.Prompt)
				if !known {
					unanswered = q.Prompt
					// It waits for this answer, so it is still the process that asked.
					if p, err := os.FindProcess(q.PID); err == nil {
						_ = p.Kill()
					}
				}
				_ = jsonv2.MarshalEncode(jsontext.NewEncoder(conn, sshJSONMarshalOpts), &sshAnswer{Text: text, Known: known})
			}()
		}
	}()
	err = cmd.Wait()
	// Whoever reads what answer noted sees all of it.
	asked.Lock()
	defer asked.Unlock()
	if unanswered != "" && ctx.Err() == nil {
		err = &BootstrapError{Code: ErrAuthFailed, Detail: cmp.Or(lastLine(problems.String()), lastLine(unanswered))}
	}
	return out.String(), problems.String(), err
}

// askingArgs are the ssh arguments for a connection that may ask. It never shares one that is open already, which would ask nothing.
func (t Target) askingArgs(hostKeys, methods string, more ...string) ([]string, error) {
	t, err := t.Normalize()
	if err != nil {
		return nil, err
	}
	if t.KnownHostsFile != "" {
		return nil, errors.New("this host has keys of its own")
	}
	args := []string{
		"-T", "-x",
		"-o", "BatchMode=no",
		"-o", "ConnectTimeout=15",
		"-o", "StrictHostKeyChecking=" + hostKeys,
		"-o", "ClearAllForwardings=yes",
		"-o", "ControlMaster=no",
		"-o", "ControlPath=none",
		"-o", "FingerprintHash=sha256",
		"-o", "VisualHostKey=no",
		"-o", "PreferredAuthentications=" + methods,
	}
	args = append(args, more...)
	if t.SSHPort != 0 {
		args = append(args, "-p", fmt.Sprint(t.SSHPort))
	}
	return append(args, t.Host), nil
}

var (
	hostKeyHost = regexp.MustCompile(`^The authenticity of host '([^\n]+)' can't be established`)
	// OpenSSH 10 writes "is: ".
	hostKeyPrint = regexp.MustCompile(`(?m)^(\S+) key fingerprint is:? (SHA256:[A-Za-z0-9+/=]+)`)
)

// hostKeyAsked reads the question of ssh about the key of a host it does not know.
func hostKeyAsked(prompt string) (HostKey, bool) {
	host, key := hostKeyHost.FindStringSubmatch(prompt), hostKeyPrint.FindStringSubmatch(prompt)
	if host == nil || key == nil {
		return HostKey{}, false
	}
	return HostKey{Host: host[1], Type: key[1], Fingerprint: key[2]}, true
}

// UnknownHostKey connects to t and returns the first host key on the way, that of a jump host included, that this computer does not know and that is not trusted. ssh remembers the ones that are. The zero HostKey means that every key is known. A key that changed is an error and never a question. Nothing signs in.
func UnknownHostKey(ctx context.Context, t Target, trusted HostKey) (HostKey, error) {
	args, err := t.askingArgs("ask", "none")
	if err != nil {
		return HostKey{}, err
	}
	var unknown HostKey
	_, stderr, err := runAsking(ctx, append(args, "exit"), "", func(_ bool, prompt string) (string, bool) {
		key, ok := hostKeyAsked(prompt)
		if !ok {
			return "", false
		}
		if key == trusted {
			// ssh compares the fingerprint once more.
			return key.Fingerprint, true
		}
		unknown = key
		return "no", true
	})
	if unknown != (HostKey{}) {
		return unknown, nil
	}
	if ctx.Err() != nil {
		return HostKey{}, ctx.Err()
	}
	if err == nil {
		return HostKey{}, nil
	}
	var unanswered *BootstrapError
	if errors.As(err, &unanswered) {
		// Only a jump host asks here. The way to t ends at it.
		return HostKey{}, unanswered
	}
	// Without a method, no host lets anybody in.
	if failure := sshError(stderr, err); !hasCode(failure, ErrAuthFailed) {
		return HostKey{}, failure
	}
	return HostKey{}, nil
}

func hasCode(err error, code BootstrapErrorCode) bool {
	var be *BootstrapError
	return errors.As(err, &be) && be.Code == code
}

// installKeyScript adds a public key to the ones that may sign in, once.
const installKeyScript = `set -e
umask 077
cd
f=.ssh/authorized_keys
mkdir -p .ssh
if ! grep -v '^[[:space:]]*#' "$f" 2>/dev/null | grep -qF -- "$2"; then
  if [ -s "$f" ] && [ -n "$(tail -c 1 "$f")" ]; then echo >> "$f"; fi
  printf '%s\n' "$1" >> "$f"
fi
if command -v restorecon >/dev/null 2>&1; then restorecon -F .ssh "$f" 2>/dev/null || true; fi
`

// SignInOnce signs in to t with password and lets the key of this computer sign in from then on. The password goes to ssh once, only when t itself asks for it, and is kept nowhere. ssh has to know the host's key already. Without a key, this computer gets one that has no passphrase.
func SignInOnce(ctx context.Context, t Target, password string) error {
	key, err := offeredKey(ctx, t)
	if err != nil {
		return err
	}
	line, err := syntax.Quote(key, syntax.LangPOSIX)
	if err != nil {
		return err
	}
	blob, err := syntax.Quote(strings.Fields(key)[1], syntax.LangPOSIX)
	if err != nil {
		return err
	}
	hostKeys := "yes"
	if acceptsNewKeys(ctx, t) {
		hostKeys = "accept-new"
	}
	args, err := t.askingArgs(hostKeys, "password,keyboard-interactive", "-o", "PubkeyAuthentication=no", "-o", "NumberOfPasswordPrompts=1")
	if err != nil {
		return err
	}
	given := false
	out, stderr, err := runAsking(ctx, append(args, "sh -s -- "+line+" "+blob), installKeyScript, func(own bool, _ string) (string, bool) {
		if !own || given {
			return "", false
		}
		given = true
		return password, true
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		return nil
	}
	var unanswered *BootstrapError
	if errors.As(err, &unanswered) {
		return unanswered
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() != 255 {
		return &ScriptError{ExitCode: exit.ExitCode(), Output: strings.TrimSpace(out + "\n" + withoutKnownHostsNotices(stderr))}
	}
	return sshError(stderr, err)
}

// offeredKey returns the line of a public key that ssh offers t, and makes a key pair when there is none.
func offeredKey(ctx context.Context, t Target) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	config, err := effectiveConfig(ctx, t)
	if err != nil {
		return "", err
	}
	var files []string
	for _, f := range config["identityfile"] {
		if rest, ok := strings.CutPrefix(f, "~/"); ok {
			f = filepath.Join(home, rest)
		}
		files = append(files, f+".pub")
	}
	if name := UserPublicKey(); name != "" {
		// One that only the agent offers.
		files = append(files, filepath.Join(home, ".ssh", name))
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		return publicKeyLine(raw)
	}
	bin, err := exec.LookPath("ssh-keygen")
	if err != nil {
		return "", errors.New("ssh-keygen not found on PATH")
	}
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		return "", err
	}
	file := filepath.Join(home, ".ssh", "id_ed25519")
	// With no input it does not overwrite a private key whose public one is missing.
	if out, err := exec.CommandContext(ctx, bin, "-q", "-t", "ed25519", "-N", "", "-f", file).CombinedOutput(); err != nil {
		return "", fmt.Errorf("ssh-keygen: %s", lastLine(string(out)))
	}
	raw, err := os.ReadFile(file + ".pub")
	if err != nil {
		return "", err
	}
	return publicKeyLine(raw)
}

func publicKeyLine(raw []byte) (string, error) {
	line := strings.TrimSpace(string(raw))
	if len(strings.Fields(line)) < 2 || strings.ContainsAny(line, "\r\n\x00") {
		return "", errors.New("the public key of this computer cannot be read")
	}
	return line, nil
}

// effectiveConfig is what ssh's config comes to for t, by option in lower case.
func effectiveConfig(ctx context.Context, t Target) (map[string][]string, error) {
	host, err := ValidateHost(t.Host)
	if err != nil {
		return nil, err
	}
	args := []string{"-G"}
	if t.SSHPort != 0 {
		args = append(args, "-p", fmt.Sprint(t.SSHPort))
	}
	ctx, cancel := context.WithTimeout(ctx, sshResolveTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ssh", append(args, "--", host)...).Output()
	if err != nil {
		return nil, err
	}
	config := map[string][]string{}
	for line := range strings.Lines(string(out)) {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			config[strings.ToLower(k)] = append(config[strings.ToLower(k)], v)
		}
	}
	return config, nil
}

// acceptsNewKeys reports whether the user's own ssh config takes the key of a new host without a question.
func acceptsNewKeys(ctx context.Context, t Target) bool {
	config, err := effectiveConfig(ctx, t)
	if err != nil || len(config["stricthostkeychecking"]) == 0 {
		return false
	}
	switch config["stricthostkeychecking"][0] {
	case "no", "off", "false", "accept-new":
		return true
	}
	return false
}

// AskingFirst returns t for connections of somebody who can be asked: they fail with ErrHostKeyUnverified on a host key that this computer does not know, unless the user's ssh config accepts new ones. UnknownHostKey then tells the key.
func AskingFirst(ctx context.Context, t Target) Target {
	t.refuseNewKeys = !acceptsNewKeys(ctx, t)
	return t
}
