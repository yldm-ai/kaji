//go:build !js

package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func setupPass12Store(b *testing.B) *Store {
	b.Helper()
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

	for i := range 12 {
		if _, err := st.SaveSavedPrompt(protocol.SavedPrompt{
			Name:        fmt.Sprintf("prompt-%02d", i),
			Title:       fmt.Sprintf("Saved Prompt %d", i),
			Description: "Reusable workflow prompt",
			Body:        "Inspect {{branch}} and summarize changes in {{selection}}.",
			Fields: []protocol.PromptField{
				{Name: "scope", Type: protocol.PromptFieldText, Default: "all"},
			},
		}); err != nil {
			b.Fatal(err)
		}
	}

	for i := range 16 {
		if _, err := st.SaveReviewNote(protocol.ReviewNote{
			ID:          fmt.Sprintf("note-%02d", i),
			WorkspaceID: "ws-pass12-1",
			File:        fmt.Sprintf("packages/daemon/server/file_%d.go", i),
			Side:        protocol.ReviewNoteSideNew,
			StartLine:   10 + i,
			EndLine:     15 + i,
			Body:        "Verify lock ordering and zero-alloc fast path.",
			CreatedAt:   now.Add(time.Duration(i) * time.Second),
		}); err != nil {
			b.Fatal(err)
		}
	}

	if err := st.SaveSessionLaunchConfig("se-pass12-1", SessionLaunchConfig{
		SystemPrompt:    "Follow repository conventions strictly.",
		InjectKajiTools: true,
		McpServers: map[string]protocol.McpServerConfig{
			"docs": {
				Type:    "stdio",
				Command: "npx",
				Args:    []string{"-y", "@modelcontextprotocol/server-docs"},
				Env:     map[string]string{"LOG_LEVEL": "warn"},
			},
		},
	}); err != nil {
		b.Fatal(err)
	}

	for i := range 8 {
		if err := st.CreatePrincipal(protocol.AccessPrincipal{
			ID:          fmt.Sprintf("princ-%02d", i),
			Name:        fmt.Sprintf("Device %d", i),
			ClientType:  protocol.ClientDesktop,
			Permissions: []protocol.DaemonPermission{protocol.PermDaemonRead, protocol.PermWorkspaceRead},
			CreatedAt:   now.Add(time.Duration(i) * time.Minute),
		}, fmt.Sprintf("kji_dev_pass12_token_%02d", i)); err != nil {
			b.Fatal(err)
		}
	}

	for i := range 10 {
		if _, err := st.SaveLabel(protocol.WorkspaceLabel{
			ID:    fmt.Sprintf("lbl-%02d", i),
			Name:  fmt.Sprintf("Label %02d", i),
			Color: "blue",
		}); err != nil {
			b.Fatal(err)
		}
	}

	for i := range 6 {
		if _, err := st.SaveProfile(protocol.SessionProfile{
			ID:       fmt.Sprintf("prof-%02d", i),
			Name:     fmt.Sprintf("Profile %02d", i),
			Provider: "claude",
			Model:    "claude-opus-4-6",
			Skills:   []string{"skill-a", "skill-b"},
		}); err != nil {
			b.Fatal(err)
		}
	}

	if err := st.SavePluginSettings("plugin-pass12", map[string]any{
		"enabled":  true,
		"endpoint": "https://example.invalid/api",
		"retries":  3,
	}); err != nil {
		b.Fatal(err)
	}

	return st
}

