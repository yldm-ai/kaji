package sshtunnel

import (
	"cmp"
	"context"
	_ "embed"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"mvdan.cc/sh/v3/syntax"
)

var (
	sshJSONMarshalOpts   = jsonv1.DefaultOptionsV1()
	sshJSONUnmarshalOpts = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsonv1.ReportErrorsWithLegacySemantics(false),
	)
)

// bootstrapScript installs, verifies and starts kaji on a remote host; it is streamed to `bash -s` over the SSH channel, so it needs no temp file and works through ProxyJump (Cindy bootstrap-script.ts).
//
//go:embed bootstrap.sh
var bootstrapScript string

// BootstrapErrorCode classifies why a remote host could not be set up, so the UI can explain it (Orca ssh-host-server-setup-failure.ts).
type BootstrapErrorCode string

const (
	ErrUnsupportedPlatform  BootstrapErrorCode = "unsupported_platform"
	ErrNoBinaryForPlatform  BootstrapErrorCode = "no_binary_for_platform"
	ErrReleaseUnavailable   BootstrapErrorCode = "release_unavailable"
	ErrNoDownloader         BootstrapErrorCode = "no_downloader"
	ErrDownloadFailed       BootstrapErrorCode = "download_failed"
	ErrTransferIncomplete   BootstrapErrorCode = "transfer_incomplete"
	ErrChecksumMismatch     BootstrapErrorCode = "checksum_mismatch"
	ErrInstallFailed        BootstrapErrorCode = "install_failed"
	ErrStopFailed           BootstrapErrorCode = "stop_failed"
	ErrStartFailed          BootstrapErrorCode = "start_failed"
	ErrNotManaged           BootstrapErrorCode = "not_managed"
	ErrHostKeyChanged       BootstrapErrorCode = "host_key_changed"
	ErrHostKeyUnverified    BootstrapErrorCode = "host_key_unverified"
	ErrAuthFailed           BootstrapErrorCode = "auth_failed"
	ErrUnreachable          BootstrapErrorCode = "unreachable"
	ErrForwardingDisabled   BootstrapErrorCode = "forwarding_disabled"
	ErrDaemonNotRunning     BootstrapErrorCode = "daemon_not_running"
	ErrSSHFailed            BootstrapErrorCode = "ssh_failed"
	ErrSessionsBlockUpdate  BootstrapErrorCode = "sessions_block_update"
	ErrDaemonNewer          BootstrapErrorCode = "daemon_newer"
	ErrBootstrapUnsupported BootstrapErrorCode = "unsupported_client"
)

// BootstrapError is a typed SSH setup failure.
type BootstrapError struct {
	Code   BootstrapErrorCode
	Detail string
}

func (e *BootstrapError) Error() string {
	msg := bootstrapErrorText[e.Code]
	if msg == "" {
		msg = string(e.Code)
	}
	if e.Detail != "" {
		return msg + ": " + e.Detail
	}
	return msg
}

var bootstrapErrorText = map[BootstrapErrorCode]string{
	ErrUnsupportedPlatform:  "the host's OS or CPU is not supported",
	ErrNoBinaryForPlatform:  "no kaji binary for the host's platform (set remote_install.url_template in config.yaml, or run setup from a machine of the same OS and CPU)",
	ErrReleaseUnavailable:   "could not get the official kaji release for the host (check this machine's connection, or set remote_install.url_template in config.yaml)",
	ErrNoDownloader:         "the host cannot download kaji",
	ErrDownloadFailed:       "downloading kaji on the host failed",
	ErrTransferIncomplete:   "the build is not on the host yet",
	ErrChecksumMismatch:     "the kaji binary failed its checksum",
	ErrInstallFailed:        "installing kaji on the host failed",
	ErrStopFailed:           "the daemon running on the host did not stop",
	ErrStartFailed:          "the daemon did not start on the host",
	ErrNotManaged:           "the daemon on the host was not installed over SSH, or its version changed meanwhile",
	ErrHostKeyChanged:       "the host key changed; remove the old key from known_hosts if the change is expected",
	ErrHostKeyUnverified:    "ssh could not verify the key of the host, or of a jump host on the way; connect once with ssh in a terminal to see why",
	ErrAuthFailed:           "SSH authentication failed; add the key to ssh-agent or your SSH config",
	ErrUnreachable:          "the host is unreachable",
	ErrForwardingDisabled:   "the host's sshd forbids TCP forwarding (AllowTcpForwarding)",
	ErrDaemonNotRunning:     "Kaji is not running on the host",
	ErrSSHFailed:            "ssh failed",
	ErrSessionsBlockUpdate:  "the host runs work an update would interrupt, so its daemon was not updated",
	ErrDaemonNewer:          "the host has a newer kaji than this machine; update kaji on this machine first, or go back to the older version with `host install --downgrade`",
	ErrBootstrapUnsupported: "SSH host setup needs the desktop app",
}

