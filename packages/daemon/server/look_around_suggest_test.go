//go:build !js

package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type lookAroundMCPProvider struct {
	suggestions []map[string]any
	deniedWrite bool
	deniedMCP   bool
	mcpBlocked  bool
	runErr      error
}

func (p *lookAroundMCPProvider) ID() string { return "look-around-mcp-test" }

func (p *lookAroundMCPProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{
		SupportsStreaming:       true,
		SupportsMcpServers:      true,
		SupportsToolInvocations: true,
	}
}

func (p *lookAroundMCPProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{
		Provider: p.ID(),
		Label:    "Look Around MCP Test",
		Status:   protocol.ProviderStatusReady,
		Enabled:  true,
		Models:   []protocol.AgentModelDefinition{{ID: "test-model", Label: "Test", IsSelectable: true}},
	}
}

func (p *lookAroundMCPProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}

type bearerRoundTripper struct {
	base    http.RoundTripper
	headers map[string]string
}

func (rt bearerRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	for k, v := range rt.headers {
		clone.Header.Set(k, v)
	}
	return rt.base.RoundTrip(clone)
}

func (p *lookAroundMCPProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	kajiCfg, ok := req.McpServers[session.KajiMCPServerName]
	if !ok || kajiCfg.URL == "" {
		p.runErr = fmt.Errorf("expected kaji MCP server config, got %+v", req.McpServers)
		return providers.TurnResult{}, p.runErr
	}

	// Verify mutating tools are still denied in Look Around.
	editResp, err := req.AskPermissionDetailed(ctx, protocol.SessionPermissionRequest{
		SessionID: req.SessionID,
		ToolName:  "Edit",
		FilePath:  "go.mod",
	})
	if err != nil {
		p.runErr = err
		return providers.TurnResult{}, err
	}
	p.deniedWrite = editResp.Decision == protocol.PermissionDeny && strings.Contains(editResp.Message, "bot_suggest")

	createResp, err := req.AskPermissionDetailed(ctx, protocol.SessionPermissionRequest{
		SessionID: req.SessionID,
		ToolName:  "mcp__kaji__create_session",
	})
	if err != nil {
		p.runErr = err
		return providers.TurnResult{}, err
	}
	p.deniedMCP = createResp.Decision == protocol.PermissionDeny

	// Connect to the live daemon HTTP MCP endpoint as the Look Around session.
	hc := &http.Client{
		Transport: bearerRoundTripper{base: http.DefaultTransport, headers: kajiCfg.Headers},
	}
	mcpClient := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "look-around-test", Version: "1"}, nil)
	cs, err := mcpClient.Connect(ctx, &sdkmcp.StreamableClientTransport{
		Endpoint:   kajiCfg.URL,
		HTTPClient: hc,
	}, nil)
	if err != nil {
		p.runErr = fmt.Errorf("connect MCP: %w", err)
		return providers.TurnResult{}, p.runErr
	}
	defer cs.Close()

	// Even if a provider skipped AskPermission for Kaji's MCP server, MCP refuses mutating tools.
	createCall, err := cs.CallTool(ctx, &sdkmcp.CallToolParams{
		Name:      "create_session",
		Arguments: map[string]any{"title": "Should be blocked"},
	})
	p.mcpBlocked = err != nil || (createCall != nil && createCall.IsError)

	// Ask permission and invoke bot_suggest for every finding (mirrors Claude Code plan mode).
	for i, args := range p.suggestions {
		permResp, err := req.AskPermissionDetailed(ctx, protocol.SessionPermissionRequest{
			ID:        fmt.Sprintf("suggest-%d", i+1),
			SessionID: req.SessionID,
			ToolName:  "mcp__kaji__bot_suggest",
			Title:     "mcp__kaji__bot_suggest",
			Input:     args,
		})
		if err != nil {
			p.runErr = err
			return providers.TurnResult{}, err
		}
		if permResp.Decision != protocol.PermissionAllowOnce {
			p.runErr = fmt.Errorf("bot_suggest #%d denied: %+v", i+1, permResp)
			return providers.TurnResult{}, p.runErr
		}
		res, err := cs.CallTool(ctx, &sdkmcp.CallToolParams{
			Name:      "bot_suggest",
			Arguments: args,
		})
		if err != nil {
			p.runErr = fmt.Errorf("bot_suggest #%d transport error: %w", i+1, err)
			return providers.TurnResult{}, p.runErr
		}
		if res.IsError {
			p.runErr = fmt.Errorf("bot_suggest #%d failed: %+v", i+1, res.Content)
			return providers.TurnResult{}, p.runErr
		}
	}

	// Return plain prose (no JSON array) so suggestions must come from real bot_suggest calls.
	const summary = "Completed dependency security scan and registered 3 suggestions."
	sink.OnAssistantDelta(summary)
	return providers.TurnResult{LastText: summary}, nil
}

