//go:build !js

package nodecreds

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/fleet/cloud"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// quotaWorld is a world whose account says what tokens have left.
type quotaWorld struct {
	*world
	left     map[string]float64
	err      error
	events   []string
	restored []string
	// lifted are the tokens whose limit was taken off, and exhausted those that also had to be enabled.
	lifted, exhausted []string
	liftErr           error
	// used is what the node was told last.
	used float64
}

func (w *quotaWorld) Quota(_ context.Context, names []string) (map[string]cloud.TokenQuota, error) {
	if w.err != nil {
		return nil, w.err
	}
	out := map[string]cloud.TokenQuota{}
	for _, name := range names {
		if w.tokens[name] == protocol.UnlimitedEveryAPIQuotaUSD {
			out[name] = cloud.TokenQuota{Unlimited: true}
		} else if left, ok := w.left[name]; ok {
			out[name] = cloud.TokenQuota{LeftUSD: left}
		} else if limit, ok := w.tokens[name]; ok {
			out[name] = cloud.TokenQuota{LeftUSD: limit}
		}
	}
	return out, nil
}

func (w *quotaWorld) Key(_ context.Context, name string) (cloud.Token, error) {
	if _, ok := w.tokens[name]; !ok {
		return cloud.Token{}, errors.New("no such token")
	}
	return cloud.Token{Key: "sk-everyapi-" + name, Gateway: "https://gateway.example"}, nil
}

func (w *quotaWorld) Unlimit(_ context.Context, name string, usedUp bool) error {
	if w.liftErr != nil {
		return w.liftErr
	}
	w.tokens[name] = protocol.UnlimitedEveryAPIQuotaUSD
	w.lifted = append(w.lifted, name)
	if usedUp {
		w.exhausted = append(w.exhausted, name)
	}
	return nil
}

func newQuotaWorld(t *testing.T) *quotaWorld {
	w := &quotaWorld{world: newWorld(t), left: map[string]float64{}}
	w.m.o.Quotas = w
	w.m.o.OnQuota = func(c protocol.NodeCredential) { w.events = append(w.events, c.Node+" "+string(c.Quota)) }
	w.m.o.RestoreCloud = func(_ context.Context, node string) error {
		w.restored = append(w.restored, node)
		return w.err
	}
	w.node.o.QuotaUsed = func(limit float64) { w.used = limit }
	return w
}