func hasPrefixFoldASCII(s, lowerPrefix string) bool {
	if len(s) < len(lowerPrefix) {
		return false
	}
	for i := 0; i < len(lowerPrefix); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerPrefix[i] {
			return false
		}
	}
	return true
}

func containsFoldASCII(s, lowerNeedle string) bool {
	n := len(lowerNeedle)
	if n == 0 {
		return true
	}
	if len(s) < n {
		return false
	}
	first := lowerNeedle[0]
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		matched := true
		for j := 1; j < n; j++ {
			ch := s[i+j]
			if ch >= 'A' && ch <= 'Z' {
				ch += 'a' - 'A'
			}
			if ch != lowerNeedle[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func isKnownHostsNoticeLine(line string) bool {
	s := strings.TrimSpace(line)
	return hasPrefixFoldASCII(s, "warning: permanently added ") ||
		hasPrefixFoldASCII(s, "failed to add the host to the list of known hosts") ||
		hasPrefixFoldASCII(s, "could not create directory ")
}

// ClassifySSHFailure maps the ssh client's stderr to a typed failure; ok is false when it names no known cause.
func ClassifySSHFailure(stderr string) (BootstrapErrorCode, bool) {
	var (
		hasOpenFailed  bool
		hasConnRefused bool
		hasConnFailed  bool
		hasUnreachable bool
		hasPermDenied  bool
		hasAdminProhib bool
		hasHostVerify  bool
	)
	for rest := stderr; len(rest) > 0; {
		var line string
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			line = rest[:nl]
			rest = rest[nl+1:]
		} else {
			line = rest
			rest = ""
		}
		if isKnownHostsNoticeLine(line) {
			continue
		}
		if containsFoldASCII(line, "remote host identification has changed") {
			return ErrHostKeyChanged, true
		}
		if !hasHostVerify && containsFoldASCII(line, "host key verification failed") {
			hasHostVerify = true
		}
		if !hasPermDenied && containsFoldASCII(line, "permission denied") {
			hasPermDenied = true
		}
		if containsFoldASCII(line, "administratively prohibited") {
			if sleepingHost(line) != "" {
				return ErrUnreachable, true
			}
			hasAdminProhib = true
		}
		if !hasOpenFailed && containsFoldASCII(line, "open failed") {
			hasOpenFailed = true
		}
		if !hasConnRefused && containsFoldASCII(line, "connection refused") {
			hasConnRefused = true
		}
		if !hasConnFailed && containsFoldASCII(line, "connect failed") {
			hasConnFailed = true
		}
		if !hasUnreachable && (containsFoldASCII(line, "could not resolve hostname") ||
			containsFoldASCII(line, "connection timed out") ||
			containsFoldASCII(line, "no route to host") ||
			containsFoldASCII(line, "operation timed out")) {
			hasUnreachable = true
		}
	}
	switch {
	case hasHostVerify:
		return ErrHostKeyUnverified, true
	case hasPermDenied:
		return ErrAuthFailed, true
	case hasAdminProhib:
		return ErrForwardingDisabled, true
	case hasOpenFailed && (hasConnRefused || hasConnFailed):
		return ErrDaemonNotRunning, true
	case hasUnreachable || hasConnRefused:
		return ErrUnreachable, true
	}
	return "", false
}

// sleepingHost returns what the SSH gateway of a cloud machine says when it refuses a connection because the machine is paused, and "" for any other line. Such a gateway signs the client in itself, so the refusal arrives as that of a channel, which for an ordinary sshd means that it forbids forwarding.
func sleepingHost(line string) string {
	const prohibited = "administratively prohibited: "
	i := strings.Index(strings.ToLower(line), prohibited)
	if i < 0 {
		return ""
	}
	reason := strings.TrimSpace(line[i+len(prohibited):])
	for _, state := range []string{"is suspended", "is paused", "is stopped", "is not running", "is waking up"} {
		if containsFoldASCII(reason, state) {
			return reason
		}
	}
	return ""
}

// withoutKnownHostsNotices drops what ssh says about recording a new host's key, whether it could or not: it connects all the same, so none of it is why a connection failed.
func withoutKnownHostsNotices(stderr string) string {
	// Fast path: when no line is a known-hosts notice, trim without allocating a builder.
	hasNotice := false
	for rest := stderr; len(rest) > 0; {
		var line string
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			line = rest[:nl]
			rest = rest[nl+1:]
		} else {
			line = rest
			rest = ""
		}
		if isKnownHostsNoticeLine(line) {
			hasNotice = true
			break
		}
	}
	if !hasNotice {
		return strings.TrimSpace(stderr)
	}
	var kept strings.Builder
	kept.Grow(len(stderr))
	for rest := stderr; len(rest) > 0; {
		var line string
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			line = rest[:nl+1]
			rest = rest[nl+1:]
		} else {
			line = rest
			rest = ""
		}
		if isKnownHostsNoticeLine(line) {
			continue
		}
		kept.WriteString(line)
	}
	return strings.TrimSpace(kept.String())
}

