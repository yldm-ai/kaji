//go:build !js

package nodecreds

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/fleet/cloud"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// quotaInterval is how often the issuer asks what the nodes' tokens have left, and quotaLowInterval how often once one has little.
	quotaInterval    = 5 * time.Minute
	quotaLowInterval = time.Minute
	quotaTimeout     = time.Minute
)

// Quotas reads what the account says about the tokens of nodes, and takes off a limit that the settings no longer have. It never raises one that they do have: that is the user's money. cloud.EveryAPI does it.
type Quotas interface {
	// Quota returns what the tokens with these names have left. One that the account does not have is missing from the answer. With an error the answer holds what could be read.
	Quota(ctx context.Context, names []string) (map[string]cloud.TokenQuota, error)
	// Key returns the key of a token that exists.
	Key(ctx context.Context, name string) (cloud.Token, error)
	// Unlimit takes the limit off a token that exists; usedUp is whether it has nothing left.
	Unlimit(ctx context.Context, name string, usedUp bool) error
}

// watchQuotas looks at the tokens of all nodes when that is due, beside the round, since the account may answer slowly.
func (m *Manager) watchQuotas(hosts []protocol.ConnectedHost) {
	if m.o.Quotas == nil {
		return
	}
	m.mu.Lock()
	due := !m.closed && !m.looking && !time.Now().Before(m.nextQuota)
	m.looking = m.looking || due
	m.mu.Unlock()
	if !due {
		return
	}
	list, err := m.metered()
	if err != nil {
		m.o.Logger.Warn("read the credentials of nodes", "error", err)
	} else {
		// What was found before a restart counts until the account answers.
		m.keepOff(list)
	}
	if err != nil || len(list) == 0 {
		m.mu.Lock()
		m.looking = false
		m.mu.Unlock()
		return
	}
	m.wg.Go(func() {
		low, err := m.lookAtQuotas(hosts, list)
		if err != nil && m.ctx.Err() == nil {
			m.o.Logger.Warn("read what the EveryAPI tokens of nodes have left", "error", err)
		}
		m.mu.Lock()
		m.looking, m.nextQuota = false, time.Now().Add(quotaInterval)
		if low {
			m.nextQuota = time.Now().Add(quotaLowInterval)
		}
		m.mu.Unlock()
	})
}

// metered returns the tokens that nodes work with now. Those without a limit are among them, since somebody can set one in the account.
func (m *Manager) metered() ([]protocol.NodeCredential, error) {
	list, err := m.live("")
	return slices.DeleteFunc(list, func(c protocol.NodeCredential) bool {
		return c.Kind != protocol.NodeCredentialEveryAPI || c.Replaced || c.InstalledAt == nil || c.LimitUSD == 0
	}), err
}

// lookAtQuotas compares the tokens in list with the account and acts on what changed. low is whether one has little left.
func (m *Manager) lookAtQuotas(hosts []protocol.ConnectedHost, list []protocol.NodeCredential) (low bool, err error) {
	names := make([]string, len(list))
	for i, c := range list {
		names[i] = c.Name
		low = low || c.Quota != ""
	}
	ctx, cancel := context.WithTimeout(m.ctx, quotaTimeout)
	quotas, err := m.o.Quotas.Quota(ctx, names)
	cancel()
	low = low && err != nil
	for i, c := range list {
		q, ok := quotas[c.Name]
		if !ok {
			continue
		}
		if m.unlimited(c) {
			var e error
			if !q.Unlimited {
				e = m.unlimit(c.Name, q.LeftUSD <= 0)
			}
			if e != nil {
				err = errors.Join(err, fmt.Errorf("take the limit off %s: %w", c.Name, e))
			} else {
				q, c.LimitUSD = cloud.TokenQuota{Unlimited: true}, protocol.UnlimitedEveryAPIQuotaUSD
			}
		}
		next := q.State(c.LimitUSD)
		if c.Quota == protocol.NodeQuotaUsed && next != protocol.NodeQuotaUsed {
			if e := m.goesOn(hosts, c); e != nil {
				// It gets no work before it can do any.
				err, next = errors.Join(err, e), protocol.NodeQuotaUsed
			}
		}
		saved, e := m.saveQuota(c, q, next)
		if e != nil {
			err = errors.Join(err, e)
			continue
		}
		list[i] = saved
		low = low || next != ""
		if protocol.NodeQuotaWorse(c.Quota, next) && m.o.OnQuota != nil {
			m.o.OnQuota(saved)
		}
	}
	m.keepOff(list)
	m.tellNodes(hosts, list)
	return low, err
}