func BenchmarkPass12StoreListSavedPrompts(b *testing.B) {
	st := setupPass12Store(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListSavedPrompts()
		if err != nil || len(list) != 12 {
			b.Fatalf("unexpected: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkPass12StoreListReviewNotes(b *testing.B) {
	st := setupPass12Store(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListReviewNotes("ws-pass12-1")
		if err != nil || len(list) != 16 {
			b.Fatalf("unexpected: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkPass12StoreGetReviewNote(b *testing.B) {
	st := setupPass12Store(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		n, ok, err := st.GetReviewNote("note-03")
		if err != nil || !ok || n.ID != "note-03" {
			b.Fatalf("unexpected: %+v %v %v", n, ok, err)
		}
	}
}

func BenchmarkPass12StoreGetSessionLaunchConfig(b *testing.B) {
	st := setupPass12Store(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cfg, ok, err := st.GetSessionLaunchConfig("se-pass12-1")
		if err != nil || !ok || !cfg.InjectKajiTools {
			b.Fatalf("unexpected: %+v %v %v", cfg, ok, err)
		}
	}
}

func BenchmarkPass12StoreGetPrincipal(b *testing.B) {
	st := setupPass12Store(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, ok, err := st.GetPrincipal("princ-02")
		if err != nil || !ok || p.ID != "princ-02" {
			b.Fatalf("unexpected: %+v %v %v", p, ok, err)
		}
	}
}

func BenchmarkPass12StoreListPrincipals(b *testing.B) {
	st := setupPass12Store(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListPrincipals()
		if err != nil || len(list) != 8 {
			b.Fatalf("unexpected: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkPass12StoreListSavedPrompts_Uncached(b *testing.B) {
	st := setupPass12Store(b)
	st.cache = nil
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListSavedPrompts()
		if err != nil || len(list) != 12 {
			b.Fatalf("unexpected: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkPass12StoreListReviewNotes_Uncached(b *testing.B) {
	st := setupPass12Store(b)
	st.cache = nil
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListReviewNotes("ws-pass12-1")
		if err != nil || len(list) != 16 {
			b.Fatalf("unexpected: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkPass12StoreGetReviewNote_Uncached(b *testing.B) {
	st := setupPass12Store(b)
	st.cache = nil
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		n, ok, err := st.GetReviewNote("note-03")
		if err != nil || !ok || n.ID != "note-03" {
			b.Fatalf("unexpected: %+v %v %v", n, ok, err)
		}
	}
}

func BenchmarkPass12StoreGetSessionLaunchConfig_Uncached(b *testing.B) {
	st := setupPass12Store(b)
	st.cache = nil
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cfg, ok, err := st.GetSessionLaunchConfig("se-pass12-1")
		if err != nil || !ok || !cfg.InjectKajiTools {
			b.Fatalf("unexpected: %+v %v %v", cfg, ok, err)
		}
	}
}

func BenchmarkPass12StoreGetPrincipal_Uncached(b *testing.B) {
	st := setupPass12Store(b)
	st.cache = nil
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, ok, err := st.GetPrincipal("princ-02")
		if err != nil || !ok || p.ID != "princ-02" {
			b.Fatalf("unexpected: %+v %v %v", p, ok, err)
		}
	}
}

func BenchmarkPass12StoreListPrincipals_Uncached(b *testing.B) {
	st := setupPass12Store(b)
	st.cache = nil
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListPrincipals()
		if err != nil || len(list) != 8 {
			b.Fatalf("unexpected: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkPass12StoreListLabels(b *testing.B) {
	st := setupPass12Store(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListLabels()
		if err != nil || len(list) != 10 {
			b.Fatalf("unexpected: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkPass12StoreListLabels_Uncached(b *testing.B) {
	st := setupPass12Store(b)
	st.cache = nil
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListLabels()
		if err != nil || len(list) != 10 {
			b.Fatalf("unexpected: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkPass12StoreListProfiles(b *testing.B) {
	st := setupPass12Store(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListProfiles()
		if err != nil || len(list) != 6 {
			b.Fatalf("unexpected: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkPass12StoreListProfiles_Uncached(b *testing.B) {
	st := setupPass12Store(b)
	st.cache = nil
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListProfiles()
		if err != nil || len(list) != 6 {
			b.Fatalf("unexpected: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkPass12StoreGetPluginSettings(b *testing.B) {
	st := setupPass12Store(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m, err := st.GetPluginSettings("plugin-pass12")
		if err != nil || len(m) != 3 {
			b.Fatalf("unexpected: %v err=%v", m, err)
		}
	}
}

func BenchmarkPass12StoreGetPluginSettings_Uncached(b *testing.B) {
	st := setupPass12Store(b)
	st.cache = nil
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m, err := st.GetPluginSettings("plugin-pass12")
		if err != nil || len(m) != 3 {
			b.Fatalf("unexpected: %v err=%v", m, err)
		}
	}
}

func TestPass12StoreCachesIsolationAndInvalidation(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	// SavedPrompts: cache hit, clone isolation, and save/delete invalidation.
	if _, err := st.SaveSavedPrompt(protocol.SavedPrompt{
		Name:   "audit",
		Body:   "Check {{selection}}",
		Fields: []protocol.PromptField{{Name: "mode", Type: protocol.PromptFieldSelect, Options: []string{"fast", "deep"}}},
	}); err != nil {
		t.Fatal(err)
	}
	prompts1, err := st.ListSavedPrompts()
	if err != nil || len(prompts1) != 1 {
		t.Fatalf("ListSavedPrompts = %v, %v", prompts1, err)
	}
	prompts1[0].Fields[0].Options[0] = "mutated"
	prompts2, err := st.ListSavedPrompts()
	if err != nil || prompts2[0].Fields[0].Options[0] != "fast" {
		t.Fatalf("saved prompt cache leaked mutation: %+v", prompts2)
	}
	if ok, err := st.DeleteSavedPrompt("audit"); err != nil || !ok {
		t.Fatalf("DeleteSavedPrompt = %v, %v", ok, err)
	}
	if prompts3, err := st.ListSavedPrompts(); err != nil || len(prompts3) != 0 {
		t.Fatalf("expected empty prompts after delete, got %v, %v", prompts3, err)
	}

	// ReviewNotes: cache hit, clone isolation, delete, and DeleteWorkspace invalidation.
	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-n1", Title: "ws", Cwd: "/tmp/ws-n1", Kind: protocol.WorkspaceKindDirectory}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveReviewNote(protocol.ReviewNote{ID: "rn-1", WorkspaceID: "ws-n1", File: "a.go", StartLine: 1, EndLine: 2, Body: "note 1"}); err != nil {
		t.Fatal(err)
	}
	notes1, err := st.ListReviewNotes("ws-n1")
	if err != nil || len(notes1) != 1 || notes1[0].Body != "note 1" {
		t.Fatalf("ListReviewNotes = %v, %v", notes1, err)
	}
	notes1[0].Body = "mutated"
	notes2, err := st.ListReviewNotes("ws-n1")
	if err != nil || notes2[0].Body != "note 1" {
		t.Fatalf("review notes cache leaked mutation: %+v", notes2)
	}
	if n, ok, err := st.GetReviewNote("rn-1"); err != nil || !ok || n.Body != "note 1" {
		t.Fatalf("GetReviewNote = %+v %v %v", n, ok, err)
	}
	if err := st.DeleteWorkspace("ws-n1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.GetReviewNote("rn-1"); err != nil || ok {
		t.Fatalf("expected review note cleared after DeleteWorkspace, got ok=%v err=%v", ok, err)
	}
	if notes3, err := st.ListReviewNotes("ws-n1"); err != nil || len(notes3) != 0 {
		t.Fatalf("expected empty review notes after DeleteWorkspace, got %v, %v", notes3, err)
	}

	// SessionLaunchConfig: cache hit, negative cache, deep clone isolation, invalidation.
	if _, ok, err := st.GetSessionLaunchConfig("se-missing"); err != nil || ok {
		t.Fatalf("expected missing launch config, got ok=%v err=%v", ok, err)
	}
	if err := st.SaveSessionLaunchConfig("se-missing", SessionLaunchConfig{
		SystemPrompt: "hi",
		McpServers:   map[string]protocol.McpServerConfig{"s": {Args: []string{"a"}, Env: map[string]string{"K": "V"}}},
	}); err != nil {
		t.Fatal(err)
	}
	cfg1, ok, err := st.GetSessionLaunchConfig("se-missing")
	if err != nil || !ok || cfg1.McpServers["s"].Env["K"] != "V" {
		t.Fatalf("GetSessionLaunchConfig = %+v %v %v", cfg1, ok, err)
	}
	cfg1.McpServers["s"].Args[0] = "mutated"
	cfg1.McpServers["s"].Env["K"] = "mutated"
	cfg2, ok, err := st.GetSessionLaunchConfig("se-missing")
	if err != nil || !ok || cfg2.McpServers["s"].Args[0] != "a" || cfg2.McpServers["s"].Env["K"] != "V" {
		t.Fatalf("launch config cache leaked mutation: %+v", cfg2)
	}
	if err := st.DeleteSessionLaunchConfig("se-missing"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.GetSessionLaunchConfig("se-missing"); err != nil || ok {
		t.Fatalf("expected launch config deleted, got ok=%v err=%v", ok, err)
	}

	// Principals: GetPrincipal/ListPrincipals cache, clone isolation, SavePrincipal/RevokePrincipal invalidation.
	now := time.Now().UTC().Truncate(time.Millisecond)
	p := protocol.AccessPrincipal{
		ID:          "pr-1",
		Name:        "Mac",
		Permissions: []protocol.DaemonPermission{protocol.PermDaemonRead},
		CreatedAt:   now,
	}
	if err := st.CreatePrincipal(p, "kji_dev_tok_1"); err != nil {
		t.Fatal(err)
	}
	gotP, ok, err := st.GetPrincipal("pr-1")
	if err != nil || !ok || gotP.Name != "Mac" {
		t.Fatalf("GetPrincipal = %+v %v %v", gotP, ok, err)
	}
	gotP.Permissions[0] = protocol.PermDaemonManage
	listP, err := st.ListPrincipals()
	if err != nil || len(listP) != 1 || listP[0].Permissions[0] != protocol.PermDaemonRead {
		t.Fatalf("principal cache leaked mutation: %+v", listP)
	}
	p.Name = "Mac Updated"
	if err := st.SavePrincipal(p); err != nil {
		t.Fatal(err)
	}
	if gotP2, ok, err := st.GetPrincipal("pr-1"); err != nil || !ok || gotP2.Name != "Mac Updated" {
		t.Fatalf("GetPrincipal after SavePrincipal = %+v %v %v", gotP2, ok, err)
	}
	if revoked, err := st.RevokePrincipal("pr-1"); err != nil || !revoked {
		t.Fatalf("RevokePrincipal = %v %v", revoked, err)
	}
	if _, ok, err := st.GetPrincipal("pr-1"); err != nil || ok {
		t.Fatalf("expected principal gone after revoke, got ok=%v err=%v", ok, err)
	}
	if listP2, err := st.ListPrincipals(); err != nil || len(listP2) != 0 {
		t.Fatalf("expected empty principal list after revoke, got %v %v", listP2, err)
	}

	// WorkspaceLabels: cache hit, clone isolation, SaveLabel/DeleteLabel invalidation.
	if _, err := st.SaveLabel(protocol.WorkspaceLabel{ID: "lbl-1", Name: "Bug", Color: "red"}); err != nil {
		t.Fatal(err)
	}
	labels1, err := st.ListLabels()
	if err != nil || len(labels1) != 1 || labels1[0].Name != "Bug" {
		t.Fatalf("ListLabels = %v %v", labels1, err)
	}
	labels1[0].Name = "Mutated"
	labels2, err := st.ListLabels()
	if err != nil || labels2[0].Name != "Bug" {
		t.Fatalf("labels cache leaked mutation: %+v", labels2)
	}
	if err := st.DeleteLabel("lbl-1"); err != nil {
		t.Fatal(err)
	}
	if labels3, err := st.ListLabels(); err != nil || len(labels3) != 0 {
		t.Fatalf("expected empty labels after delete, got %v %v", labels3, err)
	}

	// SessionProfiles: cache hit, clone isolation, SaveProfile/DeleteProfile invalidation.
	if _, err := st.SaveProfile(protocol.SessionProfile{ID: "p-1", Name: "Fast", Provider: "claude", Skills: []string{"s1"}}); err != nil {
		t.Fatal(err)
	}
	profs1, err := st.ListProfiles()
	if err != nil || len(profs1) != 1 || profs1[0].Skills[0] != "s1" {
		t.Fatalf("ListProfiles = %v %v", profs1, err)
	}
	profs1[0].Skills[0] = "mutated"
	profs2, err := st.ListProfiles()
	if err != nil || profs2[0].Skills[0] != "s1" {
		t.Fatalf("profiles cache leaked mutation: %+v", profs2)
	}
	if err := st.DeleteProfile("p-1"); err != nil {
		t.Fatal(err)
	}
	if profs3, err := st.ListProfiles(); err != nil || len(profs3) != 0 {
		t.Fatalf("expected empty profiles after delete, got %v %v", profs3, err)
	}

	// PluginSettings: negative cache, hit isolation, SavePluginSettings invalidation.
	if empty, err := st.GetPluginSettings("pl-1"); err != nil || len(empty) != 0 {
		t.Fatalf("GetPluginSettings missing = %v %v", empty, err)
	}
	if err := st.SavePluginSettings("pl-1", map[string]any{"k": "v"}); err != nil {
		t.Fatal(err)
	}
	ps1, err := st.GetPluginSettings("pl-1")
	if err != nil || ps1["k"] != "v" {
		t.Fatalf("GetPluginSettings = %v %v", ps1, err)
	}
	ps1["k"] = "mutated"
	ps2, err := st.GetPluginSettings("pl-1")
	if err != nil || ps2["k"] != "v" {
		t.Fatalf("plugin settings cache leaked mutation: %+v", ps2)
	}
}