// Platform is a host's OS and CPU in Go's GOOS/GOARCH names.
type Platform struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
}

func (p Platform) String() string { return p.OS + "/" + p.Arch }

func isASCIIWS(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}

// PlatformFromUname maps `uname -sm` output to a Platform kaji is built for (Orca ssh-remote-platform-detection.ts).
func PlatformFromUname(uname string) (Platform, error) {
	var first, last string
	ascii := true
	for i := 0; i < len(uname); i++ {
		if uname[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		n := len(uname)
		i := 0
		for i < n && isASCIIWS(uname[i]) {
			i++
		}
		start := i
		for i < n && !isASCIIWS(uname[i]) {
			i++
		}
		first = uname[start:i]
		end := n
		for end > i && isASCIIWS(uname[end-1]) {
			end--
		}
		if end > i {
			j := end
			for j > i && !isASCIIWS(uname[j-1]) {
				j--
			}
			last = uname[j:end]
		}
	} else {
		f := strings.Fields(uname)
		if len(f) >= 2 {
			first, last = f[0], f[len(f)-1]
		}
	}
	if first == "" || last == "" {
		return Platform{}, &BootstrapError{Code: ErrUnsupportedPlatform, Detail: strings.TrimSpace(uname)}
	}
	var p Platform
	switch first {
	case "Linux":
		p.OS = "linux"
	case "Darwin":
		p.OS = "darwin"
	}
	switch last {
	case "x86_64", "amd64":
		p.Arch = "amd64"
	case "aarch64", "arm64":
		p.Arch = "arm64"
	}
	if p.OS == "" || p.Arch == "" {
		detail := strings.TrimSpace(uname)
		if strings.HasPrefix(first, "MINGW") || strings.HasPrefix(first, "MSYS") || strings.HasPrefix(first, "CYGWIN") {
			detail += "; Kaji runs in WSL on Windows, and no WSL distribution was found for this SSH user"
		}
		return Platform{}, &BootstrapError{Code: ErrUnsupportedPlatform, Detail: detail}
	}
	return p, nil
}

// ExpandInstallTemplate fills {version}, {os} and {arch} in a remote_install URL template.
func ExpandInstallTemplate(tmpl, version string, p Platform) string {
	idx := strings.IndexByte(tmpl, '{')
	if idx < 0 {
		return tmpl
	}
	var b strings.Builder
	b.Grow(len(tmpl) + len(version) + len(p.OS) + len(p.Arch))
	pos := 0
	for idx >= 0 {
		at := pos + idx
		b.WriteString(tmpl[pos:at])
		rest := tmpl[at:]
		switch {
		case strings.HasPrefix(rest, "{version}"):
			b.WriteString(version)
			pos = at + len("{version}")
		case strings.HasPrefix(rest, "{os}"):
			b.WriteString(p.OS)
			pos = at + len("{os}")
		case strings.HasPrefix(rest, "{arch}"):
			b.WriteString(p.Arch)
			pos = at + len("{arch}")
		default:
			b.WriteByte('{')
			pos = at + 1
		}
		idx = strings.IndexByte(tmpl[pos:], '{')
	}
	b.WriteString(tmpl[pos:])
	return b.String()
}

// Probe markers delimit the sections of the probe output, so login banners and shell noise around them are ignored.
const (
	probeUname   = "__KAJI_PROBE_UNAME__"
	probeVersion = "__KAJI_PROBE_VERSION__"
	probeSHA     = "__KAJI_PROBE_SHA256__"
	probeStatus  = "__KAJI_PROBE_STATUS__"
	probeBusy    = "__KAJI_PROBE_BUSY__"
	probeListen  = "__KAJI_PROBE_LISTEN__"
	probeHome    = "__KAJI_PROBE_HOME__"
	probeCommand = "__KAJI_PROBE_COMMAND__"
	probeEnd     = "__KAJI_PROBE_END__"
)

// probeScript reports the platform, the installed kaji and its daemon without changing anything; it runs in `sh -s` so the login shell's syntax does not matter.
const probeScript = `unset KAJI_HOST
bin="$HOME/.kaji/bin/kaji"
echo ` + probeUname + `
uname -sm
echo ` + probeVersion + `
[ -x "$bin" ] && KAJI_NO_FORWARD=1 "$bin" version --json 2>/dev/null
echo
echo ` + probeSHA + `
if [ -x "$bin" ]; then
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$bin" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then shasum -a 256 "$bin" | awk '{print $1}'
  fi
fi
echo ` + probeStatus + `
[ -x "$bin" ] && "$bin" daemon status --json 2>/dev/null
echo
echo ` + probeBusy + `
[ -x "$bin" ] && "$bin" daemon busy --json 2>/dev/null
echo
echo ` + probeListen + `
[ -x "$bin" ] && "$bin" daemon config get listen_addr --json 2>/dev/null
echo
echo ` + probeEnd + `
`

// ProbeResult describes a remote host before setup.
type ProbeResult struct {
	Uname     string   `json:"uname"`
	Platform  Platform `json:"platform"`
	Installed bool     `json:"installed"`
	Version   string   `json:"version,omitempty"`
	SHA256    string   `json:"sha256,omitempty"`
	// Home is the Kaji home of the kaji that ProbeDaemon found. Probe leaves it empty.
	Home string `json:"home,omitempty"`
	// Command is the path of that kaji. Probe leaves it empty.
	Command string `json:"command,omitempty"`
	// Daemon state from `kaji daemon status --json` on the host.
	DaemonRunning  bool   `json:"daemonRunning"`
	DaemonHealthy  bool   `json:"daemonHealthy"`
	ServiceManaged bool   `json:"serviceManaged"`
	DesktopManaged bool   `json:"desktopManaged"`
	DaemonVersion  string `json:"daemonVersion,omitempty"`
	// ListenAddr is where the running daemon listens, and ConfigListen the listen_addr of the host's config.yaml. Both are empty when the host did not say.
	ListenAddr   string `json:"listenAddr,omitempty"`
	ConfigListen string `json:"configListen,omitempty"`
	// WebUI says that the running daemon was started with --web-ui, and WebUIDir is the folder of --web-ui-dir. An older kaji on the host does not tell.
	WebUI           bool   `json:"webUI,omitempty"`
	WebUIDir        string `json:"webUIDir,omitempty"`
	RunningSessions int    `json:"runningSessions"`
	Terminals       int    `json:"terminals"`
	// Busy is the daemon's own report of the work a restart would cut short, from `kaji daemon busy --json`; nil when it gave none.
	Busy *BusyReport `json:"busy,omitempty"`
}

// BusyReport is the part of protocol.DaemonBusy that setup reads.
type BusyReport struct {
	Busy    bool     `json:"busy"`
	Reasons []string `json:"reasons,omitempty"`
}

// BlockingWork names the work a restart of the remote daemon would cut short, "" for none. Turns in worker processes and terminals go on without the daemon and do not count; a daemon that reports no busy state is taken to keep nothing alive.
func (r ProbeResult) BlockingWork() string {
	switch {
	case r.Busy != nil && !r.Busy.Busy:
		return ""
	case r.Busy != nil:
		return strings.Join(r.Busy.Reasons, ", ")
	case r.RunningSessions > 0 || r.Terminals > 0:
		return fmt.Sprintf("%d running sessions, %d terminals", r.RunningSessions, r.Terminals)
	}
	return ""
}

// ParseProbeOutput reads the marker-delimited probe output.
func ParseProbeOutput(out string) (ProbeResult, error) {
	const (
		secNone = iota
		secUname
		secVersion
		secSHA
		secStatus
		secBusy
		secListen
		secHome
		secCommand
	)
	cur := secNone
	ended := false
	var (
		unameLine  string
		hasUname   bool
		shaLine    string
		hasSHA     bool
		homeLine   string
		hasHome    bool
		command    string
		verSingle  string
		verBuf     strings.Builder
		statSingle string
		statBuf    strings.Builder
		busySingle string
		busyBuf    strings.Builder
		listen     string
	)
	appendSection := func(single *string, buf *strings.Builder, line string) {
		if buf.Len() > 0 {
			buf.WriteByte('\n')
			buf.WriteString(line)
			return
		}
		if *single == "" {
			*single = line
			return
		}
		buf.Grow(len(*single) + 1 + len(line))
		buf.WriteString(*single)
		buf.WriteByte('\n')
		buf.WriteString(line)
	}
	sectionString := func(single string, buf *strings.Builder) string {
		if buf.Len() > 0 {
			return buf.String()
		}
		return single
	}
	for rest := out; len(rest) > 0; {
		var line string
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			line = rest[:nl]
			rest = rest[nl+1:]
		} else {
			line = rest
			rest = ""
		}
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		if len(line) >= len(probeEnd) && line[0] == '_' {
			switch line {
			case probeUname:
				cur = secUname
				continue
			case probeVersion:
				cur = secVersion
				continue
			case probeSHA:
				cur = secSHA
				continue
			case probeStatus:
				cur = secStatus
				continue
			case probeBusy:
				cur = secBusy
				continue
			case probeListen:
				cur = secListen
				continue
			case probeHome:
				cur = secHome
				continue
			case probeCommand:
				cur = secCommand
				continue
			case probeEnd:
				ended = true
				cur = secNone
				continue
			}
		}
		if cur == secNone || strings.TrimSpace(line) == "" {
			continue
		}
		switch cur {
		case secUname:
			if !hasUname {
				unameLine = line
				hasUname = true
			}
		case secVersion:
			appendSection(&verSingle, &verBuf, line)
		case secSHA:
			if !hasSHA {
				shaLine = line
				hasSHA = true
			}
		case secStatus:
			appendSection(&statSingle, &statBuf, line)
		case secBusy:
			appendSection(&busySingle, &busyBuf, line)
		case secListen:
			listen += line
		case secHome:
			if !hasHome {
				homeLine = line
				hasHome = true
			}
		case secCommand:
			if command == "" {
				command = line
			}
		}
	}
	if !ended || !hasUname {
		return ProbeResult{}, &BootstrapError{Code: ErrSSHFailed, Detail: "the host did not answer the probe"}
	}
	var r ProbeResult
	r.Uname = strings.TrimSpace(unameLine)
	p, err := PlatformFromUname(r.Uname)
	if err != nil {
		return ProbeResult{Uname: r.Uname}, err
	}
	r.Platform = p
	sc := probeScratchPool.Get().(*probeScratch)
	jsonBuf := sc.buf
	if v := sectionString(verSingle, &verBuf); v != "" {
		sc.verInfo.Version = ""
		if unmarshalSectionJSON(&jsonBuf, v, &sc.verInfo) == nil && sc.verInfo.Version != "" {
			r.Installed, r.Version = true, sc.verInfo.Version
		}
		sc.verInfo.Version = ""
	}
	if hasHome {
		r.Home = homeLine
	}
	r.Command = command
	if hasSHA {
		r.SHA256 = lowerASCIITrimmed(shaLine)
	}
	if st := sectionString(statSingle, &statBuf); st != "" {
		sc.status = probeStatusJSON{}
		if unmarshalSectionJSON(&jsonBuf, st, &sc.status) == nil {
			r.DaemonRunning = sc.status.Process.Running
			r.DaemonHealthy = sc.status.Process.Healthy
			r.ServiceManaged = sc.status.Process.ServiceManaged
			r.DesktopManaged = sc.status.Process.DesktopManaged
			r.WebUI, r.WebUIDir = sc.status.Process.WebUI, sc.status.Process.WebUIDir
			r.DaemonVersion = sc.status.RPC.Version
			r.ListenAddr = sc.status.RPC.ListenAddr
			r.RunningSessions = sc.status.RPC.RunningSessions
			r.Terminals = sc.status.RPC.Terminals
		}
		sc.status = probeStatusJSON{}
	}
	if b := sectionString(busySingle, &busyBuf); b != "" {
		var busy BusyReport
		if unmarshalSectionJSON(&jsonBuf, b, &busy) == nil {
			r.Busy = &busy
		}
	}
	if listen != "" {
		var setting struct {
			Set   bool   `json:"set"`
			Value string `json:"value"`
		}
		if unmarshalSectionJSON(&jsonBuf, listen, &setting) == nil && setting.Set {
			r.ConfigListen = setting.Value
		}
	}
	if cap(jsonBuf) <= 16*1024 {
		sc.buf = jsonBuf[:0]
	} else {
		sc.buf = nil
	}
	probeScratchPool.Put(sc)
	return r, nil
}

