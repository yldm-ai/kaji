//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSavedPromptRPCs(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	changed := make(chan struct{}, 8)
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "saved-prompts"}, client.EventHandlers{
		OnEvent: func(sm protocol.SessionMessage) {
			if sm.Type == protocol.MsgPromptsChangedEvent {
				changed <- struct{}{}
			}
		},
	})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	waitChanged := func() {
		t.Helper()
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal("timed out waiting for prompt.changed")
		}
	}

	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".kaji", "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".kaji", "prompts", "triage.md"), []byte("---\ntitle: Triage\nfields:\n  - name: ticket\n    required: true\n---\nTriage {{ticket}} in {{workspace}}.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Prompts"})
	if err != nil {
		t.Fatal(err)
	}
	wsID := res.Workspace.ID

	if _, err := cl.UpsertPrompt(ctx, protocol.SavedPrompt{Name: "Bad Name", Body: "x"}); err == nil {
		t.Fatal("an invalid name was saved")
	}
	saved, err := cl.UpsertPrompt(ctx, protocol.SavedPrompt{Name: "ship-trunk", Title: "My trunk ship", Body: "Ship {{branch}} my way"})
	if err != nil {
		t.Fatal(err)
	}
	if saved.Scope != protocol.PromptScopeDaemon || !saved.ShadowsBuiltin() {
		t.Fatalf("saved = %+v", saved)
	}
	waitChanged()

	list, err := cl.ListPrompts(ctx, wsID)
	if err != nil {
		t.Fatal(err)
	}
	scopes := map[string]protocol.PromptScope{}
	for _, p := range list.Prompts {
		scopes[p.Name] = p.Scope
	}
	if scopes["triage"] != protocol.PromptScopeRepo || scopes["ship-trunk"] != protocol.PromptScopeDaemon || scopes["review"] != protocol.PromptScopeBuiltin {
		t.Fatalf("scopes = %v", scopes)
	}
	if outside, _ := cl.ListPrompts(ctx, ""); len(outside.Prompts) != len(list.Prompts)-1 {
		t.Fatalf("without a workspace %d prompts, with it %d", len(outside.Prompts), len(list.Prompts))
	}

	if _, err := cl.RenderPrompt(ctx, protocol.PromptRenderRequest{Name: "triage", WorkspaceID: wsID}); err == nil {
		t.Fatal("a render without a required field succeeded")
	}
	out, err := cl.RenderPrompt(ctx, protocol.PromptRenderRequest{Name: "triage", WorkspaceID: wsID, Fields: map[string]string{"ticket": "ENG-7"}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Text != "Triage ENG-7 in Prompts." || out.Scope != protocol.PromptScopeRepo {
		t.Fatalf("render = %+v", out)
	}

	run, err := cl.RunPrompt(ctx, protocol.PromptRunRequest{Name: "triage", WorkspaceID: wsID, NewSession: true, Fields: map[string]string{"ticket": "ENG-8"}, Defaults: protocol.PromptRunSettings{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	if !run.Created || run.Session.WorkspaceID != wsID || run.Session.Provider != "demo" || run.Session.Title != "Triage" || run.Text != "Triage ENG-8 in Prompts." {
		t.Fatalf("run = %+v", run)
	}

	if err := cl.DeletePrompt(ctx, "ship-trunk"); err != nil {
		t.Fatal(err)
	}
	waitChanged()
	if err := cl.DeletePrompt(ctx, "ship-trunk"); err == nil {
		t.Fatal("deleting the built-in prompt itself succeeded")
	}
}

// TestPromptFilesOverRPC sends files along with a prompt, and exports and imports prompts as files.
func TestPromptFilesOverRPC(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	repo := t.TempDir()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Files"})
	if err != nil {
		t.Fatal(err)
	}
	wsID := res.Workspace.ID
	mine := protocol.SavedPrompt{Name: "compare", Title: "Compare shots", Body: "Compare {{shots}} as of {{day}}.", Fields: []protocol.PromptField{
		{Name: "shots", Label: "Screenshots", Type: protocol.PromptFieldImage, Required: true},
		{Name: "day", Type: protocol.PromptFieldDate, Default: protocol.PromptDateToday},
	}, PromptRunSettings: protocol.PromptRunSettings{Provider: "demo"}}
	if _, err := cl.UpsertPrompt(ctx, mine); err != nil {
		t.Fatal(err)
	}
	shot := protocol.AttachmentUploadPath("before.png")
	if err := cl.UploadFile(ctx, repo, shot, "image/png", []byte("png")); err != nil {
		t.Fatal(err)
	}
	fields := map[string]string{"shots": shot, "day": "2026-12-24"}
	out, err := cl.RenderPrompt(ctx, protocol.PromptRenderRequest{Name: "compare", WorkspaceID: wsID, Fields: fields})
	if err != nil || out.Text != "Compare "+shot+" as of 2026-12-24." || len(out.Attachments) != 1 || out.Attachments[0].Name != "before.png" || out.Attachments[0].Type != "image" {
		t.Fatalf("render = %+v, %v", out, err)
	}
	run, err := cl.RunPrompt(ctx, protocol.PromptRunRequest{Name: "compare", WorkspaceID: wsID, NewSession: true, Fields: fields})
	if err != nil {
		t.Fatal(err)
	}
	sent := func(text string) []protocol.SessionAttachment {
		t.Helper()
		for ctx.Err() == nil {
			page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: run.Session.ID, Direction: protocol.TimelineDirectionTail, Limit: 50})
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range page.Rows {
				if r.Item.Type == protocol.TimelineUserMessage && r.Item.Text == text {
					return r.Item.Attachments
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("the session did not get %q", text)
		return nil
	}
	if files := sent(out.Text); len(files) != 1 || files[0].Name != "before.png" {
		t.Fatalf("a new session got %+v", files)
	}
	fields["day"] = "2026-12-25"
	if _, err := cl.RunPrompt(ctx, protocol.PromptRunRequest{Name: "compare", SessionID: run.Session.ID, Fields: fields}); err != nil {
		t.Fatal(err)
	}
	if files := sent("Compare " + shot + " as of 2026-12-25."); len(files) != 1 {
		t.Fatalf("a session got %+v", files)
	}

	file, err := cl.ExportPrompt(ctx, "compare", "")
	if err != nil || file.Name != "compare.md" {
		t.Fatalf("export = %+v, %v", file, err)
	}
	imported := func(replace bool, files ...protocol.PromptFile) protocol.PromptImportResponse {
		t.Helper()
		resp, err := cl.ImportPrompts(ctx, files, replace)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	other := protocol.PromptFile{Name: "Weekly Report.MD", Content: "Report on {{branch}}.\n"}
	if resp := imported(false, file, other, protocol.PromptFile{Name: "review.md", Content: "x"}); !slices.Equal(resp.Conflicts, []string{"compare", "review"}) || len(resp.Prompts) != 0 {
		t.Fatalf("import over what is there = %+v", resp)
	}
	if err := cl.DeletePrompt(ctx, "compare"); err != nil {
		t.Fatal(err)
	}
	resp := imported(false, file, other)
	if len(resp.Prompts) != 2 || resp.Prompts[1].Name != "weekly-report" || resp.Prompts[0].Title != mine.Title || resp.Prompts[0].Body != mine.Body || resp.Prompts[0].Provider != "demo" || !reflect.DeepEqual(resp.Prompts[0].Fields, mine.Fields) {
		t.Fatalf("import = %+v", resp)
	}
	if resp := imported(true, protocol.PromptFile{Name: "compare.md", Content: "Compare."}); len(resp.Prompts) != 1 || resp.Prompts[0].Body != "Compare." {
		t.Fatalf("replace = %+v", resp)
	}
	for _, files := range [][]protocol.PromptFile{
		nil,
		{{Name: "new.md", Content: "Fine."}, {Name: "broken.md", Content: "---\nfields: 3\n---\nx"}},
		{{Name: "new.md", Content: "Fine."}, {Name: "New.md", Content: "Again."}},
		{{Name: "new.md", Content: "Fine."}, {Name: "週報.md", Content: "No name."}},
		{{Name: "new.md", Content: strings.Repeat("x", protocol.PromptFileMaxBytes+1)}},
	} {
		if resp, err := cl.ImportPrompts(ctx, files, false); err == nil {
			t.Errorf("%d files were imported: %+v", len(files), resp)
		}
	}
	if _, err := cl.ExportPrompt(ctx, "new", ""); err == nil {
		t.Fatal("a refused import saved a part of it")
	}
}

func TestSavedPromptPermissions(t *testing.T) {
	viewerPerms, _ := protocol.PresetPermissions(protocol.PresetViewer)
	viewer := newSessionPermissions(viewerPerms)
	if !viewer.allowsInbound(protocol.MsgPromptListReq) || !viewer.allowsInbound(protocol.MsgPromptRenderReq) || !viewer.allowsOutbound(protocol.MsgPromptsChangedEvent) {
		t.Fatal("a viewer lists and renders prompts")
	}
	if viewer.allowsInbound(protocol.MsgPromptRunReq) {
		t.Fatal("a viewer cannot run a prompt")
	}
	operatorPerms, _ := protocol.PresetPermissions(protocol.PresetOperator)
	operator := newSessionPermissions(operatorPerms)
	if !operator.allowsInbound(protocol.MsgPromptRunReq) {
		t.Fatal("an operator runs prompts")
	}
	if operator.allowsInbound(protocol.MsgPromptUpsertReq) || operator.allowsInbound(protocol.MsgPromptImportReq) || operator.allowsInbound(protocol.MsgPromptDeleteReq) {
		t.Fatal("the host-wide library needs daemon.manage to change")
	}
	hub := newSessionPermissions([]protocol.DaemonPermission{protocol.PermHubExecute})
	if !hub.allowsInbound(protocol.MsgPromptRunReq) {
		t.Fatal("hub clients run prompts on sessions")
	}
}
