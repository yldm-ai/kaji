//go:build !js

package sessions

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sorter is the model that sorts workspaces, by the first word of their title; asked counts how often it did.
type sorter struct {
	prompter
	asked *atomic.Int32
}

var sorterLine = regexp.MustCompile(`(?m)^(\d+) \{"title":"(\w+)`)

func (s sorter) RunTurn(_ context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if !strings.Contains(req.Prompt, "Return JSON only with the field 'topics'.") {
		return providers.TurnResult{}, fmt.Errorf("asked for something else")
	}
	s.asked.Add(1)
	var topics []string
	for _, line := range sorterLine.FindAllStringSubmatch(req.Prompt, -1) {
		if line[2] != "Try" {
			topics = append(topics, fmt.Sprintf(`{"name":%q,"items":[%s]}`, line[2], line[1]))
		}
	}
	reply := `{"topics":[` + strings.Join(topics, ",") + `]}`
	sink.OnAssistantDelta(reply)
	return providers.TurnResult{LastText: reply}, nil
}

// Topics groups the list by topic: nothing is sent until the user turns the sorting on, then the model fills the groups, and what the user renames or moves stays. The phone does the same.
func Topics(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	for i, title := range []string{"Payments retry", "Payments refund", "Release notes", "Try a new editor"} {
		if _, err := st.SaveWorkspace(protocol.Workspace{ID: fmt.Sprintf("ws-%d", i), Title: title, TitleSource: protocol.TitleSourceUser, Cwd: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
	}
	st.Close()
	asked := new(atomic.Int32)
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{sorter{asked: asked}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.MetadataGeneration = protocol.MetadataGenerationConfig{Providers: []protocol.MetadataGenerationProvider{{Provider: "prompter", Model: "standard"}}, SkipRecaps: true}
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	start := func(size core.Size, idiom core.Idiom) *nsgotest.App {
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return fixture.RootFor(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true}, idiom)
		}, nsgotest.Size(size.Width, size.Height), nsgotest.Idiom(idiom), fixture.EnglishStorage(nil))
		if idiom == core.IdiomPhone {
			fixture.PressMobileTab(app, "tab-spaces")
		}
		app.WaitFor("id:ws-row-ws-0", 5*time.Second)
		return app
	}
	in := func(topic string, id int) string {
		return fmt.Sprintf("id:sidebar-group-topic:%s >> id:ws-row-ws-%d", topic, id)
	}

	app := start(core.Size{Width: 1280, Height: 820}, core.IdiomDesktop)
	app.Press("id:sidebar-options")
	app.Press("id:sidebar-group-topic")
	app.WaitFor("id:sidebar-topic-offer >> text:/^Standard can sort this list/", 3*time.Second)
	app.WaitFor(in("", 0), 3*time.Second)
	app.Settle()
	app.Screenshot("topics/offer")
	if asked.Load() != 0 {
		t.Fatal("the model was asked before the user turned it on")
	}
	app.Press("id:sidebar-topic-turn-on")
	for id, topic := range []string{"Payments", "Payments", "Release", ""} {
		app.WaitFor(in(topic, id), 5*time.Second)
	}
	app.WaitForGone("id:sidebar-topic-offer", 3*time.Second)
	app.Settle()
	app.Screenshot("topics/desktop")

	app.RightClick("id:sidebar-section-topic:Payments")
	app.Press("id:topic-rename")
	app.WaitFor("id:topic-name-input", 3*time.Second)
	app.Settle()
	app.Screenshot("topics/rename")
	app.Clear("id:topic-name-input")
	app.Type("id:topic-name-input", "Billing")
	app.Press("id:topic-name-save")
	app.WaitFor(in("Billing", 0), 3*time.Second)
	app.WaitFor(in("Billing", 1), 3*time.Second)

	app.RightClick("id:ws-row-ws-3")
	app.Press("id:ws-menu-more-ws-3")
	app.Press("id:ws-menu-topic-ws-3")
	app.WaitFor("id:ws-topic-Billing-ws-3", 3*time.Second)
	app.Settle()
	app.Screenshot("topics/move")
	app.Press("id:ws-topic-new-ws-3")
	app.WaitFor("id:topic-name-input", 3*time.Second)
	app.Type("id:topic-name-input", "Tools")
	app.Press("id:topic-name-save")
	app.WaitFor(in("Tools", 3), 3*time.Second)

	// Sorted again, the choices of the user stay.
	if err := cl.SortTopics(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	for id, topic := range []string{"Billing", "Billing", "Release", "Tools"} {
		app.WaitFor(in(topic, id), 3*time.Second)
	}
	if n := asked.Load(); n != 2 {
		t.Fatalf("the model was asked %d times for two sortings", n)
	}

	small := start(core.Size{Width: 390, Height: 844}, core.IdiomPhone)
	small.Press("id:sidebar-options")
	small.WaitFor("id:sidebar-group-topic", 3*time.Second)
	small.Press("id:sidebar-group-topic")
	small.WaitFor(in("Billing", 0), 3*time.Second)
	small.WaitForGone("id:sidebar-group-topic", 3*time.Second)
	small.Settle()
	small.Screenshot("topics/phone")
	small.Press("id:sidebar-options")
	small.WaitFor("id:sidebar-topics-again", 3*time.Second)
	small.Settle()
	small.Screenshot("topics/phone-options")
	small.Press("id:sidebar-topics-automatic")
	small.WaitUntil(5*time.Second, func() bool {
		cfg, err := cl.GetDaemonConfig(t.Context())
		return err == nil && !cfg.MetadataGeneration.SortTopics
	})
	small.Press("id:sidebar-group-topic")
	small.WaitFor("id:sidebar-topic-turn-on", 3*time.Second)
	small.Settle()
	small.Screenshot("topics/phone-offer")
	small.Press("id:ws-row-ws-2")
	small.WaitFor("id:thread-contact", 5*time.Second)
	small.Press("id:thread-contact")
	small.WaitFor("id:contact-topic", 3*time.Second)
	small.ScrollIntoView("id:contact-topic")
	small.Press("id:contact-topic")
	small.WaitFor("id:contact-topic-Tools", 3*time.Second)
	small.Settle()
	small.Screenshot("topics/phone-move")
	small.Press("id:contact-topic-Tools")
	app.WaitFor(in("Tools", 2), 3*time.Second)
}