type probeStatusJSON struct {
	Process struct {
		Running        bool   `json:"running"`
		Healthy        bool   `json:"healthy"`
		ServiceManaged bool   `json:"serviceManaged"`
		DesktopManaged bool   `json:"desktopManaged"`
		WebUI          bool   `json:"webUI"`
		WebUIDir       string `json:"webUIDir"`
	} `json:"process"`
	RPC struct {
		Version         string `json:"version"`
		ListenAddr      string `json:"listenAddr"`
		RunningSessions int    `json:"runningSessions"`
		Terminals       int    `json:"terminals"`
	} `json:"rpc"`
}

type probeScratch struct {
	buf     []byte
	verInfo struct {
		Version string `json:"version"`
	}
	status probeStatusJSON
}

var probeScratchPool = sync.Pool{
	New: func() any {
		return &probeScratch{buf: make([]byte, 0, 512)}
	},
}

func lowerASCIITrimmed(s string) string {
	s = strings.TrimSpace(s)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 0x80 {
			return strings.ToLower(s)
		}
	}
	return s
}

func unmarshalSectionJSON(buf *[]byte, s string, dst any) error {
	*buf = append((*buf)[:0], s...)
	return jsonv2.Unmarshal(*buf, dst, sshJSONUnmarshalOpts)
}

