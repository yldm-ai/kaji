//go:build !js

package cloud

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
	"tailscale.com/client/tailscale/v2"
	"tailscale.com/net/tsaddr"
)

const (
	// joinTimeout covers the installation of Tailscale and the sign-in.
	joinTimeout = 5 * time.Minute
	// reachTimeout is how long a node that joined may take to answer at its new address.
	reachTimeout = time.Minute
	reachLook    = 20 * time.Second
	// joinKeyTTL is how long the key of a node can be used, once.
	joinKeyTTL = 10 * time.Minute
)

// Tailnet manages the devices of the user's tailnet that are cloud nodes.
type Tailnet interface {
	// Key returns a key with which one ephemeral device can join.
	Key(ctx context.Context, c protocol.CloudTailscale, name string) (string, error)
	// Remove removes every device called name that has the tag of the nodes. It is no error when there is none.
	Remove(ctx context.Context, c protocol.CloudTailscale, name string) error
}

// Tailscale is the Tailnet at Tailscale's own API.
type Tailscale struct {
	base *url.URL // replaces the address of the API (tests)
}

func (t Tailscale) client(c protocol.CloudTailscale) (*tailscale.Client, error) {
	secret, err := os.ReadFile(c.SecretFile)
	if err != nil {
		return nil, fmt.Errorf("the secret of the Tailscale OAuth client cannot be read: %w", err)
	}
	return &tailscale.Client{BaseURL: t.base, UserAgent: "kaji", Auth: &tailscale.OAuth{ClientID: c.ClientID, ClientSecret: strings.TrimSpace(string(secret))}}, nil
}

func (t Tailscale) Key(ctx context.Context, c protocol.CloudTailscale, name string) (string, error) {
	api, err := t.client(c)
	if err != nil {
		return "", err
	}
	req := tailscale.CreateKeyRequest{ExpirySeconds: int64(joinKeyTTL / time.Second), Description: name}
	req.Capabilities.Devices.Create.Ephemeral = true
	req.Capabilities.Devices.Create.Preauthorized = true
	req.Capabilities.Devices.Create.Tags = []string{c.Tag}
	key, err := api.Keys().CreateAuthKey(ctx, req)
	if err != nil {
		return "", err
	}
	return key.Key, nil
}

func (t Tailscale) Remove(ctx context.Context, c protocol.CloudTailscale, name string) error {
	api, err := t.client(c)
	if err != nil {
		return err
	}
	devices, err := api.Devices().List(ctx)
	if err != nil {
		return err
	}
	for _, d := range devices {
		if !nodeDevice(d, c.Tag, name) {
			continue
		}
		if e := api.Devices().Delete(ctx, d.NodeID); e != nil && !tailscale.IsNotFound(e) {
			err = errors.Join(err, e)
		}
	}
	return err
}

// nodeDevice reports whether d is the cloud node called name. The name alone could be that of any computer.
func nodeDevice(d tailscale.Device, tag, name string) bool {
	return d.Hostname == name && d.IsEphemeral && slices.Contains(d.Tags, tag)
}

// joinScript installs Tailscale from its own package repository and signs the machine in with the key in the file $1, as $2. An earlier identity of the machine, which Tailscale forgets while it is stopped, is given up. Then it prints the address. The node takes neither names nor routes from the tailnet. It has no single quotes.
const joinScript = `set -eo pipefail
f=$1 name=$2
if ! command -v tailscale >/dev/null; then
  . /etc/os-release
  repo="https://pkgs.tailscale.com/stable/$ID/$VERSION_CODENAME"
  get() { curl -fsSL --retry 5 --retry-all-errors --connect-timeout 20 --max-time 60 "$1" | sudo tee "$2" >/dev/null; }
  sudo mkdir -p /usr/share/keyrings
  get "$repo.noarmor.gpg" /usr/share/keyrings/tailscale-archive-keyring.gpg
  get "$repo.tailscale-keyring.list" /etc/apt/sources.list.d/tailscale.list
  sudo env DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=240 -o Acquire::Retries=5 update -q >&2
  sudo env DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=240 -o Acquire::Retries=5 install -qy --no-install-recommends tailscale >&2
fi
sudo systemctl enable --now tailscaled >&2
sudo tailscale up --reset --force-reauth --timeout=60s --hostname="$name" --accept-dns=false --accept-routes=false --auth-key="file:$f" >&2
tailscale ip -4`

// target is how the daemon reaches a node: in the tailnet once the node joined it.
func (m *Manager) target(rec store.CloudNodeRecord) (sshtunnel.Target, error) {
	return nodeTarget(m.dir(rec.Node.ID), cmp.Or(rec.Node.TailnetAddress, rec.Node.Address))
}