// refused is what the everyapi CLI leaves of its sign-in when the gateway refuses the key.
func (w *quotaWorld) refused() {
	if err := os.WriteFile(w.node.o.EveryAPIFile, []byte(`{"api_base":"https://gateway.example"}`), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *quotaWorld) issued() (n int) {
	for _, c := range w.rows {
		if c.Kind == protocol.NodeCredentialEveryAPI {
			n++
		}
	}
	return n
}

func TestANodeWithoutQuotaGetsNoWorkAndNoOtherToken(t *testing.T) {
	w := newQuotaWorld(t)
	w.round()
	w.round()
	key, host := w.key(), w.hosts[0]
	name := strings.TrimPrefix(key, "sk-everyapi-")
	if len(w.events) != 0 || !w.m.TakesWork(host) {
		t.Fatalf("with all of its quota: %v", w.events)
	}
	for _, step := range []struct {
		left  float64
		works bool
		event string
	}{{13, true, ""}, {12.5, true, "low"}, {9, true, ""}, {5, false, "nearly_used"}, {1, false, ""}, {-0.08, false, "used_up"}, {-0.08, false, ""}} {
		w.left[name], w.events = step.left, nil
		w.round()
		var want []string
		if step.event != "" {
			want = []string{"kaji-n1 " + step.event}
		}
		if !slices.Equal(w.events, want) || w.m.TakesWork(host) != step.works {
			t.Errorf("%v USD left: events %v, takes work %v", step.left, w.events, w.m.TakesWork(host))
		}
	}
	if w.used != 50 {
		t.Errorf("the node was told %v", w.used)
	}

	// The key is gone from the node. A new token would have a new quota.
	w.refused()
	w.round()
	w.round()
	list, _ := w.m.List()
	if w.issued() != 1 || w.key() != "" || len(list.Nodes[0].Missing) != 1 || !strings.Contains(list.Nodes[0].Missing[0], "used up") {
		t.Fatalf("issued %d, key %q, missing %v", w.issued(), w.key(), list.Nodes[0].Missing)
	}

	// After a restart nothing is reported again, and the node stays off before the account answers.
	w.err, w.events = errors.New("no network"), nil
	w.m.off, w.m.told = nil, map[string]bool{}
	w.round()
	if len(w.events) != 0 || w.m.TakesWork(host) {
		t.Errorf("after a restart: %v, takes work %v", w.events, w.m.TakesWork(host))
	}

	// The user raised it. The same token goes on, and it is the only one.
	w.err, w.left[name] = nil, 40
	w.round()
	w.round()
	if w.key() != key || w.issued() != 1 || !w.m.TakesWork(host) || w.used != 0 || len(w.events) != 0 {
		t.Fatalf("after a raise: key %q, issued %d, takes work %v, told %v, events %v", w.key(), w.issued(), w.m.TakesWork(host), w.used, w.events)
	}
}

func TestALostKeyIsNotReplacedWhileTheAccountIsSilent(t *testing.T) {
	w := newQuotaWorld(t)
	w.round()
	key := w.key()
	w.refused()
	w.err = errors.New("no network")
	w.round()
	if w.issued() != 1 || w.key() != "" {
		t.Fatalf("issued %d, key %q", w.issued(), w.key())
	}
	w.err = nil
	w.round()
	if w.issued() != 1 || w.key() != key {
		t.Fatalf("issued %d, key %q, want %q", w.issued(), w.key(), key)
	}
	// Somebody revoked it in the account, so there is none to give back.
	delete(w.tokens, strings.TrimPrefix(key, "sk-everyapi-"))
	w.refused()
	w.round()
	if w.issued() != 2 || w.key() == "" || w.key() == key {
		t.Fatalf("issued %d, key %q", w.issued(), w.key())
	}
}

// The token of a cloud node is watched also while other computers get none, and its key comes back over SSH before it takes work.
func TestTheQuotaOfACloudNodeIsWatched(t *testing.T) {
	w := newQuotaWorld(t)
	w.settings.Enabled = false
	w.clouds = []string{"cloud-1"}
	w.hosts = []protocol.ConnectedHost{{ID: "cloud-1", ServerID: "kaji-c1", Name: "builder", URL: "ssh://me@builder", Status: "online"}}
	now := time.Now()
	w.rows = []protocol.NodeCredential{{ID: "a", Node: "cloud-1", Kind: protocol.NodeCredentialEveryAPI, Name: "kaji-node-1", LimitUSD: 50, IssuedAt: now, InstalledAt: &now, ExpiresAt: now.Add(time.Hour)}}
	w.tokens["kaji-node-1"] = 50
	w.left["kaji-node-1"] = 0
	w.round()
	if !slices.Equal(w.events, []string{"cloud-1 used_up"}) || w.m.TakesWork(w.hosts[0]) || w.used != 50 {
		t.Fatalf("events %v, takes work %v, told %v", w.events, w.m.TakesWork(w.hosts[0]), w.used)
	}
	restore := w.m.o.RestoreCloud
	w.m.o.RestoreCloud = func(context.Context, string) error { return errors.New("no route to host") }
	w.left["kaji-node-1"] = 30
	w.round()
	if w.m.TakesWork(w.hosts[0]) {
		t.Error("it takes work without its key")
	}
	w.m.o.RestoreCloud = restore
	w.round()
	if !slices.Equal(w.restored, []string{"cloud-1"}) || !w.m.TakesWork(w.hosts[0]) || w.used != 0 {
		t.Errorf("restored %v, takes work %v, told %v", w.restored, w.m.TakesWork(w.hosts[0]), w.used)
	}
}

// A host whose token was issued with a limit goes on with the same key once the settings have none.
func TestALimitThatTheSettingsNoLongerHaveIsTakenOff(t *testing.T) {
	w := newQuotaWorld(t)
	w.round()
	key, host := w.key(), w.hosts[0]
	name := strings.TrimPrefix(key, "sk-everyapi-")
	w.left[name] = 0
	w.round()
	w.refused()
	if len(w.lifted) != 0 || w.m.TakesWork(host) {
		t.Fatalf("a limit in the settings was taken off: %v", w.lifted)
	}

	w.settings.QuotaUSD, w.liftErr = protocol.UnlimitedEveryAPIQuotaUSD, errors.New("no network")
	w.round()
	if w.m.TakesWork(host) || w.issued() != 1 {
		t.Fatalf("while the account does not answer: takes work %v, issued %d", w.m.TakesWork(host), w.issued())
	}

	w.liftErr = nil
	w.round()
	w.round()
	list, _ := w.m.List()
	i := slices.IndexFunc(list.Credentials, func(c protocol.NodeCredential) bool { return c.Kind == protocol.NodeCredentialEveryAPI })
	if c := list.Credentials[i]; c.LimitUSD != protocol.UnlimitedEveryAPIQuotaUSD || c.LeftUSD != nil || c.Quota != "" {
		t.Errorf("the record says %+v", c)
	}
	if !slices.Equal(w.lifted, []string{name}) || !slices.Equal(w.exhausted, []string{name}) || w.key() != key || w.issued() != 1 || !w.m.TakesWork(host) || w.used != 0 {
		t.Errorf("lifted %v, enabled %v, key %q, issued %d, takes work %v, told %v", w.lifted, w.exhausted, w.key(), w.issued(), w.m.TakesWork(host), w.used)
	}
}

func TestTheLimitOfACloudNodeIsTakenOff(t *testing.T) {
	w := newQuotaWorld(t)
	w.settings.Enabled = false
	w.clouds = []string{"cloud-1"}
	w.hosts = []protocol.ConnectedHost{{ID: "cloud-1", ServerID: "kaji-c1", Name: "builder", URL: "ssh://me@builder", Status: "online"}}
	now := time.Now()
	w.rows = []protocol.NodeCredential{{ID: "a", Node: "cloud-1", Kind: protocol.NodeCredentialEveryAPI, Name: "kaji-node-1", LimitUSD: 50, Quota: protocol.NodeQuotaUsed, IssuedAt: now, InstalledAt: &now, ExpiresAt: now.Add(time.Hour)}}
	w.tokens["kaji-node-1"], w.left["kaji-node-1"] = 50, -0.08
	limit := 50.0
	w.m.o.CloudLimit = func(string) (float64, bool) { return limit, true }
	w.round()
	if len(w.lifted) != 0 || w.m.TakesWork(w.hosts[0]) {
		t.Fatalf("a limit in the settings was taken off: %v", w.lifted)
	}
	limit = protocol.UnlimitedEveryAPIQuotaUSD
	w.round()
	w.round()
	if !slices.Equal(w.lifted, []string{"kaji-node-1"}) || !slices.Equal(w.restored, []string{"cloud-1"}) || !w.m.TakesWork(w.hosts[0]) || w.rows[0].LimitUSD != protocol.UnlimitedEveryAPIQuotaUSD {
		t.Errorf("lifted %v, restored %v, takes work %v, record %+v", w.lifted, w.restored, w.m.TakesWork(w.hosts[0]), w.rows[0])
	}
}

// While another computer looks after the hosts, the settings here do not count for them.
func TestAPausedIssuerTakesNoLimitOff(t *testing.T) {
	w := newQuotaWorld(t)
	w.round()
	w.settings.QuotaUSD = protocol.UnlimitedEveryAPIQuotaUSD
	w.m.o.Paused = func() bool { return true }
	w.round()
	if len(w.lifted) != 0 {
		t.Errorf("lifted %v", w.lifted)
	}
}
