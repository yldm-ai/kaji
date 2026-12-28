//go:build !js

package acceptance

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// chatPluginServer brings a message of the same chat every second, and keeps what is sent to it.
const chatPluginServer = `#!/bin/sh
while IFS= read -r line; do
  type=$(printf '%s' "$line" | sed -n 's/.*"type":"\([^"]*\)".*/\1/p')
  rid=$(printf '%s' "$line" | sed -n 's/.*"requestId":"\([^"]*\)".*/\1/p')
  case "$type" in
    initialize)
      echo '{"type":"ready"}'
      ( n=0; while sleep 1; do n=$((n+1)); echo '{"type":"chat.message","chatMessage":{"chat":{"id":"room:7","name":"Team"},"group":true,"id":"m'$n'","from":{"name":"Ann"},"text":"What is new?"}}'; done ) &
      ;;
    chat.send)
      printf '%s\n' "$line" >> "$KAJI_PLUGIN_DATA_DIR/sent.txt"
      printf '{"type":"result","requestId":"%s"}\n' "$rid"
      ;;
    shutdown) exit 0 ;;
  esac
done
`

// PluginChats connects a bot to the chat service of a plugin, lets a chat in that wrote, and removes the plugin.
func PluginChats(t *testing.T) {
	home := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	b, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Helper", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return fixture.Root(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:sidebar-bot-"+b.Handle, 10*time.Second)
	app.Press("id:sidebar-bot-" + b.Handle)
	app.WaitFor("id:bot-tab-access", 5*time.Second)
	app.Press("id:bot-tab-access")
	app.WaitFor("id:bot-connector-kind", 5*time.Second)
	app.Press("id:bot-connector-kind")
	app.Press("role:option >> text:Plugin")
	app.WaitFor("id:bot-connector-no-plugin", 5*time.Second)

	dir := t.TempDir()
	for name, text := range map[string]string{
		"kaji-plugin.yaml": "id: qq-bridge\nname: QQ Bridge\nserver:\n  command: [\"/bin/sh\", \"server.sh\"]\nchat:\n  service: QQ\n",
		"server.sh":        chatPluginServer,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := cl.SetPluginsEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.InstallPluginDir(ctx, dir); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:bot-connector-plugin", 10*time.Second)
	if !app.Find("id:bot-connector-add-btn").Props.Disabled {
		t.Fatal("a connector can be added without choosing the plugin")
	}
	app.Press("id:bot-connector-plugin")
	app.Press("role:option >> text:QQ Bridge (QQ)")
	app.WaitUntil(5*time.Second, func() bool { return !app.Find("id:bot-connector-add-btn").Props.Disabled })
	app.Press("id:bot-connector-add-btn")

	// The chat is named with its own ID and the plugin, and gets nothing.
	allow := "id:bot-connector-allow-qq-bridge:room:7"
	app.WaitFor(allow, 15*time.Second)
	app.WaitFor("id:bot-connector-refused-qq-bridge:room:7 >> text:Team (QQ Bridge, room:7) wants to ask", 5*time.Second)
	app.Settle()
	app.Screenshot("plugin-chats/refused")
	sent := filepath.Join(home, "plugin-data", "qq-bridge", "sent.txt")
	if _, err := os.Stat(sent); !os.IsNotExist(err) {
		t.Fatalf("a chat that nobody allowed got an answer: %v", err)
	}
	app.Press(allow)
	app.WaitForGone(allow, 10*time.Second)
	app.WaitFor("id:bot-who-can-ask-section >> text:/room:7/", 5*time.Second)
	acceptBotsWait(t, app, "an answer in the chat", func(context.Context) bool {
		text, err := os.ReadFile(sent)
		return err == nil && len(text) > 0
	})

	// The chat gets a project and instructions of its own.
	shop := t.TempDir()
	project, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: shop, Name: "Shop"})
	if err != nil {
		t.Fatal(err)
	}
	chats, err := cl.ListBotChats(ctx, b.ID)
	if err != nil || len(chats) != 1 {
		t.Fatalf("chats: %+v, %v", chats, err)
	}
	chat := chats[0].Address
	app.WaitFor("id:bot-chat-edit-"+chat, 10*time.Second)
	app.Press("id:bot-chat-edit-" + chat)
	app.WaitFor("id:bot-chat-prompt-"+chat, 5*time.Second)
	pickSelectOption(t, app, "bot-chat-project-"+chat, "Shop")
	app.Type("id:bot-chat-prompt-"+chat, "Answer in one sentence.")
	app.Settle()
	app.Screenshot("plugin-chats/chat-project")
	app.Press("id:bot-chat-save-" + chat)
	app.WaitForGone("id:bot-chat-prompt-"+chat, 5*time.Second)
	app.WaitFor("id:bot-chat-"+chat+" >> text:Team · Shop", 5*time.Second)
	acceptBotsWait(t, app, "the chat answers in the project", func(ctx context.Context) bool {
		list, err := cl.ListSessions(ctx, "", false)
		return err == nil && slices.ContainsFunc(list, func(a protocol.SessionSnapshot) bool {
			return a.Labels["kaji.bot_chat_project"] == project.ID && filepath.Base(a.Cwd) == filepath.Base(shop)
		})
	})

	// A schedule sends its answer there without having been asked.
	sc, err := cl.CreateSchedule(ctx, protocol.Schedule{Name: "Morning report", Cron: "0 0 1 1 *", Prompt: "Report", BotID: b.ID, Cwd: b.Dir, Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	fixture.OpenAutomationsTab(app, "schedules")
	app.WaitFor("id:schedule-edit-"+sc.ID, 10*time.Second)
	app.Press("id:schedule-edit-" + sc.ID)
	app.WaitFor("id:sched-deliver-to", 10*time.Second)
	pickSelectOption(t, app, "sched-deliver-to", "Team (QQ Bridge, Helper)")
	app.Settle()
	app.Screenshot("plugin-chats/schedule")
	app.Press("id:sched-create-submit")
	app.WaitForGone("id:sched-name", 5*time.Second)
	app.Press("id:schedule-card-" + sc.ID + " >> text:Run now")
	if run := fixture.WaitScheduleRun(t, cl, sc.ID, 1); run.Status != protocol.ScheduleRunCompleted || run.DeliveryError != "" {
		t.Fatalf("run: %+v", run)
	}
	if text, err := os.ReadFile(sent); err != nil || !strings.Contains(string(text), `"replyTo":""`) {
		t.Fatalf("the answer of the schedule did not reach the chat: %v\n%s", err, text)
	}
	app.Press("id:sidebar-bot-" + b.Handle)
	app.WaitFor("id:bot-tab-access", 5*time.Second)
	app.Press("id:bot-tab-access")

	if err := cl.RemovePlugin(ctx, "qq-bridge"); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("text:The plugin QQ Bridge is not installed any more.", 10*time.Second)
	conns, err := cl.ListBotConnectors(ctx, b.ID)
	if err != nil || len(conns) != 1 || conns[0].Enabled {
		t.Fatalf("after the plugin was removed: %+v, %v", conns, err)
	}
	app.Settle()
	app.Screenshot("plugin-chats/removed")

	// What GitHub sends has a project too, beside the connector.
	conn, err := cl.UpsertBotConnector(ctx, protocol.BotConnector{BotID: b.ID, Kind: protocol.BotConnectorGitHub, Enabled: true, ChannelOrRepo: "acme/shop"})
	if err != nil {
		t.Fatal(err)
	}
	app.Press("id:bot-tab-memory")
	app.Press("id:bot-tab-access")
	app.WaitFor("id:bot-chat-edit-"+conn.ID, 10*time.Second)
	app.Press("id:bot-chat-edit-" + conn.ID)
	app.WaitFor("id:bot-chat-prompt-"+conn.ID, 5*time.Second)
	pickSelectOption(t, app, "bot-chat-project-"+conn.ID, "Shop")
	app.Settle()
	app.Screenshot("plugin-chats/connector-project")
	app.Press("id:bot-chat-save-" + conn.ID)
	app.WaitForGone("id:bot-chat-prompt-"+conn.ID, 5*time.Second)
	app.WaitFor("id:bot-chat-"+conn.ID+" >> text:acme/shop · Shop", 5*time.Second)
	conns, err = cl.ListBotConnectors(ctx, b.ID)
	if err != nil || !slices.ContainsFunc(conns, func(c protocol.BotConnector) bool { return c.ID == conn.ID && c.ProjectID == project.ID }) {
		t.Fatalf("the connector has no project: %+v, %v", conns, err)
	}
}
