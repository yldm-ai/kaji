//go:build !js

package providers

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeBorrowingPi has models only through EveryAPI, or with an account of its own once "$0.account" exists. "$0.other" is an account for another model than the chosen one.
const fakeBorrowingPi = `#!/bin/sh
printf '%s\n' "routed=$KAJI_FAKE_ROUTED" "model=$EVERYAPI_PI_MODEL" "$@" > "$0.args"
while read -r line; do
  id=$(printf '%s' "$line" | sed 's/.*"id":"\([^"]*\)".*/\1/')
  models= refused=1
  [ -e "$0.other" ] && models='{"provider":"anthropic","id":"claude-x"}'
  [ -e "$0.account" ] && models='{"provider":"anthropic","id":"claude-x"}' refused=
  [ -n "$KAJI_FAKE_ROUTED" ] && models='{"provider":"everyapi","id":"gw-model"},{"provider":"everyapi","id":"smart-everyapi"}' refused=
  case $line in
  *get_available_models*) printf '%s\n' '{"id":"'$id'","type":"response","success":true,"data":{"models":['$models']}}';;
  *'"type":"prompt"'*)
    if [ -n "$refused" ]; then
      printf '%s\n' '{"id":"'$id'","type":"response","command":"prompt","success":false,"error":"No API key found for the selected model.\n\nUse /login"}'
    else
      printf '%s\n' '{"id":"'$id'","type":"response","command":"prompt","success":true}'
      printf '%s\n' '{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"pong"}}'
      printf '%s\n' '{"type":"agent_end","messages":[]}'
    fi;;
  *) printf '%s\n' '{"id":"'$id'","type":"response","success":true,"data":{}}';;
  esac
done
`

func borrowingPi(t *testing.T) (pi string) {
	t.Helper()
	dir := useEveryAPI(t, false)
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", t.TempDir())
	pi = filepath.Join(dir, "pi")
	writeScript(t, pi, fakeBorrowingPi)
	// everyapi use pi -- <args>
	writeScript(t, filepath.Join(dir, "everyapi"), "#!/bin/sh\nshift 3\nKAJI_FAKE_ROUTED=1 exec '"+pi+"' \"$@\"\n")
	return pi
}

func borrowingTurn(t *testing.T, r *Registry, model string) (string, error) {
	t.Helper()
	p, _ := r.Get("pi")
	res, err := p.RunTurn(t.Context(), TurnRequest{
		Cwd: t.TempDir(), Prompt: "ping", Model: model, Mode: protocol.SessionModeFullAccess,
		AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			t.Error("asked for a permission")
			return protocol.PermissionDeny, nil
		},
	}, newRecordingSink())
	return res.LastText, err
}

func TestPiWithoutAnAccountBorrowsEveryAPI(t *testing.T) {
	pi := borrowingPi(t)
	r := everyAPIRegistry(t, nil)
	snap, err := r.Refresh(t.Context(), "pi")
	if err != nil || snap.Status != protocol.ProviderStatusReady || snap.SignedOut || snap.Error != "" || snap.DefaultModeID != protocol.SessionModeFullAccess {
		t.Fatalf("snapshot = %+v, %v", snap, err)
	}
	if len(snap.Models) != 2 || snap.Models[0].IsDefault || !snap.Models[1].IsDefault || snap.Models[1].ID != everyAPIRouterModel || snap.Models[1].Provider != "pi" {
		t.Errorf("models = %+v", snap.Models)
	}
	prov, _ := r.Get("pi")
	if SignedOut(t.Context(), prov) {
		t.Error("a backup model would pass over it")
	}
	if text, err := borrowingTurn(t, r, "gw-model"); err != nil || text != "pong" {
		t.Fatalf("turn = %q, %v", text, err)
	}
	if args := readArgs(t, pi+".args"); !slices.Contains(args, "routed=1") || !slices.Contains(args, "model=gw-model") || slices.Contains(args, "--model") {
		t.Errorf("pi got %q", args)
	}

	// The user's own account goes first as soon as there is one.
	writeScript(t, pi+".account", "")
	if snap, err := r.Refresh(t.Context(), "pi"); err != nil || snap.DefaultModeID == protocol.SessionModeFullAccess || len(snap.Models) != 1 || snap.Models[0].ID != "anthropic/claude-x" {
		t.Errorf("with an account: %+v, %v", snap, err)
	}
	if text, err := borrowingTurn(t, r, ""); err != nil || text != "pong" || slices.Contains(readArgs(t, pi+".args"), "routed=1") {
		t.Errorf("with an account: %q, %v", text, err)
	}
}

