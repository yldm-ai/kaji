//go:build !js

package worktree

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
)

// RuntimeEnv is the environment Paseo exports to worktree lifecycle commands, terminals, and scripts, with KAJI_* aliases.
func RuntimeEnv(sourceCheckout, worktreePath, branch string, port int) map[string]string {
	env := map[string]string{
		// The source checkout is the original repository root shared by all worktrees, so setup can copy local files such as .env from it.
		"PASEO_SOURCE_CHECKOUT_PATH": sourceCheckout,
		"PASEO_ROOT_PATH":            sourceCheckout,
		"PASEO_WORKTREE_PATH":        worktreePath,
		"PASEO_BRANCH_NAME":          branch,
		"KAJI_SOURCE_CHECKOUT_PATH":  sourceCheckout,
		"KAJI_WORKTREE_PATH":         worktreePath,
		"KAJI_BRANCH_NAME":           branch,
	}
	if port > 0 {
		env["PASEO_WORKTREE_PORT"] = strconv.Itoa(port)
		env["KAJI_WORKTREE_PORT"] = strconv.Itoa(port)
	}
	return env
}

// NormalizeServiceEnvName maps a script name to the <NAME> part of PASEO_SERVICE_<NAME>_PORT.
func NormalizeServiceEnvName(scriptName string) string {
	var stackBuf [64]byte
	out := stackBuf[:0]
	if len(scriptName) > len(stackBuf) {
		out = make([]byte, 0, len(scriptName))
	}
	pendingSep := false
	for i := 0; i < len(scriptName); i++ {
		c := scriptName[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			if pendingSep && len(out) > 0 {
				out = append(out, '_')
			}
			pendingSep = false
			out = append(out, c)
		} else {
			pendingSep = true
		}
	}
	return string(out)
}

// CheckServiceEnvCollisions fails when two service names map to the same env var name.
func CheckServiceEnvCollisions(scriptNames []string) error {
	byEnv := make(map[string][]string)
	for _, name := range scriptNames {
		key := NormalizeServiceEnvName(name)
		byEnv[key] = append(byEnv[key], name)
	}
	var collisions []string
	for key, names := range byEnv {
		if len(names) > 1 {
			collisions = append(collisions, fmt.Sprintf("Service env name collision for %s: %s", key, strings.Join(names, ", ")))
		}
	}
	sort.Strings(collisions)
	if len(collisions) > 0 {
		return fmt.Errorf("%s", strings.Join(collisions, "; "))
	}
	return nil
}

// ResolveServiceBindHost binds services to loopback when the daemon only listens on loopback, and to all interfaces otherwise.
func ResolveServiceBindHost(daemonListenHost string) string {
	switch strings.ToLower(strings.TrimSpace(daemonListenHost)) {
	case "", "localhost", "127.0.0.1", "::1", "[::1]":
		return "127.0.0.1"
	}
	return "0.0.0.0"
}

// ServiceEnv builds HOST, PASEO_PORT/URL and PASEO_SERVICE_<NAME>_PORT/URL (plus KAJI_* aliases) for one service among its workspace peers.
func ServiceEnv(scriptName, bindHost string, peers map[string]int) (map[string]string, error) {
	self, hasSelf := peers[scriptName]
	normKeys := make(map[string]string, len(peers))
	seen := make(map[string]string, len(peers))
	hasCollision := false
	for name := range peers {
		key := NormalizeServiceEnvName(name)
		normKeys[name] = key
		if _, dup := seen[key]; dup {
			hasCollision = true
		} else {
			seen[key] = name
		}
	}
	if hasCollision {
		names := make([]string, 0, len(peers))
		for name := range peers {
			names = append(names, name)
		}
		if err := CheckServiceEnvCollisions(names); err != nil {
			return nil, err
		}
	}
	if !hasSelf {
		return nil, fmt.Errorf("service %q is missing from workspace service peers", scriptName)
	}
	selfPort := strconv.Itoa(self)
	selfURL := "http://localhost:" + selfPort
	env := make(map[string]string, 4+4*len(peers))
	env["HOST"] = bindHost
	env["PASEO_PORT"] = selfPort
	env["PASEO_URL"] = selfURL
	env["KAJI_URL"] = selfURL
	for name, port := range peers {
		key := normKeys[name]
		portStr := strconv.Itoa(port)
		u := "http://localhost:" + portStr
		env["PASEO_SERVICE_"+key+"_PORT"] = portStr
		env["PASEO_SERVICE_"+key+"_URL"] = u
		env["KAJI_SERVICE_"+key+"_PORT"] = portStr
		env["KAJI_SERVICE_"+key+"_URL"] = u
	}
	return env, nil
}