// BootstrapEvent is one line of installer output: a progress step, "installing" once setup starts to change the host, the final READY, a typed ERROR, or a relayed log line.
type BootstrapEvent struct {
	Kind    string             `json:"kind"` // "progress" | "installing" | "ready" | "error" | "log"
	Message string             `json:"message"`
	Code    BootstrapErrorCode `json:"code,omitempty"`
}

// ParseBootstrapLine reads one installer output line.
func ParseBootstrapLine(line string) BootstrapEvent {
	line = strings.TrimRight(line, "\r")
	head, rest, _ := strings.Cut(line, " ")
	switch head {
	case "PROGRESS":
		return BootstrapEvent{Kind: "progress", Message: rest}
	case "READY":
		return BootstrapEvent{Kind: "ready", Message: rest}
	case "ERROR":
		code, detail, _ := strings.Cut(rest, " ")
		return BootstrapEvent{Kind: "error", Code: BootstrapErrorCode(code), Message: detail}
	}
	return BootstrapEvent{Kind: "log", Message: line}
}

// InstallSource says how the installer gets the kaji binary.
type InstallSource string

const (
	// SourceStdin streams this machine's kaji binary to the host after the script.
	SourceStdin InstallSource = "stdin"
	// SourceURL downloads it on the host from remote_install.url_template.
	SourceURL InstallSource = "url"
	// SourceRelease has this machine download and verify the official release for the host's platform; Bootstrap then streams it like SourceStdin. It can be a newer one than asked for, when that is no longer published.
	SourceRelease InstallSource = "release"
	// SourceNone keeps the binary already installed for the version.
	SourceNone InstallSource = "none"
)

