package protocol

import "testing"

func BenchmarkPass10ValidateBrowserCommand_Click(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cmd := BrowserAutomationCommand{
			Command:   BrowserCmdClick,
			BrowserID: "550e8400-e29b-41d4-a716-446655440000",
			Ref:       "@e42",
			Button:    "left",
			Modifiers: []string{"Shift", "Meta"},
		}
		if err := ValidateBrowserCommand(&cmd); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass10ValidateBrowserCommand_Navigate(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cmd := BrowserAutomationCommand{
			Command:   BrowserCmdNavigate,
			BrowserID: "1798365600123-abcdef01",
			URL:       "https://docs.example.com/guide/performance?tab=go",
		}
		if err := ValidateBrowserCommand(&cmd); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass10NodeCredentialsResolve(b *testing.B) {
	cfg := NodeCredentialsConfig{
		Enabled: new(true),
		GitHub:  CloudGitHubDeployKey,
		Repos:   []string{"yldm-ai/kaji", "yldm-ai/nsgo", "yldm-ai/relay"},
		Tools: []NodeToolCredential{
			{Name: "npm-private", File: ".npmrc", Issue: "issue-npm", Revoke: "revoke-npm"},
			{Name: "cargo-reg", File: ".cargo/credentials.toml", Issue: "issue-cargo", Revoke: "revoke-cargo"},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := cfg.Resolve(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass10PlacementReasonText(b *testing.B) {
	cpu := 86.4
	mem := 72.1
	disk := uint64(48) << 30
	load := &HostLoad{
		Cores:         12,
		CPUPercent:    &cpu,
		MemoryPercent: &mem,
		DiskFree:      &disk,
		Reserved:      1,
		Caps: PlacementConfig{
			MaxSessions:      8,
			MaxCPUPercent:    80,
			MaxMemoryPercent: 85,
			MinFreeDiskGB:    10,
			Labels:           map[string]string{"os": "darwin", "arch": "arm64", "gpu": "apple"},
			Taints:           []string{"ci=only", "spot=true"},
		},
	}
	rules := HostRules{
		NodeSelector: map[string]string{"os": "darwin", "arch": "arm64"},
		Tolerations:  []string{"ci=only", "spot=true"},
	}
	reasons := []string{PlacementNoSlot, PlacementCPU, PlacementSessions, PlacementOffline}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if s := PlacementReasonText(reasons[i&3], load, rules); s == "" {
			b.Fatal("empty")
		}
	}
}

func TestPass10BrowserValidatorsParity(t *testing.T) {
	validIDs := []string{
		"550e8400-e29b-41d4-a716-446655440000",
		"550E8400-E29B-41D4-B716-446655440000",
		"1798365600123-abcdef01",
		"17983656001234-ABCDEF",
	}
	for _, id := range validIDs {
		if !IsBrowserID(id) {
			t.Errorf("IsBrowserID(%q) = false, want true", id)
		}
	}
	invalidIDs := []string{
		"",
		"550e8400-e29b-31d4-a716-446655440000", // version 3
		"550e8400-e29b-41d4-c716-446655440000", // variant c
		"550e8400-e29b-41d4-a716-44665544000g", // non-hex
		"179836560012-abc",                     // 12 digits
		"1798365600123-",                       // empty hex
		"1798365600123-xyz",                    // non-hex
	}
	for _, id := range invalidIDs {
		if IsBrowserID(id) {
			t.Errorf("IsBrowserID(%q) = true, want false", id)
		}
	}
	for _, ref := range []string{"@e0", "@e1", "@e9999"} {
		if !IsBrowserRef(ref) {
			t.Errorf("IsBrowserRef(%q) = false, want true", ref)
		}
	}
	for _, ref := range []string{"", "@e", "@e1a", "e1", "@E1"} {
		if IsBrowserRef(ref) {
			t.Errorf("IsBrowserRef(%q) = true, want false", ref)
		}
	}
	if got := NormalizeBrowserHTTPURL("example.com/a"); got != "http://example.com/a" {
		t.Errorf("NormalizeBrowserHTTPURL = %q", got)
	}
	if got := NormalizeBrowserHTTPURL("HTTPS://example.com/a"); got != "HTTPS://example.com/a" {
		t.Errorf("NormalizeBrowserHTTPURL(HTTPS) = %q", got)
	}
	for _, bad := range []string{"", "ftp://example.com", "javascript://alert(1)", "example.com /bad", "a+b.c-1://host"} {
		if got := NormalizeBrowserHTTPURL(bad); got != "" {
			t.Errorf("NormalizeBrowserHTTPURL(%q) = %q, want empty", bad, got)
		}
	}
	for _, name := range BrowserAutomationCommandNames {
		if !isBrowserCommandKnown(name) {
			t.Errorf("isBrowserCommandKnown(%q) = false, want true", name)
		}
	}
}

func TestPass10NodeCredentialsResolveParity(t *testing.T) {
	if _, err := (NodeCredentialsConfig{
		Repos: []string{"yldm-ai/kaji", "YLDM-AI/KAJI", "bad/repo/extra"},
		Tools: []NodeToolCredential{
			{Name: "a", File: ".npmrc", Issue: "i", Revoke: "r"},
			{Name: "-bad", File: ".bad", Issue: "i", Revoke: "r"},
			{Name: "tool-1234567890123456", File: ".tool", Issue: "i", Revoke: "r"}, // 21 chars
		},
	}).Resolve(); err == nil {
		t.Fatal("expected error for invalid repo and tools")
	}
	got, err := (NodeCredentialsConfig{
		Repos: []string{"yldm-ai/kaji", "YLDM-AI/KAJI"},
		Tools: []NodeToolCredential{
			{Name: "a0-valid-tool-123456", File: ".npmrc", Issue: "i", Revoke: "r"}, // 20 chars
		},
	}).Resolve()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Repos) != 1 || got.Repos[0] != "yldm-ai/kaji" {
		t.Fatalf("unexpected repos: %v", got.Repos)
	}
}

func TestPass10PlacementReasonTextParity(t *testing.T) {
	cpu := 79.4
	mem := 91.6
	disk := uint64(8) << 30
	load1 := 15.6
	l := &HostLoad{
		Cores:         8,
		CPUPercent:    &cpu,
		MemoryPercent: &mem,
		DiskFree:      &disk,
		Reserved:      2,
		Caps: PlacementConfig{
			MaxSessions:      6,
			MaxCPUPercent:    80,
			MaxMemoryPercent: 85,
			MinFreeDiskGB:    10,
			Labels:           map[string]string{"os": "darwin"},
			Taints:           []string{"gpu=dedicated"},
		},
	}
	rulesLabel := HostRules{NodeSelector: map[string]string{"gpu": "yes"}}
	rulesTaint := HostRules{NodeSelector: map[string]string{"os": "darwin"}}
	cases := []struct {
		reason string
		rules  HostRules
		want   string
	}{
		{PlacementLabels, rulesLabel, "lacks the label gpu=yes"},
		{PlacementTaint, rulesTaint, "has the taint gpu=dedicated, which the work does not tolerate"},
		{PlacementSessions, rulesLabel, "runs 6 sessions, its cap"},
		{PlacementCPU, rulesLabel, "CPU is 79% used and its cap is 80%, which it reached a moment ago"},
		{PlacementMemory, rulesLabel, "memory is 92% used and its cap is 85%"},
		{PlacementDisk, rulesLabel, "8 GB of disk space is free, and 10 GB must stay free"},
		{PlacementNoSlot, rulesLabel, "has no free slot: what is left below its caps is too little for one more session (CPU 79% of 80%, memory 92% of 85%, 8 GB of disk space free, of which 10 GB must stay free, 2 about to start)"},
	}
	for _, tc := range cases {
		if got := PlacementReasonText(tc.reason, l, tc.rules); got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.reason, got, tc.want)
		}
	}
	l2 := *l
	l2.Load1 = &load1
	l2.CPUFromLoad = true
	if got, want := PlacementReasonText(PlacementNoSlot, &l2, rulesLabel), "has no free slot: its load average is 16 on 8 cores"; got != want {
		t.Errorf("load average:\n got %q\nwant %q", got, want)
	}
}
