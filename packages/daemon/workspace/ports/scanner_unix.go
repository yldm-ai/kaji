//go:build unix && !ios && !android

package ports

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// resolveSymlinkWithCache resolves symlinks in an already-cleaned path using a per-batch prefix cache and stack-allocated syscall.Lstat to avoid repeated ancestor stats and os.FileInfo allocations.
func resolveSymlinkWithCache(clean string, cache map[string]string, cacheLeaf bool) string {
	if clean == "" || clean == "/" || clean[0] != '/' {
		if r, err := filepath.EvalSymlinks(clean); err == nil {
			return r
		}
		return clean
	}
	// Find the deepest ancestor already cached.
	prefixLen := 0
	resolved := ""
	for i := strings.LastIndexByte(clean, '/'); i > 0; i = strings.LastIndexByte(clean[:i], '/') {
		if r, ok := cache[clean[:i]]; ok {
			prefixLen = i
			resolved = r
			break
		}
	}

	// Walk remaining components forward, caching every verified ancestor prefix.
	pos := prefixLen
	for pos < len(clean) {
		nextSlash := strings.IndexByte(clean[pos+1:], '/')
		var end int
		isLast := nextSlash < 0
		if isLast {
			end = len(clean)
		} else {
			end = pos + 1 + nextSlash
		}
		comp := clean[pos+1 : end]
		rawPrefix := clean[:end]

		var candidate string
		if resolved == "" || resolved == clean[:pos] {
			candidate = rawPrefix
		} else {
			candidate = joinUnixPath(resolved, comp)
		}

		var st syscall.Stat_t
		if err := syscall.Lstat(candidate, &st); err != nil {
			// Path component does not exist or cannot be statted: preserve EvalSymlinks error fallback.
			return clean
		}
		if st.Mode&syscall.S_IFMT == syscall.S_IFLNK {
			r, err := filepath.EvalSymlinks(candidate)
			if err != nil {
				return clean
			}
			resolved = r
		} else {
			resolved = candidate
		}
		if !isLast || cacheLeaf {
			cache[rawPrefix] = resolved
		}
		pos = end
	}
	return resolved
}

func scanPlatform(ctx context.Context, hints []WorkspaceHint) ([]protocol.ListeningPort, error) {
	tctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	ports := scanViaLsof(tctx)
	if len(ports) == 0 {
		ports = scanViaSS(tctx)
	}
	if err := tctx.Err(); err != nil {
		// What a stopped lsof wrote until then may lack any port.
		return nil, fmt.Errorf("list the listening ports: %w", err)
	}
	if len(ports) == 0 {
		return nil, nil
	}

	// Resolve process CWDs in bulk (or per PID via /proc on Linux / lsof on macOS) for workspace matching.
	if len(hints) > 0 {
		pidSet := make(map[int]struct{}, len(ports))
		for _, p := range ports {
			if p.PID > 0 {
				pidSet[p.PID] = struct{}{}
			}
		}
		cwds := resolvePIDCwds(tctx, pidSet)
		if err := tctx.Err(); err != nil {
			// The same goes for the folders: a port without one looks like the port of no workspace.
			return nil, fmt.Errorf("read where the listening programs run: %w", err)
		}
		assignWorkspaces(ports, cwds, hints)
	}
	return SortAndDedupe(ports), nil
}

func scanViaLsof(ctx context.Context) []protocol.ListeningPort {
	bin, err := exec.LookPath("lsof")
	if err != nil {
		return nil
	}
	cmd := exec.CommandContext(ctx, bin, "-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pcn")
	var out bytes.Buffer
	cmd.Stdout = &out
	_ = cmd.Run() // lsof may exit 1 if partial permissions, stdout still has accessible listeners.
	if out.Len() == 0 {
		return nil
	}
	return parseLsofPorts(out.Bytes())
}

func trimSpaceBytes(b []byte) []byte {
	start := 0
	for start < len(b) && (b[start] == ' ' || b[start] == '\t' || b[start] == '\r') {
		start++
	}
	end := len(b)
	for end > start && (b[end-1] == ' ' || b[end-1] == '\t' || b[end-1] == '\r') {
		end--
	}
	return b[start:end]
}

func parsePositiveIntBytes(b []byte) int {
	if len(b) == 0 {
		return 0
	}
	n := 0
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func parsePortFromAddrBytes(addr []byte) int {
	if sp := bytes.IndexByte(addr, ' '); sp > 0 {
		addr = addr[:sp]
	}
	colon := bytes.LastIndexByte(addr, ':')
	if colon < 0 || colon+1 >= len(addr) {
		return 0
	}
	p := parsePositiveIntBytes(addr[colon+1:])
	if p <= 0 || p > 65535 {
		return 0
	}
	return p
}

func parseLsofPorts(data []byte) []protocol.ListeningPort {
	if len(data) == 0 {
		return nil
	}
	// Estimate capacity by counting "\nn" line starts so res doesn't grow repeatedly.
	est := bytes.Count(data, []byte("\nn"))
	if data[0] == 'n' {
		est++
	}
	if est == 0 {
		return nil
	}
	res := make([]protocol.ListeningPort, 0, est)
	var (
		curPID  int
		curProc string
	)
	for len(data) > 0 {
		var line []byte
		if nl := bytes.IndexByte(data, '\n'); nl >= 0 {
			line = data[:nl]
			data = data[nl+1:]
		} else {
			line = data
			data = nil
		}
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			curPID = parsePositiveIntBytes(trimSpaceBytes(line[1:]))
			curProc = ""
		case 'c':
			curProc = string(trimSpaceBytes(line[1:]))
		case 'n':
			addrBytes := trimSpaceBytes(line[1:])
			port := parsePortFromAddrBytes(addrBytes)
			if port > 0 {
				res = append(res, protocol.ListeningPort{
					Port:    port,
					PID:     curPID,
					Process: curProc,
					Address: string(addrBytes),
					URL:     "http://127.0.0.1:" + strconv.Itoa(port),
				})
			}
		}
	}
	return res
}