// FreePort asks the OS for an unused loopback TCP port.
func FreePort() (int, error) {
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// PortAvailable reports whether port can be bound on loopback right now.
func PortAvailable(port int) bool {
	if port < 0 || port > 65535 {
		return false
	}
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

// PortRequest identifies the service a port is allocated for.
type PortRequest struct {
	Allocation  *ServicePortAllocation
	Cwd         string
	ScriptName  string
	WorkspaceID string
	Branch      string
	Reserved    map[int]bool
}

// portScriptTimeout is replaced by tests.
var portScriptTimeout = 10 * time.Second

// AllocateServicePort picks a port from portScript, else from the configured range, else any free port (Paseo allocateWorkspaceServicePort).
func AllocateServicePort(req PortRequest) (int, error) {
	if req.Allocation != nil && req.Allocation.PortScript != "" {
		return portFromScript(req)
	}
	if req.Allocation != nil && req.Allocation.Range != "" {
		start, end, err := ParsePortRange(req.Allocation.Range)
		if err != nil {
			return 0, err
		}
		count := end - start + 1
		offset := int(time.Now().UnixNano() % int64(count))
		for i := 0; i < count; i++ {
			port := start + (offset+i)%count
			if req.Reserved[port] {
				continue
			}
			if PortAvailable(port) {
				return port, nil
			}
		}
		return 0, fmt.Errorf("no available service port in configured range %d-%d", start, end)
	}
	for i := 0; i < 16; i++ {
		port, err := FreePort()
		if err != nil {
			return 0, err
		}
		if !req.Reserved[port] {
			return port, nil
		}
	}
	return 0, fmt.Errorf("could not find a free service port")
}

// portFromScript runs portScript directly (no shell) with the script name, workspace id, branch and cwd as arguments; it must print exactly one TCP port.
func portFromScript(req PortRequest) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), portScriptTimeout)
	defer cancel()
	script := req.Allocation.PortScript
	cmd := exec.CommandContext(ctx, script, req.ScriptName, req.WorkspaceID, req.Branch, req.Cwd)
	cmd.Dir = req.Cwd
	cmd.Env = append(childenv.Environ(),
		"PASEO_SCRIPTNAME="+req.ScriptName,
		"PASEO_WORKSPACE_ID="+req.WorkspaceID,
		"PASEO_BRANCH_NAME="+req.Branch,
		"PASEO_WORKTREE_PATH="+req.Cwd,
	)
	procgroup.KillOnCancel(cmd)
	// What the script left running in the background may hold its output for good.
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return 0, fmt.Errorf("service port script %q failed: %w", script, err)
	}
	if len(out) > 1024 {
		return 0, fmt.Errorf("service port script %q printed more than 1024 bytes", script)
	}
	text := strings.TrimSpace(string(out))
	port, err := strconv.Atoi(text)
	if err != nil || !isDigits(text) {
		return 0, fmt.Errorf("service port script %q must print exactly one TCP port", script)
	}
	if port < 1 || port > 65535 {
		return 0, fmt.Errorf("service port script %q returned invalid TCP port %q", script, text)
	}
	if req.Reserved[port] {
		return 0, fmt.Errorf("service port script %q returned reserved port %d", script, port)
	}
	return port, nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
