//go:build !js

package cmdutil

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/system/control"
	"github.com/yldm-ai/kaji/packages/daemon/system/service"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// ErrNoPairingAddress reports a pairing link that names no address the CLI can dial, as links made for the former relay do.
var ErrNoPairingAddress = errors.New("this pairing link has no direct address; create a new one on the host, or pair over Tailscale in the Kaji app")

// effectiveHost returns --host, else $KAJI_HOST. Like Paseo, --home and --host (or KAJI_HOME and KAJI_HOST without an explicit flag) are mutually exclusive.
func effectiveHost(homeFlagSet, hostFlagSet bool) (string, error) {
	if hostFlagSet && strings.TrimSpace(FlagHost) == "" {
		return "", errors.New("--host requires a non-empty value")
	}
	if homeFlagSet && strings.TrimSpace(FlagHome) == "" {
		return "", errors.New("--home requires a non-empty value")
	}
	if homeFlagSet && hostFlagSet {
		return "", errors.New("choose either --home or --host, not both")
	}
	if hostFlagSet {
		return strings.TrimSpace(FlagHost), nil
	}
	if homeFlagSet {
		return "", nil
	}
	envHost := strings.TrimSpace(os.Getenv("KAJI_HOST"))
	if envHost != "" && strings.TrimSpace(os.Getenv("KAJI_HOME")) != "" {
		return "", errors.New("KAJI_HOME and KAJI_HOST are both set; choose --home or --host explicitly")
	}
	return envHost, nil
}

// RemoteHost returns the daemon that --host names, or else $KAJI_HOST, and "" when a command acts on the home of this computer. A command that reads or changes that home itself has to ask this rather than FlagHost.
func RemoteHost() (string, error) {
	return effectiveHost(globalFlagChanged("home"), globalFlagChanged("host"))
}

// IsPairingLink reports whether a --host value is a pairing offer (link or raw JSON offer) rather than an address.
func IsPairingLink(host string) bool {
	h := strings.TrimSpace(host)
	if strings.HasPrefix(h, "{") || strings.HasPrefix(h, "kaji://") || strings.HasPrefix(h, "paseo://") {
		return true
	}
	return strings.HasPrefix(h, "https://") && (strings.Contains(h, "offer=") || strings.Contains(h, "#offer"))
}

// hostToWSURL turns host:port or a ws(s):// URL into the daemon's WebSocket URL. An anytls:// or ssh:// URI stays as it is for client.DialTransport.
func hostToWSURL(host string) string {
	if strings.HasPrefix(host, "ws://") || strings.HasPrefix(host, "wss://") || anytls.IsURI(host) || isSSHURI(host) {
		return host
	}
	return "ws://" + host + "/ws"
}

func isSSHURI(host string) bool { return strings.HasPrefix(host, "ssh://") }

// targetFromHost builds the client options for an explicit host value.
func targetFromHost(host, token string) (client.Options, error) {
	host = strings.TrimSpace(host)
	base := client.Options{ClientType: protocol.ClientCLI, AuthToken: token}
	if isSSHURI(host) {
		if _, err := sshtunnel.ParseURI(host); err != nil {
			return client.Options{}, err
		}
	}
	if !IsPairingLink(host) {
		base.URL = hostToWSURL(host)
		return base, nil
	}
	offer, err := relay.DecodePairingURL(host)
	if err != nil {
		return client.Options{}, fmt.Errorf("invalid pairing link: %w", err)
	}
	if offer.TailnetURL != "" {
		return client.Options{}, errors.New("open this Tailscale invitation in the native Kaji app")
	}
	if base.AuthToken == "" {
		base.AuthToken = cmp.Or(pairedLinkCredential(offer.AuthToken), offer.AuthToken)
	}
	if offer.DirectURL == "" {
		return client.Options{}, ErrNoPairingAddress
	}
	base.URL = offer.DirectURL
	// The host lists its paired devices by the names they give.
	base.ClientName, _ = os.Hostname()
	return base, nil
}

// daemonHome is the home whose daemon a command talks to: the chosen one, else that of this computer's daemon, which the desktop app shows too. "" stands for the default home.
func daemonHome() string {
	if chosenHome() != "" || FlagHome != "" {
		return FlagHome
	}
	if home, running := service.HostHome(); running {
		return home
	}
	return ""
}

// localWSURL discovers the local daemon from daemonHome (PID record, then config), falling back to the default port. A config that cannot be read is an error, because the daemon of another home may answer on the default port.
func localWSURL() (string, error) {
	home := daemonHome()
	records, err := config.OpenRecords(home)
	if err != nil {
		return "", err
	}
	if rec, err := records.ReadPID(); err == nil && rec.ListenAddr != "" {
		if rec.Replacing {
			// Only the next version publishes the credential this command needs.
			_, _, _ = control.Find(home)
		}
		return config.LocalWSURL(rec.ListenAddr), nil
	}
	if !config.Exists(home) {
		return "ws://127.0.0.1:6767/ws", nil
	}
	mgr, err := config.Open(home)
	if err != nil {
		return "", err
	}
	if addr := mgr.Config().ListenAddr; addr != "" {
		return config.LocalWSURL(addr), nil
	}
	return "ws://127.0.0.1:6767/ws", nil
}