// unlimited reports whether the token c has a limit that the settings no longer have.
func (m *Manager) unlimited(c protocol.NodeCredential) bool {
	if c.LimitUSD <= 0 {
		return false
	}
	if strings.HasPrefix(c.Node, cloudPrefix) {
		if m.o.CloudLimit == nil {
			return false
		}
		limit, ok := m.o.CloudLimit(c.Node)
		return ok && limit == protocol.UnlimitedEveryAPIQuotaUSD
	}
	// While another computer looks after the hosts, its settings count.
	s := m.o.Settings()
	return s.Enabled && s.QuotaUSD == protocol.UnlimitedEveryAPIQuotaUSD && (m.o.Paused == nil || !m.o.Paused())
}

func (m *Manager) unlimit(name string, usedUp bool) error {
	ctx, cancel := context.WithTimeout(m.ctx, quotaTimeout)
	defer cancel()
	return m.o.Quotas.Unlimit(ctx, name, usedUp)
}

// goesOn gives a node its key back after its quota was raised or its limit taken off. The everyapi CLI deletes a key that the gateway refuses, and the gateway refuses one without quota.
func (m *Manager) goesOn(hosts []protocol.ConnectedHost, c protocol.NodeCredential) error {
	if strings.HasPrefix(c.Node, cloudPrefix) {
		if m.o.RestoreCloud == nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(m.ctx, issueTimeout)
		defer cancel()
		return m.o.RestoreCloud(ctx, c.Node)
	}
	i := slices.IndexFunc(hosts, func(h protocol.ConnectedHost) bool { return nodeKey(h) == c.Node })
	if i < 0 || hosts[i].Status != "online" || hosts[i].Disabled || !m.o.Hosts.Supports(hosts[i].ID) || !Private(hosts[i].URL) {
		return errors.New("a node whose quota was raised cannot be reached")
	}
	n := m.node(c.Node)
	n.busy.Lock()
	defer n.busy.Unlock()
	ctx, cancel := context.WithTimeout(m.ctx, nodeTimeout)
	defer cancel()
	var have protocol.NodePrepareResponse
	if err := m.o.Hosts.Call(ctx, hosts[i].ID, protocol.MsgNodeCredentialsPrepareReq, protocol.NodePrepareRequest{Issuer: m.o.Self, EveryAPI: true}, &have); err != nil {
		return err
	}
	if have.HasEveryAPI || have.OwnEveryAPI {
		return nil
	}
	t, err := m.o.Quotas.Key(ctx, c.Name)
	if err != nil {
		return err
	}
	install := protocol.NodeInstallRequest{Issuer: m.o.Self, EveryAPI: &protocol.NodeEveryAPIKey{Gateway: t.Gateway, Key: t.Key}}
	if err := m.o.Hosts.Call(ctx, hosts[i].ID, protocol.MsgNodeCredentialsInstallReq, install, nil); err != nil {
		return errors.New(strings.ReplaceAll(err.Error(), t.Key, "[secret]"))
	}
	return nil
}

