//go:build !js

package acceptance

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ConnectorProject has GitHub send events to two connectors. The repository of one belongs to a project, which the settings show. For the other the owner finds a notice on Home and on the phone, and chooses a project from there.
func ConnectorProject(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	b, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Helper", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "git@github.com:acme/shop.git"}} {
		if out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	project, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir, Name: "Shop"})
	if err != nil {
		t.Fatal(err)
	}
	connect := func(repo string) protocol.BotConnector {
		t.Helper()
		conn, err := cl.UpsertBotConnector(ctx, protocol.BotConnector{BotID: b.ID, Kind: protocol.BotConnectorGitHub, Enabled: true, ChannelOrRepo: repo, SigningSecret: "test-key"})
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}
	deliver := func(conn protocol.BotConnector) {
		t.Helper()
		body := fmt.Appendf(nil, `{"action":"opened","repository":{"full_name":%q},"issue":{"number":1,"title":"Broken link"}}`, conn.ChannelOrRepo)
		mac := hmac.New(sha256.New, []byte("test-key"))
		mac.Write(body)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+d.Addr()+"/hooks/bots/"+b.ID+"/"+conn.ID, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode/100 != 2 {
			t.Fatalf("the event was answered with %s", res.Status)
		}
	}
	shop, docs := connect("acme/shop"), connect("acme/docs")
	deliver(shop)

	desktop := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return fixture.Root(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	phone := fixture.StartPhoneTestAppOn(t, d, state.BootOptions{SkipFirstRun: true})
	fixture.PressMobileTab(phone, "tab-control")
	desktop.WaitFor("id:sidebar-bot-"+b.Handle, 10*time.Second)
	desktop.Press("id:nav-home")
	desktop.WaitFor("id:home-surface", 5*time.Second)
	key := protocol.AutomationBot + ":" + b.ID
	if desktop.Exists("id:home-alert-" + key) {
		t.Fatal("an event of a repository with a project is held")
	}

	deliver(docs)
	desktop.WaitFor("id:home-alert-"+key, 10*time.Second)
	desktop.WaitFor("id:home-alert-"+key+" >> text:/acme.docs/", 3*time.Second)
	desktop.Settle()
	desktop.Screenshot("connector-project/home")
	phone.WaitFor("id:control-alert-"+key, 10*time.Second)
	phone.Settle()
	phone.Screenshot("connector-project/phone")

	desktop.Press("id:home-alert-open-" + key)
	desktop.WaitFor("id:bot-chat-"+shop.ID+" >> text:/Shop/", 10*time.Second)
	desktop.Settle()
	desktop.Screenshot("connector-project/connectors")
	desktop.Press("id:bot-chat-edit-" + docs.ID)
	desktop.WaitFor("id:bot-chat-prompt-"+docs.ID, 5*time.Second)
	pickSelectOption(t, desktop, "bot-chat-project-"+docs.ID, "Shop")
	desktop.Settle()
	desktop.Screenshot("connector-project/choose")
	desktop.Press("id:bot-chat-save-" + docs.ID)
	desktop.WaitForGone("id:bot-chat-prompt-"+docs.ID, 5*time.Second)
	desktop.WaitFor("id:bot-chat-"+docs.ID+" >> text:acme/docs · Shop", 5*time.Second)
	conns, err := cl.ListBotConnectors(ctx, b.ID)
	if err != nil || !slices.ContainsFunc(conns, func(c protocol.BotConnector) bool { return c.ID == docs.ID && c.ProjectID == project.ID }) {
		t.Fatalf("the connector has no project: %+v, %v", conns, err)
	}
	phone.WaitForGone("id:control-alert-"+key, 5*time.Second)
	desktop.Press("id:nav-home")
	desktop.WaitForGone("id:home-alert-"+key, 5*time.Second)
}
