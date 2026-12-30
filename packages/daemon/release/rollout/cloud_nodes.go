//go:build !js && !ios && !android

package rollout

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

const (
	cloudPrefix = "cloud-"
	// cloudTimeout is how long a rollout waits for the control computer to name its cloud nodes.
	cloudTimeout = time.Minute
	// CloudNodesCommand is the hidden command of `kaji rollout` that prints CloudNodes.
	CloudNodesCommand = "cloud-nodes"
)

// CloudNode is a cloud node with what it takes to sign in to it.
type CloudNode struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	URL        string `json:"url"`
	Identity   []byte `json:"identity"`
	KnownHosts []byte `json:"knownHosts"`
}

// ExportCloudNodes returns the cloud nodes among hosts with their keys. A node whose keys are not here, such as one that is just being removed, is left out.
func ExportCloudNodes(hosts []protocol.ConnectedHost) []CloudNode {
	nodes := []CloudNode{}
	for _, h := range hosts {
		t, err := sshtunnel.ParseURI(h.URL)
		if !strings.HasPrefix(h.ID, cloudPrefix) || h.Disabled || err != nil || t.IdentityFile == "" {
			continue
		}
		n := CloudNode{ID: h.ID, Name: h.Name, URL: h.URL}
		if n.Identity, err = os.ReadFile(t.IdentityFile); err != nil {
			continue
		}
		if n.KnownHosts, err = os.ReadFile(t.KnownHostsFile); err != nil {
			continue
		}
		nodes = append(nodes, n)
	}
	return nodes
}

// CloudNodes gets the cloud nodes from the control computer. Only the daemon that pays for a node knows it and has its keys, so a watch on another computer would otherwise miss the nodes, and wait for those that are gone.
type CloudNodes struct {
	// Dir is where the keys and the last answer are kept, for when the control computer is off.
	Dir string
	Log func(format string, args ...any)
	// mu keeps the build beside a rollout and the rollout apart.
	mu sync.Mutex
	// ask is sshtunnel.RunKaji but for tests.
	ask func(ctx context.Context, t sshtunnel.Target, args ...string) ([]byte, error)
}

// Merge returns hosts, those of the daemon self, with the cloud nodes of the control computer in place of its own. It returns them as they are when self is that computer or no SSH host is.
func (c *CloudNodes) Merge(ctx context.Context, hosts []protocol.ConnectedHost, self, control string) []protocol.ConnectedHost {
	i := slices.IndexFunc(hosts, func(h protocol.ConnectedHost) bool {
		return h.ServerID == control && !h.Disabled && strings.HasPrefix(h.URL, "ssh://")
	})
	if control == "" || control == self || i < 0 {
		return hosts
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	path := filepath.Join(c.Dir, "cloud-nodes.json")
	nodes, err := c.fetch(ctx, hosts[i])
	if err == nil {
		err = devrelease.WriteJSON(path, nodes)
	} else {
		data, readErr := os.ReadFile(path)
		if readErr != nil || jsonv2.Unmarshal(data, &nodes, rolloutJSONUnmarshalOpts) != nil {
			c.Log("the cloud nodes of %s are not known: %v", hosts[i].Name, err)
			return hosts
		}
		c.Log("the cloud nodes are the last known ones, because %s did not name them: %v", hosts[i].Name, err)
		err = nil
	}
	merged := slices.DeleteFunc(slices.Clone(hosts), func(h protocol.ConnectedHost) bool { return strings.HasPrefix(h.ID, cloudPrefix) })
	for _, n := range nodes {
		h, keyErr := c.keep(n)
		if keyErr != nil {
			err = errors.Join(err, keyErr)
			continue
		}
		merged = append(merged, h)
	}
	if err != nil {
		c.Log("keep the cloud nodes of %s: %v", hosts[i].Name, err)
	}
	c.prune(nodes)
	return merged
}

func (c *CloudNodes) fetch(ctx context.Context, control protocol.ConnectedHost) ([]CloudNode, error) {
	t, err := sshtunnel.ParseURI(control.URL)
	if err != nil {
		return nil, err
	}
	ask := c.ask
	if ask == nil {
		ask = sshtunnel.RunKaji
	}
	ctx, cancel := context.WithTimeout(ctx, cloudTimeout)
	defer cancel()
	out, err := ask(ctx, t, "rollout", CloudNodesCommand)
	if err != nil {
		return nil, err
	}
	var nodes []CloudNode
	if err := jsonv2.Unmarshal(out, &nodes, rolloutJSONUnmarshalOpts); err != nil || nodes == nil {
		return nil, errors.New("its answer is no list of cloud nodes")
	}
	for _, n := range nodes {
		// The ID names a folder here.
		if name, ok := strings.CutPrefix(n.ID, cloudPrefix); !ok || name == "" || !filepath.IsLocal(n.ID) || filepath.Base(n.ID) != n.ID {
			return nil, fmt.Errorf("%q is not the ID of a cloud node", n.ID)
		}
	}
	return nodes, nil
}

func (c *CloudNodes) keys() string { return filepath.Join(c.Dir, "cloud-keys") }

// keep writes the keys of n and returns it as a host that uses them.
func (c *CloudNodes) keep(n CloudNode) (protocol.ConnectedHost, error) {
	h := protocol.ConnectedHost{ID: n.ID, Name: n.Name}
	t, err := sshtunnel.ParseURI(n.URL)
	if err != nil {
		return h, err
	}
	dir := filepath.Join(c.keys(), n.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return h, err
	}
	t.IdentityFile, t.KnownHostsFile = filepath.Join(dir, "id_ed25519"), filepath.Join(dir, "known_hosts")
	for path, data := range map[string][]byte{t.IdentityFile: n.Identity, t.KnownHostsFile: n.KnownHosts} {
		// An ssh that runs beside this may be reading it.
		if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
			continue
		}
		if err := config.WriteFileAtomic(path, data, 0o600); err != nil {
			return h, err
		}
	}
	h.URL = t.URI()
	return h, nil
}

// prune removes the keys of nodes that are gone.
func (c *CloudNodes) prune(nodes []CloudNode) {
	entries, _ := os.ReadDir(c.keys())
	for _, e := range entries {
		if !slices.ContainsFunc(nodes, func(n CloudNode) bool { return n.ID == e.Name() }) {
			_ = os.RemoveAll(filepath.Join(c.keys(), e.Name()))
		}
	}
}
