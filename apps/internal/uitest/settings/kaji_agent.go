//go:build !js

package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const kajiAgentTestKey = "sk-kaji-ui-test"

// kajiAgentService is an OpenAI compatible service whose model runs one command and then answers.
func kajiAgentService(t *testing.T, leaked *atomic.Bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+kajiAgentTestKey {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		if leaked != nil {
			leaked.Store(true)
		}
		if strings.HasSuffix(r.URL.Path, "/models") {
			fmt.Fprint(w, `{"data":[{"id":"studio-large"},{"id":"studio-small","architecture":{"input_modalities":["text"]}}]}`)
			return
		}
		var req struct {
			Messages []struct {
				Role string `json:"role"`
			} `json:"messages"`
			Tools []json.RawMessage `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "text/event-stream")
		ran := false
		for _, m := range req.Messages {
			ran = ran || m.Role == "tool"
		}
		if ran || len(req.Tools) == 0 {
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"The notes file is in place."}}]}`+"\n\n"+`data: {"choices":[{"finish_reason":"stop"}],"usage":{"prompt_tokens":900,"completion_tokens":20}}`+"\n\n")
		} else {
			args, _ := json.Marshal(`{"command":"echo done > notes.txt","description":"Write the notes file"}`)
			fmt.Fprintf(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"bash","arguments":%s}}]}}]}`+"\n\n"+`data: {"choices":[{"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":800,"completion_tokens":30}}`+"\n\n", args)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv
}

// KajiAgentSetup: the built-in agent asks for a model service instead of an installation. Saving one lists its models without the key ever coming back to the app, a command waits for the user, and another service does not get the key of the first.
func KajiAgentSetup(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	t.Setenv("HOME", t.TempDir())
	srv := kajiAgentService(t, nil)
	d := fixture.StartTestDaemon(t)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true, InitialAppearance: "light"})
	fixture.OpenSettingsSection(app, "providers")
	app.WaitFor("id:provider-status-kaji >> text:Not set up", 5*time.Second)

	app.Press("id:provider-detail-kaji")
	app.WaitFor("id:provider-detail-dialog >> id:kaji-agent-url", 3*time.Second)
	if app.Exists("id:provider-check-update-btn") {
		t.Fatal("the built-in agent offers to check its CLI for updates")
	}
	if app.Enabled("id:kaji-agent-save") {
		t.Fatal("an empty model service can be saved")
	}
	app.Settle()
	app.Screenshot("kaji-agent/setup")

	// A known service brings its address, and asks for a key before it can be saved. Another one starts without an address.
	app.Press("id:kaji-agent-service")
	app.WaitFor("id:kaji-agent-service-deepseek", 3*time.Second)
	app.Settle()
	app.Screenshot("kaji-agent/services")
	app.Press("id:kaji-agent-service-deepseek")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:kaji-agent-url").Text == "https://api.deepseek.com" })
	app.WaitFor("id:kaji-agent-get-key", 3*time.Second)
	if app.Enabled("id:kaji-agent-save") {
		t.Fatal("DeepSeek can be saved without a key")
	}
	app.Settle()
	app.Screenshot("kaji-agent/service-chosen")
	app.Press("id:kaji-agent-service")
	// It is the last of a list that scrolls.
	app.WaitFor("id:kaji-agent-service-deepseek", 3*time.Second)
	app.Key("end")
	app.WaitFor("id:kaji-agent-service-other", 3*time.Second)
	app.Press("id:kaji-agent-service-other")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:kaji-agent-url").Text == "" })
	app.WaitForGone("id:kaji-agent-get-key", 3*time.Second)
	app.Type("id:kaji-agent-url", srv.URL+"/v1")
	// A key that the service refuses is named as that, without the words of the service.
	app.Type("id:kaji-agent-key", "sk-wrong")
	app.Press("id:kaji-agent-save")
	refused := "id:provider-detail-dialog >> text:" + locales.In("en").TurnSignIn("Kaji")
	app.WaitFor(refused, 10*time.Second)
	if app.Exists("id:provider-detail-dialog >> text:/401/") {
		t.Error("the refused key shows what the service answered")
	}
	app.Settle()
	app.Screenshot("kaji-agent/refused")
	app.Type("id:kaji-agent-key", kajiAgentTestKey)
	app.Press("id:kaji-agent-save")
	app.WaitFor("id:provider-model-studio-small", 10*time.Second)
	app.WaitForGone(refused, 3*time.Second)
	if got := app.Find("id:kaji-agent-key").Text; got != "" {
		t.Fatal("the key stays in the form after it was saved")
	}
	app.Settle()
	app.Screenshot("kaji-agent/models")

	app.Type("id:kaji-agent-headers", "X-Team")
	app.Press("id:kaji-agent-save")
	app.WaitFor("id:provider-detail-dialog >> text:Name: value.", 3*time.Second)
	app.Type("id:kaji-agent-headers", ": secret-team")
	app.Press("id:kaji-agent-save")
	app.WaitUntil(10*time.Second, func() bool {
		return app.Find("id:kaji-agent-headers").Text == "X-Team: "+protocol.KeptHeaderValue
	})
	app.WaitFor("id:provider-model-studio-small", 10*time.Second)
	app.Settle()
	app.Screenshot("kaji-agent/headers")

	// A model the service does not list.
	app.ScrollIntoView("id:provider-model-id")
	app.Type("id:provider-model-id", "studio-small")
	if app.Enabled("id:provider-model-add") {
		t.Fatal("a listed model can be added again")
	}
	app.Clear("id:provider-model-id")
	app.Type("id:provider-model-id", "studio-preview")
	app.Press("id:provider-model-add")
	app.WaitFor("id:provider-model-studio-preview", 10*time.Second)
	if app.Exists("id:provider-model-remove-studio-small") {
		t.Fatal("a model of the service itself can be removed")
	}
	app.Settle()
	app.Screenshot("kaji-agent/model-by-hand")
	app.Press("id:provider-model-remove-studio-preview")
	app.WaitForGone("id:provider-model-studio-preview", 10*time.Second)

	// A change of the settings makes the host forget the list of the service, which it does not read by itself in this test.
	refresh := func() {
		t.Helper()
		app.Press("id:provider-refresh-btn")
		app.WaitFor("id:provider-model-studio-large", 10*time.Second)
	}
	refresh()

	// The price of a model that its service does not tell, without which a cost limit does not hold.
	app.WaitFor("id:provider-detail-dialog >> text:studio-large · price not known", 5*time.Second)
	app.WaitFor("id:provider-detail-dialog >> text:studio-small · price not known · no pictures", 5*time.Second)
	app.ScrollIntoView("id:provider-model-facts-studio-large")
	app.Press("id:provider-model-facts-studio-large")
	app.WaitFor("id:model-facts-save", 3*time.Second)
	app.Type("id:model-facts-context", "128000")
	app.Type("id:model-facts-input", "2")
	if app.Enabled("id:model-facts-save") {
		t.Fatal("half a price can be saved")
	}
	app.Type("id:model-facts-output", "8")
	app.Settle()
	app.Screenshot("kaji-agent/price")
	app.Press("id:model-facts-save")
	app.WaitUntil(10*time.Second, func() bool { return len(d.Config().Providers["kaji"].ModelFacts) == 1 })
	refresh()
	app.WaitFor("id:provider-detail-dialog >> text:studio-large · 128k context · $2 in, $8 out per 1M tokens", 10*time.Second)
	app.WaitForGone("id:model-facts", 3*time.Second)
	app.Settle()
	app.Screenshot("kaji-agent/price-saved")

	// Another model can describe pictures for the one that cannot see them, which is not offered for it.
	app.ScrollIntoView("id:kaji-agent-picture-model")
	app.Press("id:kaji-agent-picture-model")
	app.WaitFor("id:kaji-agent-picture-model-studio-large", 3*time.Second)
	if app.Exists("id:kaji-agent-picture-model-studio-small") {
		t.Fatal("a model that cannot see pictures is offered to describe them")
	}
	app.Press("id:kaji-agent-picture-model-studio-large")

	// The agent searches the web only with a service of the user's.
	app.ScrollIntoView("id:kaji-agent-local-pages")
	if app.Exists("id:kaji-agent-search-save") {
		t.Fatal("there is something to save before anything was chosen")
	}
	app.Press("id:kaji-agent-search")
	app.Press("id:kaji-agent-search-brave")
	app.WaitFor("id:kaji-agent-search-key", 3*time.Second)
	if app.Enabled("id:kaji-agent-search-save") {
		t.Fatal("a search service without its key can be saved")
	}
	app.Type("id:kaji-agent-search-key", "sk-search-ui-test")
	app.Settle()
	app.Screenshot("kaji-agent/web")
	app.Press("id:kaji-agent-search-save")
	app.WaitForGone("id:kaji-agent-search-save", 10*time.Second)
	app.Press("id:kaji-agent-local-pages")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)
	app.WaitUntil(10*time.Second, func() bool {
		cfg, err := cl.GetDaemonConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		conf := cfg.Providers[protocol.KajiAgentProviderID]
		service, _ := protocol.KajiAgentSearch(conf.Options)
		return service == protocol.KajiAgentSearchBrave && conf.HasSearchKey && conf.HasSecret && conf.Options[protocol.KajiAgentOptionPictureModel] == "studio-large" && conf.Options[protocol.KajiAgentOptionLocalPages] == true
	})
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(cfg); strings.Contains(string(raw), kajiAgentTestKey) || strings.Contains(string(raw), "secret-team") || strings.Contains(string(raw), "sk-search-ui-test") {
		t.Fatal("the daemon sent the key or a header back to a client")
	}
	// Ask before every command, so the test does not depend on the reviewer of auto mode.
	conf := cfg.Providers[protocol.KajiAgentProviderID]
	conf.DefaultModeID = "default"
	if f := conf.ModelFacts["studio-large"]; f.ContextWindow != 128000 || f.Price == nil || f.Price.Input != 2 || f.Price.Output != 8 {
		t.Fatalf("saved %+v", conf.ModelFacts)
	}
	cfg.Providers[protocol.KajiAgentProviderID] = conf
	// studio-small has no price, so this limit does not hold for it.
	cfg.TurnMaxCostUSD = 5
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.RefreshProvider(ctx, protocol.KajiAgentProviderID); err != nil {
		t.Fatal(err)
	}

	workDir := t.TempDir()
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: workDir, Title: "Notes"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.Workspace.ID, Config: protocol.SessionConfig{Provider: protocol.KajiAgentProviderID, Model: "studio-large", Mode: "default"}, Prompt: "Write the notes file"})
	if err != nil {
		t.Fatal(err)
	}
	app.Press("id:provider-detail-close")
	app.WaitForGone("id:provider-detail-dialog", 3*time.Second)
	app.Press("id:btn-settings-back")
	app.WaitFor("id:ws-row-"+ws.Workspace.ID, 5*time.Second)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:perm-allow-once", 15*time.Second)
	if _, err := os.Stat(filepath.Join(workDir, "notes.txt")); err == nil {
		t.Fatal("the command ran before the user allowed it")
	}
	app.Settle()
	app.Screenshot("kaji-agent/permission")
	app.Advance(state.CardGuard)
	app.Press("id:perm-allow-once")
	app.WaitFor("id:workspace-surface >> text:The notes file is in place.", 15*time.Second)
	if _, err := os.Stat(filepath.Join(workDir, "notes.txt")); err != nil {
		t.Fatalf("the allowed command did not run: %v (session %s)", err, session.ID)
	}
	app.Settle()
	app.Screenshot("kaji-agent/answer")

	if app.Exists("id:cost-unknown-notice") {
		t.Fatal("a session whose model has a price says that its cost is not known")
	}
	second, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.Workspace.ID, Config: protocol.SessionConfig{Provider: protocol.KajiAgentProviderID, Model: "studio-small", Mode: "full-access"}, Prompt: "Write the notes file"})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:session-tab-"+second.ID, 5*time.Second)
	app.Press("id:session-tab-" + second.ID)
	app.WaitFor("id:cost-unknown-notice >> text:The cost limits don't hold here: the cost of studio-small is not known.", 15*time.Second)
	app.WaitFor("id:workspace-surface >> text:The notes file is in place.", 15*time.Second)
	app.Settle()
	app.Screenshot("kaji-agent/cost-unknown")
	app.Press("id:cost-enter-price")
	app.WaitFor("id:provider-detail-dialog >> id:provider-model-facts-studio-small", 5*time.Second)
}

// KajiAgentPriceOnPhone: the note about a cost that is not known leads to the prices on a phone too, and one entered there is saved.
func KajiAgentPriceOnPhone(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	t.Setenv("HOME", t.TempDir())
	srv := kajiAgentService(t, nil)
	d := fixture.StartTestDaemon(t)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Providers == nil {
		cfg.Providers = map[string]protocol.ProviderUserConf{}
	}
	conf := cfg.Providers[protocol.KajiAgentProviderID]
	conf.Env = map[string]string{protocol.KajiAgentAPIKeyEnv: kajiAgentTestKey}
	conf.Options = map[string]any{protocol.KajiAgentOptionBaseURL: srv.URL + "/v1"}
	cfg.Providers[protocol.KajiAgentProviderID] = conf
	cfg.TurnMaxCostUSD = 5
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.RefreshProvider(ctx, protocol.KajiAgentProviderID); err != nil {
		t.Fatal(err)
	}
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Notes", InitialSession: &protocol.SessionConfig{Provider: protocol.KajiAgentProviderID, Model: "studio-small", Mode: "full-access", Title: "Notes"}, InitialPrompt: "Write the notes file"})
	if err != nil {
		t.Fatal(err)
	}
	app := fixture.StartPhoneTestAppOn(t, d, state.BootOptions{SkipFirstRun: true, InitialAppearance: "light"})
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, ws.Workspace.ID)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:cost-unknown-notice >> text:The cost limits don't hold here: the cost of studio-small is not known.", 15*time.Second)
	app.WaitFor("id:workspace-surface >> text:The notes file is in place.", 15*time.Second)
	app.Settle()
	app.Screenshot("kaji-agent/phone-cost-unknown")
	app.Press("id:cost-enter-price")
	app.WaitFor("id:provider-model-facts-studio-small", 5*time.Second)
	app.ScrollIntoView("id:provider-model-facts-studio-small")
	app.Press("id:provider-model-facts-studio-small")
	app.WaitFor("id:model-facts-save", 3*time.Second)
	app.ScrollIntoView("id:model-facts-input")
	app.Type("id:model-facts-input", "0.5")
	app.Type("id:model-facts-output", "2")
	app.ScrollIntoView("id:model-facts-save")
	app.Settle()
	app.Screenshot("kaji-agent/phone-price")
	app.Press("id:model-facts-save")
	app.WaitUntil(10*time.Second, func() bool {
		p := d.Config().Providers[protocol.KajiAgentProviderID].ModelFacts["studio-small"].Price
		return p != nil && p.Input == .5 && p.Output == 2
	})
}

// KajiAgentKeyStaysWithItsService: pointing the session at another service without a new key drops the saved one.
func KajiAgentKeyStaysWithItsService(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	t.Setenv("HOME", t.TempDir())
	var leaked atomic.Bool
	first, second := kajiAgentService(t, nil), kajiAgentService(t, &leaked)
	d := fixture.StartTestDaemon(t)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true, InitialAppearance: "light"})
	fixture.OpenSettingsSection(app, "providers")
	app.WaitFor("id:provider-detail-kaji", 5*time.Second)
	app.Press("id:provider-detail-kaji")
	app.WaitFor("id:provider-detail-dialog >> id:kaji-agent-url", 3*time.Second)
	app.Type("id:kaji-agent-url", first.URL+"/v1")
	app.Type("id:kaji-agent-key", kajiAgentTestKey)
	app.Press("id:kaji-agent-save")
	app.WaitFor("id:provider-model-studio-small", 10*time.Second)

	app.Clear("id:kaji-agent-url")
	app.Type("id:kaji-agent-url", second.URL+"/v1")
	app.Press("id:kaji-agent-save")
	app.WaitFor("id:provider-detail-dialog >> text:"+locales.In("en").TurnSignIn("Kaji"), 10*time.Second)
	if leaked.Load() {
		t.Fatal("the second service got the key of the first")
	}
}