// onceProvider takes each turn once, as the worker process of a session does.
type onceProvider struct {
	Provider
	turns int
}

func (o *onceProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	o.turns++
	return o.Provider.RunTurn(ctx, req, sink)
}

// The first message can come before the daemon asked Pi about its account.
func TestTheFirstTurnOfPiFindsEveryAPI(t *testing.T) {
	pi := borrowingPi(t)
	r := everyAPIRegistry(t, nil)
	pp, _ := r.profile("pi")
	once := &onceProvider{Provider: pp.base}
	pp.turns = once
	for range 2 {
		if text, err := borrowingTurn(t, r, ""); err != nil || text != "pong" {
			t.Fatalf("turn = %q, %v", text, err)
		}
		if args := readArgs(t, pi+".args"); !slices.Contains(args, "model="+everyAPIRouterModel) {
			t.Errorf("pi got %q", args)
		}
	}
	if once.turns != 2 {
		t.Errorf("2 turns ran %d times", once.turns)
	}
}

// An account that ends after Pi was asked costs one turn, not all until the next look.
func TestPiFindsEveryAPIAfterItsAccountEnded(t *testing.T) {
	pi := borrowingPi(t)
	writeScript(t, pi+".account", "")
	r := everyAPIRegistry(t, nil)
	if text, err := borrowingTurn(t, r, ""); err != nil || text != "pong" {
		t.Fatalf("turn = %q, %v", text, err)
	}
	if err := os.Remove(pi + ".account"); err != nil {
		t.Fatal(err)
	}
	if _, err := borrowingTurn(t, r, ""); err == nil || !strings.Contains(err.Error(), piNoKey) {
		t.Fatalf("without the account: %v", err)
	}
	pp, _ := r.profile("pi")
	if done := pp.pendingRefresh(); done != nil {
		<-done
	}
	if text, err := borrowingTurn(t, r, ""); err != nil || text != "pong" {
		t.Errorf("the next turn = %q, %v", text, err)
	}
}

func TestPiDoesNotBorrowEveryAPI(t *testing.T) {
	for name, c := range map[string]struct {
		change func(t *testing.T, pi string) protocol.ProviderUserConf
		ready  bool
	}{
		"nobody is signed in to EveryAPI": {change: func(t *testing.T, _ string) protocol.ProviderUserConf {
			if err := os.Remove(EveryAPICredentials()); err != nil {
				t.Fatal(err)
			}
			return protocol.ProviderUserConf{}
		}},
		"without its CLI": {change: func(t *testing.T, pi string) protocol.ProviderUserConf {
			if err := os.Remove(filepath.Join(filepath.Dir(pi), "everyapi")); err != nil {
				t.Fatal(err)
			}
			return protocol.ProviderUserConf{}
		}},
		"a program of the user's": {change: func(_ *testing.T, pi string) protocol.ProviderUserConf {
			return protocol.ProviderUserConf{BinaryPath: pi}
		}},
		"an account for another model": {ready: true, change: func(t *testing.T, pi string) protocol.ProviderUserConf {
			writeScript(t, pi+".other", "")
			return protocol.ProviderUserConf{}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			pi := borrowingPi(t)
			r := everyAPIRegistry(t, map[string]protocol.ProviderUserConf{"pi": c.change(t, pi)})
			if _, err := borrowingTurn(t, r, ""); err == nil || !strings.Contains(err.Error(), piNoKey) {
				t.Errorf("turn: %v", err)
			}
			if snap, _ := r.Refresh(t.Context(), "pi"); (snap.Status == protocol.ProviderStatusReady) != c.ready || snap.SignedOut == c.ready {
				t.Errorf("%s, signed out %v", snap.Status, snap.SignedOut)
			}
		})
	}
}
