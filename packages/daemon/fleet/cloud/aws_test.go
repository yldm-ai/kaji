//go:build !js

package cloud

import (
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

const (
	rightAccount = "111111111111"
	wrongAccount = "222222222222"
)

// TestOnlyTheConfiguredAccount: a key of another account is neither stored nor used to create a machine, and what exists can still be destroyed.
func TestOnlyTheConfiguredAccount(t *testing.T) {
	require := func(id string) map[string]protocol.CloudProviderConfig {
		return map[string]protocol.CloudProviderConfig{"aws": {AccountID: id}}
	}
	refused := func(t *testing.T, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), wrongAccount) || !strings.Contains(err.Error(), "cloud.aws.account_id is "+rightAccount) {
			t.Fatalf("the wrong account: %v", err)
		}
	}
	t.Run("login", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			w.set(func() { w.config = require(rightAccount) })
			if err := m.Login(t.Context(), login(rightAccount)); err != nil {
				t.Fatal(err)
			}
			refused(t, m.Login(t.Context(), login(wrongAccount)))
			if _, err := buy(t, m, atAWS); err != nil {
				t.Fatalf("the refused key replaced the stored one: %v", err)
			}
		})
	})
	t.Run("quote", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			if err := m.Login(t.Context(), login(wrongAccount)); err != nil {
				t.Fatal(err)
			}
			w.set(func() { w.config = require(rightAccount) })
			_, err := buy(t, m, atAWS)
			refused(t, err)
		})
	})
	t.Run("create", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			if err := m.Login(t.Context(), login(wrongAccount)); err != nil {
				t.Fatal(err)
			}
			q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: atAWS})
			if err != nil {
				t.Fatal(err)
			}
			w.set(func() { w.config = require(rightAccount) })
			if _, err := m.Approve(protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: q.Price.Hourly, Currency: q.Price.Currency}); err != nil {
				t.Fatal(err)
			}
			pass(time.Minute)
			if n := onlyNode(t, m, protocol.CloudNodeFailed); w.creates != 0 || !strings.Contains(n.Error, "cloud.aws.account_id") {
				t.Fatalf("%d machines at the wrong account: %+v", w.creates, n)
			}
		})
	})
	t.Run("destroy", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			if err := m.Login(t.Context(), login(wrongAccount)); err != nil {
				t.Fatal(err)
			}
			n, err := buy(t, m, atAWS)
			if err != nil {
				t.Fatal(err)
			}
			pass(time.Minute)
			w.set(func() { w.config = require(rightAccount) })
			if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Force: true}); err != nil {
				t.Fatal(err)
			}
			pass(time.Hour)
			if len(w.machines) != 0 {
				t.Fatalf("machines left: %v", w.machines)
			}
		})
	})
}

// TestPoolTellsOfTheWrongAccount: waiting work gets no machine with a key of another account, and somebody hears of it once, not at every attempt.
func TestPoolTellsOfTheWrongAccount(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		if err := m.Login(t.Context(), login(wrongAccount)); err != nil {
			t.Fatal(err)
		}
		w.set(func() { w.config = map[string]protocol.CloudProviderConfig{"aws": {AccountID: rightAccount}} })
		ask := func() {
			for range 3 {
				m.Grow(Want{Key: "a", Repo: testRepo})
				pass(growBackoff + time.Second)
			}
		}
		told := func(want int) {
			t.Helper()
			defer w.lock()()
			if w.creates != 0 || len(w.refusals) != want {
				t.Fatalf("%d machines at the wrong account, told %q, want %d", w.creates, w.refusals, want)
			}
			for _, r := range w.refusals {
				if !strings.HasPrefix(r, "aws: ") || !strings.Contains(r, wrongAccount) || !strings.Contains(r, rightAccount) {
					t.Fatalf("told %q", r)
				}
			}
		}
		ask()
		told(1)

		// The right key ends it, and a wrong one after it is news again.
		if err := m.Login(t.Context(), login(rightAccount)); err != nil {
			t.Fatal(err)
		}
		w.set(func() { w.config = nil })
		if err := m.Login(t.Context(), login(wrongAccount)); err != nil {
			t.Fatal(err)
		}
		w.set(func() { w.config = map[string]protocol.CloudProviderConfig{"aws": {AccountID: rightAccount}} })
		ask()
		told(2)
	})
}

func TestAWSTellsItsAccount(t *testing.T) {
	fake := &fakeCloud{t: t}
	fake.handle = func(action string, r *http.Request, body string) (int, string) {
		if action != "GetCallerIdentity" || !strings.HasPrefix(r.URL.Host, "sts.") {
			return fake.unexpected(action, body)
		}
		return 200, `<GetCallerIdentityResponse><GetCallerIdentityResult><Account>` + rightAccount + `</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`
	}
	p, err := newAWS(map[string]string{"accessKeyId": "AKIATEST", "secretAccessKey": "secret"}, &http.Client{Transport: fake})
	if err != nil {
		t.Fatal(err)
	}
	if id, err := p.(Identifier).AccountID(t.Context()); err != nil || id != rightAccount {
		t.Fatalf("account = %q, %v", id, err)
	}
}

// TestAWSPolicyAllowsWhatThePoolCreates: a type that the pool turns to and the policy leaves out is refused by AWS, for everybody who uses the policy.
func TestAWSPolicyAllowsWhatThePoolCreates(t *testing.T) {
	b, err := os.ReadFile("aws-nodes.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var template struct {
		Parameters struct {
			InstanceTypes struct {
				Default string `yaml:"Default"`
			} `yaml:"InstanceTypes"`
		} `yaml:"Parameters"`
	}
	if err := yaml.Unmarshal(b, &template); err != nil {
		t.Fatal(err)
	}
	pool, _, err := protocol.CloudPoolConfig{}.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for name := range pool.Types {
		if strings.Contains(name, ".") {
			want = append(want, name)
		}
	}
	got := strings.Split(template.Parameters.InstanceTypes.Default, ",")
	slices.Sort(want)
	slices.Sort(got)
	if len(want) == 0 || !slices.Equal(got, want) {
		t.Fatalf("the policy allows %v, the pool creates %v", got, want)
	}
}
