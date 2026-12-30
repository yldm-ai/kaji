//go:build !js

package server

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// topicModel sorts workspaces by the first word of their title.
type topicModel struct {
	metadataFakeProvider
	prompts []string
	fail    bool
	before  func()
}

var topicLine = regexp.MustCompile(`(?m)^(\d+) \{"title":"(\w+)`)

func (m *topicModel) RunTurn(_ context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	m.prompts = append(m.prompts, req.Prompt)
	if m.before != nil {
		m.before()
	}
	if m.fail {
		return providers.TurnResult{}, errors.New("no credit")
	}
	var topics []string
	for _, line := range topicLine.FindAllStringSubmatch(req.Prompt, -1) {
		if line[2] != "Misc" {
			topics = append(topics, fmt.Sprintf(`{"name":%q,"items":[%s]}`, line[2], line[1]))
		}
	}
	reply := `{"topics":[` + strings.Join(topics, ",") + `]}`
	sink.OnAssistantDelta(reply)
	return providers.TurnResult{LastText: reply}, nil
}

func topicDaemon(t *testing.T) (*Daemon, *topicModel, func(id, title string), func(id string) string) {
	d := startTestDaemon(t, t.TempDir())
	model := &topicModel{}
	d.providers().Register(model)
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		c.MetadataGeneration = protocol.MetadataGenerationConfig{Providers: []protocol.MetadataGenerationProvider{{Provider: "fakemeta"}}, SortTopics: true}
	}); err != nil {
		t.Fatal(err)
	}
	add := func(id, title string) {
		t.Helper()
		if _, err := d.store.SaveWorkspace(protocol.Workspace{ID: id, Title: title, TitleSource: protocol.TitleSourceUser, Cwd: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
	}
	topic := func(id string) string {
		t.Helper()
		w, ok, err := d.store.GetWorkspace(id)
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		return w.Topic + "/" + string(w.TopicSource)
	}
	return d, model, add, topic
}

func TestSortTopics(t *testing.T) {
	d, model, add, topic := topicDaemon(t)
	add("a", "Payments refund")
	add("b", "Payments retry")
	add("c", "Misc")
	add("mine", "Payments by hand")
	if _, err := d.store.SaveWorkspace(protocol.Workspace{ID: "blank", Title: "main", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.setWorkspaceTopic(protocol.WorkspaceTopicSetRequest{WorkspaceID: "mine", Topic: "  My\n own "}); err != nil {
		t.Fatal(err)
	}
	before, _, err := d.store.GetWorkspace("a")
	if err != nil {
		t.Fatal(err)
	}
	expect := func(want map[string]string) {
		t.Helper()
		for id, w := range want {
			if got := topic(id); got != w {
				t.Errorf("%s is in %q, want %q", id, got, w)
			}
		}
	}
	if err := d.sortTopics(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	expect(map[string]string{"a": "Payments/auto", "b": "Payments/auto", "c": "/auto", "mine": "My own/user", "blank": "/"})
	if after, _, _ := d.store.GetWorkspace("a"); !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Error("sorting a workspace moved it to the top of the list")
	}
	if strings.Contains(model.prompts[0], "by hand") || strings.Contains(model.prompts[0], `"main"`) || !strings.Contains(model.prompts[0], `"My own"`) {
		t.Errorf("the model read:\n%s", model.prompts[0])
	}

	// Everything is sorted, so nothing is asked.
	if err := d.sortTopics(t.Context(), false); err != nil || len(model.prompts) != 1 {
		t.Fatalf("%v, asked %d times", err, len(model.prompts))
	}
	add("d", "Release notes")
	if err := d.sortTopics(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	expect(map[string]string{"d": "Release/auto"})
	if p := model.prompts[1]; strings.Contains(p, "refund") || !strings.Contains(p, "<topics>\n\"Payments\"\n") {
		t.Errorf("the second time the model read:\n%s", p)
	}

	// A renamed topic is the user's, also when it is sorted anew, and so is a workspace taken out of all topics.
	if err := d.renameTopic(protocol.WorkspaceTopicRenameRequest{Topic: "Payments", To: "Billing"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.setWorkspaceTopic(protocol.WorkspaceTopicSetRequest{WorkspaceID: "d"}); err != nil {
		t.Fatal(err)
	}
	add("e", "Payments export")
	if err := d.sortTopics(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	expect(map[string]string{"a": "Billing/user", "b": "Billing/user", "c": "/auto", "d": "/user", "e": "Payments/auto"})

	// A topic that differs in upper and lower case only is the same, and its own case can be changed.
	if _, err := d.setWorkspaceTopic(protocol.WorkspaceTopicSetRequest{WorkspaceID: "c", Topic: "billing"}); err != nil {
		t.Fatal(err)
	}
	if err := d.renameTopic(protocol.WorkspaceTopicRenameRequest{Topic: "Payments", To: "payments"}); err != nil {
		t.Fatal(err)
	}
	expect(map[string]string{"c": "Billing/user", "e": "payments/user"})
	if err := d.renameTopic(protocol.WorkspaceTopicRenameRequest{Topic: "Billing"}); err != nil {
		t.Fatal(err)
	}
	expect(map[string]string{"a": "/user", "b": "/user", "c": "/user"})
	if d.renameTopic(protocol.WorkspaceTopicRenameRequest{Topic: "Billing", To: "Other"}) == nil {
		t.Error("a topic nobody has was renamed")
	}
	if _, err := d.setWorkspaceTopic(protocol.WorkspaceTopicSetRequest{WorkspaceID: "a", Topic: strings.Repeat("x", protocol.MaxTopicRunes+1)}); err == nil {
		t.Error("a topic without end was taken")
	}
}

func TestSortTopicsLeavesAChoiceMadeMeanwhile(t *testing.T) {
	d, model, add, topic := topicDaemon(t)
	add("a", "Payments refund")
	model.before = func() {
		if _, err := d.setWorkspaceTopic(protocol.WorkspaceTopicSetRequest{WorkspaceID: "a", Topic: "Urgent"}); err != nil {
			t.Error(err)
		}
	}
	if err := d.sortTopics(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if got := topic("a"); got != "Urgent/user" {
		t.Fatalf("the model moved it to %q", got)
	}
}

func TestSortTopicsInBatches(t *testing.T) {
	d, model, add, topic := topicDaemon(t)
	for i := range topicBatch + 1 {
		add(fmt.Sprintf("w%d", i), "Payments "+fmt.Sprint(i))
	}
	if err := d.sortTopics(t.Context(), false); err != nil || len(model.prompts) != 2 {
		t.Fatalf("%v, asked %d times", err, len(model.prompts))
	}
	for i := range topicBatch + 1 {
		if got := topic(fmt.Sprintf("w%d", i)); got != "Payments/auto" {
			t.Fatalf("w%d is in %q", i, got)
		}
	}
}

// Nothing is asked while the user has not switched it on, and a model that fails is not asked again by the daemon itself for a while.
func TestSortTopicsAsksOnlyWhenWanted(t *testing.T) {
	d, model, add, topic := topicDaemon(t)
	add("a", "Payments refund")
	waiting := func() bool {
		d.topics.mu.Lock()
		defer d.topics.mu.Unlock()
		return d.topics.timer != nil
	}
	turn := func(on bool) {
		t.Helper()
		if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.MetadataGeneration.SortTopics = on }); err != nil {
			t.Fatal(err)
		}
	}
	turn(false)
	d.sortTopicsSoon()
	if err := d.sortTopics(t.Context(), true); !errors.Is(err, protocol.ErrTopicsOff) || waiting() || len(model.prompts) != 0 {
		t.Fatalf("switched off: %v, waiting %v, asked %d times", err, waiting(), len(model.prompts))
	}
	turn(true)
	model.fail = true
	if err := d.sortTopics(t.Context(), false); err == nil || topic("a") != "/" {
		t.Fatalf("a failure gave %v and %q", err, topic("a"))
	}
	if d.sortTopicsSoon(); waiting() {
		t.Error("the daemon asks a model that just failed")
	}
	model.fail = false
	if err := d.sortTopics(t.Context(), false); err != nil || topic("a") != "Payments/auto" {
		t.Fatalf("%v, %q", err, topic("a"))
	}
	if d.sortTopicsSoon(); !waiting() {
		t.Error("the daemon sorts nothing more")
	}
	d.topics.stop()
	d.topics.mu.Lock()
	d.topics.timer, d.topics.paused = nil, time.Time{}
	d.topics.mu.Unlock()
	if d.sortTopicsSoon(); waiting() {
		t.Error("a daemon that ends starts to sort")
	}
}