func TestLookAroundRegistersSuggestionsViaBotSuggestOverMCP(t *testing.T) {
	prov := &lookAroundMCPProvider{
		suggestions: []map[string]any{
			{
				"title":        "Upgrade golang.org/x/crypto to patched release",
				"reason":       "go.mod pins an older version with a known SSH advisory",
				"actionPrompt": "Run go get golang.org/x/crypto@latest && go mod tidy && go test ./...",
			},
			{
				"title":        "Audit indirect dependency licenses",
				"reason":       "New transitive dependency added without license check",
				"actionPrompt": "Inspect go.sum and verify license compliance",
			},
			{
				"title":        "Enable govulncheck in CI workflow",
				"reason":       "CI currently runs tests without automated vulnerability scanning",
				"actionPrompt": "Add a govulncheck job to .github/workflows/ci.yml",
			},
		},
	}

	d, err := Start(Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
		Providers:  []providers.Provider{prov},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	bot, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		Name:           "Dependency Security",
		Handle:         "dep-sec",
		Provider:       prov.ID(),
		Model:          "test-model",
		PermissionMode: protocol.BotPermAsk,
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err := cl.RunBotLookAround(ctx, bot.ID)
	if err != nil {
		t.Fatalf("RunBotLookAround: %v", err)
	}
	if prov.runErr != nil {
		t.Fatalf("provider error: %v", prov.runErr)
	}
	if !prov.deniedWrite {
		t.Fatal("expected Edit to be denied in Look Around")
	}
	if !prov.deniedMCP {
		t.Fatal("expected mcp__kaji__create_session to be denied in Look Around")
	}
	if !prov.mcpBlocked {
		t.Fatal("expected MCP server to block create_session for Look Around")
	}
	if res.NewSuggestions != 3 {
		t.Fatalf("NewSuggestions = %d, want 3 (result=%+v)", res.NewSuggestions, res)
	}

	laSnap, err := cl.GetSession(ctx, res.SessionID)
	if err != nil {
		t.Fatalf("GetSession(%s): %v", res.SessionID, err)
	}
	if laSnap.Mode != protocol.SessionModePlan || laSnap.Labels["kaji.bot_role"] != "look_around" || !laSnap.Archived {
		t.Fatalf("unexpected Look Around session state: mode=%q labels=%v archived=%v", laSnap.Mode, laSnap.Labels, laSnap.Archived)
	}

	sugs, err := cl.ListBotSuggestions(ctx, bot.ID, false)
	if err != nil {
		t.Fatalf("ListBotSuggestions: %v", err)
	}
	if len(sugs) != 3 {
		t.Fatalf("expected 3 open suggestions, got %d: %+v", len(sugs), sugs)
	}
	titles := make(map[string]bool, len(sugs))
	for _, s := range sugs {
		if s.Status != protocol.BotSuggestionOpen {
			t.Errorf("suggestion %s status = %q, want open", s.ID, s.Status)
		}
		titles[s.Title] = true
	}
	for _, want := range prov.suggestions {
		title := want["title"].(string)
		if !titles[title] {
			t.Errorf("missing registered suggestion %q in %+v", title, sugs)
		}
	}
}