func scanViaSS(ctx context.Context) []protocol.ListeningPort {
	bin, err := exec.LookPath("ss")
	if err != nil {
		return nil
	}
	cmd := exec.CommandContext(ctx, bin, "-tlnpH")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil || out.Len() == 0 {
		return nil
	}
	return parseSSPorts(out.Bytes())
}

func nextFieldBytes(b []byte) (field, rest []byte) {
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r') {
		i++
	}
	if i >= len(b) {
		return nil, nil
	}
	start := i
	for i < len(b) && b[i] != ' ' && b[i] != '\t' && b[i] != '\r' {
		i++
	}
	return b[start:i], b[i:]
}

func parseSSPorts(data []byte) []protocol.ListeningPort {
	if len(data) == 0 {
		return nil
	}
	est := bytes.Count(data, []byte{'\n'}) + 1
	res := make([]protocol.ListeningPort, 0, est)
	for len(data) > 0 {
		var line []byte
		if nl := bytes.IndexByte(data, '\n'); nl >= 0 {
			line = data[:nl]
			data = data[nl+1:]
		} else {
			line = data
			data = nil
		}
		// Fields: 0=State 1=Recv-Q 2=Send-Q 3=LocalAddr 4=PeerAddr [5=Process]
		var f0, f1, f2, addr, peer, meta []byte
		f0, line = nextFieldBytes(line)
		if len(f0) == 0 {
			continue
		}
		f1, line = nextFieldBytes(line)
		f2, line = nextFieldBytes(line)
		addr, line = nextFieldBytes(line)
		if len(f1) == 0 || len(f2) == 0 || len(addr) == 0 {
			continue
		}
		port := parsePortFromAddrBytes(addr)
		if port <= 0 {
			continue
		}
		peer, line = nextFieldBytes(line)
		if len(peer) > 0 {
			// The rest of the line, as a program's name can have spaces: users:(("next-server (v1",pid=42,fd=21))
			meta = line
		}
		var procName string
		pid := 0
		if len(meta) > 0 {
			if i := bytes.Index(meta, []byte(`(("`)); i >= 0 {
				rest := meta[i+3:]
				if j := bytes.IndexByte(rest, '"'); j > 0 {
					procName = string(rest[:j])
				}
			}
			if i := bytes.Index(meta, []byte("pid=")); i >= 0 {
				rest := meta[i+4:]
				end := bytes.IndexAny(rest, ",)")
				if end > 0 {
					pid = parsePositiveIntBytes(rest[:end])
				}
			}
		}
		res = append(res, protocol.ListeningPort{
			Port:    port,
			PID:     pid,
			Process: procName,
			Address: string(addr),
			URL:     "http://127.0.0.1:" + strconv.Itoa(port),
		})
	}
	return res
}

func parsePortFromAddr(addr string) int {
	// Handles "*:3000", "127.0.0.1:8080", "[::1]:5173", "127.0.0.1:3000 (LISTEN)"
	if sp := strings.IndexByte(addr, ' '); sp > 0 {
		addr = addr[:sp]
	}
	colon := strings.LastIndexByte(addr, ':')
	if colon < 0 || colon+1 >= len(addr) {
		return 0
	}
	p, err := strconv.Atoi(addr[colon+1:])
	if err != nil || p <= 0 || p > 65535 {
		return 0
	}
	return p
}

func resolvePIDCwds(ctx context.Context, pidSet map[int]struct{}) map[int]string {
	cwds := make(map[int]string, len(pidSet))
	if len(pidSet) == 0 {
		return cwds
	}
	// Fast path on Linux: /proc/<pid>/cwd
	remaining := make([]string, 0, len(pidSet))
	if runtime.GOOS == "linux" {
		for pid := range pidSet {
			if target, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/cwd"); err == nil && target != "" {
				cwds[pid] = target
			} else {
				remaining = append(remaining, strconv.Itoa(pid))
			}
		}
	} else {
		for pid := range pidSet {
			remaining = append(remaining, strconv.Itoa(pid))
		}
	}
	if len(remaining) == 0 {
		return cwds
	}
	// macOS / BSD path: single batched lsof call for all PIDs
	bin, err := exec.LookPath("lsof")
	if err != nil {
		return cwds
	}
	cmd := exec.CommandContext(ctx, bin, "-a", "-p", strings.Join(remaining, ","), "-d", "cwd", "-Fn")
	var out bytes.Buffer
	cmd.Stdout = &out
	_ = cmd.Run()
	parseLsofCwds(out.Bytes(), cwds)
	return cwds
}

func parseLsofCwds(data []byte, cwds map[int]string) {
	curPID := 0
	for len(data) > 0 {
		var line []byte
		if nl := bytes.IndexByte(data, '\n'); nl >= 0 {
			line = data[:nl]
			data = data[nl+1:]
		} else {
			line = data
			data = nil
		}
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			curPID = parsePositiveIntBytes(trimSpaceBytes(line[1:]))
		case 'n':
			if curPID > 0 {
				cwds[curPID] = string(trimSpaceBytes(line[1:]))
			}
		}
	}
}