// LocalBinary is a kaji CLI on this machine, streamable to hosts of its platform.
type LocalBinary struct {
	Path     string
	Platform Platform
	Version  string
	SHA256   string
	Size     int64
}

// BootstrapOptions configures one host setup.
type BootstrapOptions struct {
	Target Target
	// Version is the kaji version to run on the host.
	Version string
	// Local is this machine's CLI; nil or another platform falls back to the URL templates, then Release.
	Local *LocalBinary
	// URLTemplate and ChecksumURLTemplate are DaemonConfig.RemoteInstall.
	URLTemplate         string
	ChecksumURLTemplate string
	// Release downloads the official CLI of Version for a platform to this machine and verifies it; nil offers no release.
	Release func(context.Context, Platform) (*LocalBinary, error)
	// Service runs the remote daemon as a launchd/systemd user service.
	Service bool
	// Force updates a daemon even when that interrupts the work it runs.
	Force bool
	// Downgrade reports whether replacing kaji of version from with version to goes back to an older build, which setup refuses with ErrDaemonNewer (backendrelease.Downgrade; that package imports this one). Nil lets setup install an older build.
	Downgrade func(from, to string) bool
	// UpdateFrom limits setup to updating the daemon it installed earlier, as long as that daemon still runs this version; anything else fails with ErrNotManaged and leaves the host alone. Empty sets up any host.
	UpdateFrom string
}