// slowDaemonTimeout is how long a daemon that is there may take to say that it is the one of the chosen home.
const slowDaemonTimeout = 10 * time.Second

func resolveDaemonTarget() (client.Options, error) {
	host, err := RemoteHost()
	if err != nil {
		return client.Options{}, err
	}
	if host != "" {
		return targetFromHost(host, FlagToken)
	}
	if globalFlagChanged("app") {
		// Never fall back to the configured or default port: another company's daemon may answer there.
		inst, ok, err := control.Find(FlagHome)
		if err != nil {
			return client.Options{}, err
		}
		if !ok || !inst.Healthy && !inst.Answers(slowDaemonTimeout) {
			return client.Options{}, fmt.Errorf("the daemon of the running Kaji app is not running (home %s)", FlagHome)
		}
		return client.Options{URL: config.LocalWSURL(inst.ListenAddr), ClientType: protocol.ClientCLI, AuthToken: FlagToken}, nil
	}
	if home := chosenHome(); home != "" {
		// The configured port says nothing about whose daemon answers there: a new home is configured with the default port, which the user's main daemon has.
		inst, ok, err := control.Find(FlagHome)
		if err != nil {
			return client.Options{}, err
		}
		if !ok {
			return client.Options{}, fmt.Errorf("no daemon is running for the Kaji home %s; start one with kaji daemon start, or choose a daemon with --host", home)
		}
		if !inst.Healthy && !inst.Answers(slowDaemonTimeout) {
			// The record outlives a crash, after which the process may be any other one and the port another daemon's.
			return client.Options{}, fmt.Errorf("the daemon recorded for the Kaji home %s (PID %d, %s) does not answer; start it with kaji daemon start, or choose a daemon with --host", home, inst.PID, inst.ListenAddr)
		}
		return client.Options{URL: config.LocalWSURL(inst.ListenAddr), ClientType: protocol.ClientCLI, AuthToken: FlagToken}, nil
	}
	url, err := localWSURL()
	if err != nil {
		return client.Options{}, err
	}
	return client.Options{URL: url, ClientType: protocol.ClientCLI, AuthToken: FlagToken}, nil
}

// chosenHome returns the Kaji home named by --home, $KAJI_HOME or $PASEO_HOME, as config.ResolveHomeDir reads them, or "" when the CLI uses the default one.
func chosenHome() string {
	if globalFlagChanged("home") {
		return FlagHome
	}
	return cmp.Or(strings.TrimSpace(os.Getenv("KAJI_HOME")), strings.TrimSpace(os.Getenv("PASEO_HOME")))
}

// DaemonChosen reports whether a flag or the environment names the daemon, rather than leaving it to the default home.
func DaemonChosen() bool {
	return globalFlagChanged("host") || chosenHome() != "" || strings.TrimSpace(os.Getenv("KAJI_HOST")) != ""
}

func dialTarget(ctx context.Context, opts client.Options, handlers client.EventHandlers) (*client.Client, error) {
	cl := client.New(opts, handlers)
	if err := cl.Connect(ctx); err != nil {
		return nil, err
	}
	if credential := cl.ServerInfo().IssuedCredential; credential != "" {
		keepIssued(opts.AuthToken, credential)
	}
	return cl, nil
}

// TerminalQR renders a pairing link as a compact QR code made of half-block characters. Low error correction keeps links of up to 425 characters, which is one with several addresses, within 80 columns.
func TerminalQR(link string) (string, error) {
	qr, err := qrcode.New(link, qrcode.Low)
	if err != nil {
		return "", err
	}
	return qr.ToSmallString(false), nil
}

// FittingQR draws a long link with as few squares as possible, for a terminal of the given size: the code, or how large the terminal has to be for it. A size of 0 is unknown and fits.
func FittingQR(link string, width, height int) (code string, needWidth, needHeight int, err error) {
	qr, err := qrcode.New(link, qrcode.Low)
	if err != nil {
		return "", 0, 0, err
	}
	side := len(qr.Bitmap())
	// Two rows of squares share a line, and three lines are for the text around it.
	needWidth, needHeight = side, (side+1)/2+3
	if width > 0 && width < needWidth || height > 0 && height < needHeight {
		return "", needWidth, needHeight, nil
	}
	return qr.ToSmallString(false), needWidth, needHeight, nil
}

// RootFlagChanged lets helpers ask whether a persistent root flag was set explicitly.
var RootFlagChanged func(name string) bool

func globalFlagChanged(name string) bool {
	if RootFlagChanged == nil {
		return false
	}
	return RootFlagChanged(name)
}
