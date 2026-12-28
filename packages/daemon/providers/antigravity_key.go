//go:build !js

package providers

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
)

// geminiKeyMethod is Antigravity's way to sign in with a key of the Gemini API.
const geminiKeyMethod = "gemini-api-key"

// runWithGeminiKey runs agy's ACP server and ends this process with its exit code. The key goes into the request to sign in, because agy remembers a sign-in with the key of its environment for all later starts, and the user's own sessions then fail with "Authentication required".
// Note: see .agents/notes/implemented/bug-fix/2026-12-29-everyapi-keeps-the-sign-in-of-antigravity.md.
func runWithGeminiKey(bin string, args []string, key string) error {
	cmd := exec.Command(bin, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		// An error here is the end of either side: agy sees its input close and stops, and its exit code tells the rest.
		_ = relaySignIn(stdin, os.Stdin, key)
		_ = stdin.Close()
	}()
	err = cmd.Wait()
	var exit *exec.ExitError
	if err == nil || errors.As(err, &exit) {
		os.Exit(cmd.ProcessState.ExitCode())
	}
	return err
}

// relaySignIn copies the messages of an ACP client, one per line, and adds key to its request to sign in with one.
func relaySignIn(to io.Writer, from io.Reader, key string) error {
	in := bufio.NewReader(from)
	for {
		line, err := in.ReadBytes('\n')
		line, signIn := withGeminiKey(line, key)
		if _, err := to.Write(line); err != nil {
			return err
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if signIn {
			_, err := io.Copy(to, in)
			return err
		}
	}
}

// withGeminiKey returns line with key in it when it is the request to sign in with a key, and says whether it is.
func withGeminiKey(line []byte, key string) ([]byte, bool) {
	if !bytes.Contains(line, []byte(geminiKeyMethod)) {
		return line, false
	}
	var msg map[string]json.RawMessage
	var method string
	var params struct {
		MethodID string `json:"methodId"`
	}
	if json.Unmarshal(line, &msg) != nil || json.Unmarshal(msg["method"], &method) != nil || method != "authenticate" || json.Unmarshal(msg["params"], &params) != nil || params.MethodID != geminiKeyMethod {
		return line, false
	}
	raw, err := json.Marshal(map[string]any{"methodId": geminiKeyMethod, "_meta": map[string]any{"apiKey": key}})
	if err != nil {
		return line, false
	}
	msg["params"] = raw
	out, err := json.Marshal(msg)
	if err != nil {
		return line, false
	}
	return append(out, '\n'), true
}