// InstallPlan is what Bootstrap will do on a probed host.
type InstallPlan struct {
	Source InstallSource
	// URL and ChecksumURL are set for SourceURL.
	URL         string
	ChecksumURL string
	// Restart stops a running daemon of another version before starting the new one.
	Restart bool
	// Force stops it whatever it runs.
	Force bool
	// RollBackTo is the version to start again when the new one does not come up, "" for none.
	RollBackTo string
	// UpToDate means the host already runs this version healthily; nothing is installed.
	UpToDate bool
	// Service runs the daemon as a user service: when asked, or when the host already does, since setup never takes a service away.
	Service bool
	// Listen is the address the daemon is started with, "" for the one in the host's config.yaml.
	Listen string
	// OutOfReach is the address the daemon listened on before when the tunnel does not end there.
	OutOfReach string
	// WebUI and WebUIDir have the daemon serve the web app as the one before did because of its flags. A service has none, and what config.yaml says applies anyway.
	WebUI    bool
	WebUIDir string
}

// planListen decides where the daemon listens. Setup never widens who can reach it: it keeps the address of the daemon that runs, or for one that is stopped that of config.yaml, and otherwise takes the loopback address where the tunnel ends. An address that config.yaml has as well is left to it, so that a later change there still counts.
func planListen(probe ProbeResult, daemonPort int) (listen, outOfReach string) {
	loopback := net.JoinHostPort("127.0.0.1", strconv.Itoa(daemonPort))
	before := probe.ListenAddr
	if !probe.DaemonRunning {
		before = probe.ConfigListen
	}
	if before == "" {
		return loopback, ""
	}
	addr := bindAddr(before)
	if addr != loopback && addr != net.JoinHostPort("", strconv.Itoa(daemonPort)) {
		return loopback, before
	}
	if addr == bindAddr(probe.ConfigListen) {
		return "", ""
	}
	return before, ""
}

// bindAddr writes a listen address in one way: without a host for every address of the computer, as Go listens on both IP versions for each of them, and with 127.0.0.1 for localhost.
func bindAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		host = ""
	} else if strings.EqualFold(host, "localhost") {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

// PlanInstall decides how to bring a probed host to opts.Version, in the reviewer-ordered sources: the local binary when the platform matches, then the configured URL templates, then the official release, else a typed no_binary_for_platform error.
func PlanInstall(probe ProbeResult, opts BootstrapOptions) (InstallPlan, error) {
	if opts.UpdateFrom != "" && (!probe.Installed || !probe.DaemonRunning || !probe.DaemonHealthy || probe.DesktopManaged || probe.DaemonVersion != opts.UpdateFrom) {
		return InstallPlan{}, &BootstrapError{Code: ErrNotManaged}
	}
	// The running daemon may be another build than the installed one; without it, the installed one last used the host's data.
	if current := cmp.Or(probe.DaemonVersion, probe.Version); opts.Downgrade != nil && opts.Downgrade(current, opts.Version) {
		return InstallPlan{}, &BootstrapError{Code: ErrDaemonNewer, Detail: current + " > " + opts.Version}
	}
	sameBinary := probe.Installed && probe.Version == opts.Version
	if sameBinary && opts.Local != nil && opts.Local.Platform == probe.Platform && opts.Local.SHA256 != "" && probe.SHA256 != "" && probe.SHA256 != opts.Local.SHA256 {
		// Same version string, different build (development binaries): replace it like an update.
		sameBinary = false
	}
	listen, outOfReach := planListen(probe, cmp.Or(opts.Target.DaemonPort, DefaultDaemonPort))
	if opts.UpdateFrom != "" && outOfReach != "" {
		// Something else on the host leads the tunnel to the daemon, and would be in the way of one on loopback.
		return InstallPlan{}, &BootstrapError{Code: ErrNotManaged, Detail: "it listens on " + outOfReach}
	}
	service := opts.Service || probe.ServiceManaged
	running := probe.DaemonRunning && probe.DaemonHealthy
	if sameBinary && running && probe.DaemonVersion == opts.Version && probe.ServiceManaged == service {
		return InstallPlan{Source: SourceNone, UpToDate: true, Service: service, OutOfReach: outOfReach}, nil
	}
	outdated := running && (!sameBinary || (probe.DaemonVersion != "" && probe.DaemonVersion != opts.Version))
	restart := outdated || (running && probe.ServiceManaged != service)
	if work := probe.BlockingWork(); restart && work != "" && !opts.Force {
		return InstallPlan{}, &BootstrapError{Code: ErrSessionsBlockUpdate, Detail: work}
	}
	plan := InstallPlan{Restart: restart, Force: opts.Force, Service: service, Listen: listen, OutOfReach: outOfReach}
	if restart && probe.DaemonVersion != opts.Version {
		plan.RollBackTo = probe.DaemonVersion
	}
	if probe.DaemonRunning && !service {
		plan.WebUI, plan.WebUIDir = probe.WebUI, probe.WebUIDir
	}
	switch {
	case sameBinary:
		plan.Source = SourceNone
	case opts.Local != nil && opts.Local.Platform == probe.Platform && opts.Local.Path != "":
		plan.Source = SourceStdin
	case strings.TrimSpace(opts.URLTemplate) != "":
		plan.Source = SourceURL
		plan.URL = ExpandInstallTemplate(strings.TrimSpace(opts.URLTemplate), opts.Version, probe.Platform)
		if c := strings.TrimSpace(opts.ChecksumURLTemplate); c != "" {
			plan.ChecksumURL = ExpandInstallTemplate(c, opts.Version, probe.Platform)
		}
	case opts.Release != nil:
		plan.Source = SourceRelease
	default:
		return InstallPlan{}, &BootstrapError{Code: ErrNoBinaryForPlatform, Detail: probe.Platform.String()}
	}
	return plan, nil
}

// installArgs are the bootstrap script's positional arguments for a plan.
func installArgs(plan InstallPlan, opts BootstrapOptions) []string {
	arg1, arg2 := "", ""
	switch plan.Source {
	case SourceStdin:
		arg1, arg2 = fmt.Sprint(opts.Local.Size), opts.Local.SHA256
	case SourceURL:
		arg1, arg2 = plan.URL, plan.ChecksumURL
	}
	flag := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}
	restart := flag(plan.Restart)
	if plan.Restart && plan.Force {
		restart = "force"
	}
	return []string{opts.Version, plan.Listen, string(plan.Source), arg1, arg2, flag(plan.Service), restart, plan.RollBackTo, flag(plan.WebUI), plan.WebUIDir}
}