// saveQuota writes what was found into the record as it is now, because the credential may have been replaced or revoked meanwhile.
func (m *Manager) saveQuota(c protocol.NodeCredential, q cloud.TokenQuota, state protocol.NodeQuotaState) (protocol.NodeCredential, error) {
	n := m.node(c.Node)
	n.busy.Lock()
	defer n.busy.Unlock()
	m.ledger.Lock()
	defer m.ledger.Unlock()
	list, err := m.live(c.Node)
	if err != nil {
		return c, err
	}
	i := slices.IndexFunc(list, func(o protocol.NodeCredential) bool { return o.ID == c.ID })
	if i < 0 {
		return c, nil
	}
	now := list[i]
	var left *float64
	if !q.Unlimited {
		left = &q.LeftUSD
	}
	if now.LimitUSD == c.LimitUSD && now.Quota == state && (left == nil) == (now.LeftUSD == nil) && (left == nil || *left == *now.LeftUSD) {
		return now, nil
	}
	now.LimitUSD, now.LeftUSD, now.Quota = c.LimitUSD, left, state
	return now, m.o.Store.SaveNodeCredential(now)
}

// keepOff remembers which nodes have too little left for new work.
func (m *Manager) keepOff(list []protocol.NodeCredential) {
	off := map[string]bool{}
	for _, c := range list {
		if c.Quota == protocol.NodeQuotaNearlyUsed || c.Quota == protocol.NodeQuotaUsed {
			off[c.Node] = true
		}
	}
	m.mu.Lock()
	m.off = off
	m.mu.Unlock()
}

// TakesWork reports whether a host has enough of its quota left for placement to choose it.
func (m *Manager) TakesWork(h protocol.ConnectedHost) bool {
	if m == nil {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.off[nodeKey(h)]
}

// tellNodes tells the nodes that are connected whether their quota is used up, once, so that their sessions can say it.
func (m *Manager) tellNodes(hosts []protocol.ConnectedHost, list []protocol.NodeCredential) {
	for _, c := range list {
		i := slices.IndexFunc(hosts, func(h protocol.ConnectedHost) bool {
			return nodeKey(h) == c.Node && h.Status == "online" && !h.Disabled
		})
		used := c.Quota == protocol.NodeQuotaUsed
		m.mu.Lock()
		told, known := m.told[c.Node]
		m.mu.Unlock()
		if i < 0 || known && told == used || !m.o.Hosts.Supports(hosts[i].ID) {
			continue
		}
		ctx, cancel := context.WithTimeout(m.ctx, clearTimeout)
		err := m.o.Hosts.Call(ctx, hosts[i].ID, protocol.MsgNodeCredentialsQuotaReq, protocol.NodeQuotaRequest{Issuer: m.o.Self, UsedUp: used, LimitUSD: c.LimitUSD}, nil)
		cancel()
		if err != nil {
			m.o.Logger.Debug("a node does not know the state of its quota", "node", c.Node, "error", err)
			continue
		}
		m.mu.Lock()
		m.told[c.Node] = used
		m.mu.Unlock()
	}
}

// lost decides what a node gets whose token is there but whose key is gone: the same key. A new token would come with a new quota. restore is nil when the account has no such token any more.
func (m *Manager) lost(ctx context.Context, c protocol.NodeCredential) (restore *cloud.Token, err error) {
	ctx, cancel := context.WithTimeout(ctx, quotaTimeout)
	defer cancel()
	quotas, err := m.o.Quotas.Quota(ctx, []string{c.Name})
	if err != nil {
		return nil, err
	}
	q, ok := quotas[c.Name]
	if !ok {
		return nil, nil
	}
	if q.State(c.LimitUSD) == protocol.NodeQuotaUsed {
		return nil, errors.New("the quota of its token is used up: raise it in the EveryAPI account")
	}
	t, err := m.o.Quotas.Key(ctx, c.Name)
	return &t, err
}

// Quota takes note of whether the token of this computer is used up.
func (n *Node) Quota(req protocol.NodeQuotaRequest) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	h, err := n.load()
	if err == nil {
		err = n.refuse(h, req.Issuer)
	}
	if err != nil {
		return err
	}
	used := 0.0
	if req.UsedUp {
		used = req.LimitUSD
	}
	if h.QuotaUsedUSD != used {
		h.QuotaUsedUSD = used
		if err := n.save(h); err != nil {
			return err
		}
	}
	n.quotaChanged(h)
	return nil
}

func (n *Node) quotaChanged(h held) {
	if n.o.QuotaUsed != nil {
		n.o.QuotaUsed(h.QuotaUsedUSD)
	}
}