// checkTailnet reports why new nodes could not be used through the tailnet, before a machine is paid for.
func (m *Manager) checkTailnet(ctx context.Context, rec store.CloudNodeRecord) error {
	c := m.o.Pool().Tailscale
	if c.ClientID == "" || rec.Node.Spec.BuildsImage {
		return nil
	}
	if m.o.Tailnet == nil {
		return errors.New("cloud_pool.tailscale is set, but this daemon cannot use it")
	}
	if m.o.OnTailnet != nil && !m.o.OnTailnet() {
		return errors.New("cloud_pool.tailscale is set, but Tailscale does not run on this computer; start it, as the daemon reaches the nodes through it")
	}
	if err := m.o.Tailnet.Remove(ctx, c, tokenName(rec.Node.ID)); err != nil {
		return fmt.Errorf("cloud_pool.tailscale does not work: %w", err)
	}
	return nil
}

// join makes a machine that booted a device of the tailnet. Its public address is used for this alone. There is no way back to that address when it fails, since builds must not go over it.
func (m *Manager) join(ctx context.Context, n *node) error {
	rec := m.record(n)
	c := m.o.Pool().Tailscale
	if c.ClientID == "" || rec.Node.Spec.BuildsImage || rec.Node.TailnetAddress != "" {
		return nil
	}
	if err := m.checkTailnet(ctx, rec); err != nil {
		return err
	}
	m.detail(n, "Joining the tailnet")
	public, err := m.target(rec)
	if err != nil {
		return err
	}
	if err := m.change(n, func(rec *store.CloudNodeRecord) { rec.OnTailnet = true }); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, joinTimeout)
	defer cancel()
	name := tokenName(rec.Node.ID)
	key, err := m.o.Tailnet.Key(ctx, c, name)
	if err != nil {
		return fmt.Errorf("Tailscale gave no key: %w", err)
	}
	// Over SSH and not in the user data, which programs on the machine can read at any time.
	out, err := m.o.Run(ctx, public, fileScript(key, "bash -c '"+joinScript+`' join "$f" `+name))
	if err != nil {
		return errors.New(strings.ReplaceAll(err.Error(), key, "[key]"))
	}
	lines := strings.Fields(out)
	if len(lines) == 0 {
		return errors.New("the node has no address in the tailnet")
	}
	ip, err := netip.ParseAddr(lines[len(lines)-1])
	if err != nil || !tsaddr.IsTailscaleIP(ip) {
		return fmt.Errorf("%q is no address in a tailnet", lines[len(lines)-1])
	}
	if err := writeKnownHosts(m.dir(rec.Node.ID), rec.Node.Address, ip.String()); err != nil {
		return err
	}
	rec.Node.TailnetAddress = ip.String()
	private, err := m.target(rec)
	if err != nil {
		return err
	}
	if err := m.reach(ctx, private); err != nil {
		return fmt.Errorf("the node joined the tailnet as %s, but does not answer there; the access rules have to let this computer reach port 22 of %s: %w", ip, c.Tag, err)
	}
	m.o.Logger.Info("cloud node joined the tailnet", "node", rec.Node.ID, "address", ip.String())
	return m.change(n, func(rec *store.CloudNodeRecord) { rec.Node.TailnetAddress = ip.String() })
}

// reach waits until a node answers at target.
func (m *Manager) reach(ctx context.Context, target sshtunnel.Target) error {
	ctx, cancel := context.WithTimeout(ctx, reachTimeout)
	defer cancel()
	for {
		_, _, err := m.look(ctx, target, "true\n", reachLook)
		if err == nil || sleep(ctx, m.o.PollInterval) != nil {
			return err
		}
	}
}

// leaveTailnet removes the device of a node that is to be destroyed. Without it the device would stay listed as offline until Tailscale removes it, as it does with every ephemeral one.
func (m *Manager) leaveTailnet(n *node) error {
	rec := m.record(n)
	if !rec.OnTailnet {
		return nil
	}
	if c := m.o.Pool().Tailscale; c.ClientID == "" || m.o.Tailnet == nil {
		m.o.Logger.Warn("cloud_pool.tailscale is gone, so Tailscale removes the device of a cloud node by itself", "node", rec.Node.ID)
	} else {
		ctx, cancel := context.WithTimeout(m.ctx, callTimeout)
		defer cancel()
		if err := m.o.Tailnet.Remove(ctx, c, tokenName(rec.Node.ID)); err != nil {
			return fmt.Errorf("the device %s could not be removed from the tailnet: %w", tokenName(rec.Node.ID), err)
		}
		m.o.Logger.Info("cloud node left the tailnet", "node", rec.Node.ID)
	}
	return m.save(n, func(rec *store.CloudNodeRecord) error {
		rec.OnTailnet = false
		return nil
	})
}