// isPlainPOSIXWord reports whether s is non-empty and consists only of characters that syntax.Quote(..., syntax.LangPOSIX) leaves unquoted.
func isPlainPOSIXWord(s string) bool {
	if len(s) == 0 {
		return false
	}
	// Leading '~' triggers tilde expansion in POSIX sh, so let syntax.Quote handle it.
	if s[0] == '~' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			continue
		}
		switch c {
		case '-', '_', '.', '/', ':', '@', '+', ',', '%':
			continue
		default:
			return false
		}
	}
	return true
}

// installCommand is the remote command line that runs the streamed script with args, each quoted as one POSIX shell word because the remote login shell is unknown.
func installCommand(args []string) (string, error) {
	const prefix = "bash -s --"
	size := len(prefix)
	for _, a := range args {
		size += 1 + len(a)
	}
	var b strings.Builder
	b.Grow(size)
	b.WriteString(prefix)
	for _, a := range args {
		b.WriteByte(' ')
		if isPlainPOSIXWord(a) {
			b.WriteString(a)
			continue
		}
		q, err := syntax.Quote(a, syntax.LangPOSIX)
		if err != nil {
			return "", fmt.Errorf("install argument %q: %w", a, err)
		}
		b.WriteString(q)
	}
	return b.String(), nil
}

// sshArgs builds the ssh arguments for a bootstrap command.
func (t Target) sshArgs(remoteCommand string) ([]string, error) {
	t, err := t.Normalize()
	if err != nil {
		return nil, err
	}
	args := t.connectOptions("15")
	if t.SSHPort != 0 {
		args = append(args, "-p", fmt.Sprint(t.SSHPort))
	}
	return append(args, t.Host, remoteCommand), nil
}

// sendArgs are sshArgs for a command that reads a build on its standard input. A build takes a third of its size compressed, which decides whether it gets to a host behind a slow line in time.
func (t Target) sendArgs(remoteCommand string) ([]string, error) {
	args, err := t.sshArgs(remoteCommand)
	if err != nil {
		return nil, err
	}
	return append([]string{"-o", "Compression=yes"}, args...), nil
}
