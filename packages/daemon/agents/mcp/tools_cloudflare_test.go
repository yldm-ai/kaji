//go:build !js

package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/system/providerauth"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type stubCloudflareService struct {
	lastAccount string
	lastZone    string
	lastPurge   bool
	lastFiles   []string
	lastDB      string
	lastSQL     string
}

func (s *stubCloudflareService) CloudflareOverview(_ context.Context, req protocol.CloudflareOverviewRequest) (protocol.CloudflareOverview, error) {
	s.lastAccount = req.AccountID
	return protocol.CloudflareOverview{
		Connected:           true,
		Method:              protocol.ProviderAuthMethodOAuth,
		AccountLabel:        "alex@example.com",
		SelectedAccountID:   "acct-1",
		SelectedAccountName: "Alex Production",
		Accounts: []protocol.CloudflareAccountSummary{
			{ID: "acct-1", Name: "Alex Production"},
		},
		Zones: []protocol.CloudflareZoneSummary{
			{ID: "zone-1", Name: "example.com", Status: "active", Plan: "Pro"},
		},
		Workers: []protocol.CloudflareWorkerSummary{
			{Name: "api-worker"},
		},
		R2Buckets: []protocol.CloudflareR2BucketSummary{
			{Name: "uploads", Location: "WNAM"},
		},
		D1Databases: []protocol.CloudflareD1DatabaseSummary{
			{ID: "db-1", Name: "prod-db", NumTables: 5},
		},
	}, nil
}

func (s *stubCloudflareService) CloudflareListDNSRecords(_ context.Context, zoneIDOrName string) (string, []protocol.CloudflareDNSRecord, error) {
	s.lastZone = zoneIDOrName
	return "example.com", []protocol.CloudflareDNSRecord{
		{ID: "rec-1", Type: "A", Name: "example.com", Content: "203.0.113.10", Proxied: true, TTL: 1},
	}, nil
}

func (s *stubCloudflareService) CloudflarePurgeCache(_ context.Context, zoneIDOrName string, everything bool, files []string) (providerauth.CloudflarePurgeResult, error) {
	s.lastZone = zoneIDOrName
	s.lastPurge = everything
	s.lastFiles = append([]string(nil), files...)
	return providerauth.CloudflarePurgeResult{ZoneID: "zone-1", PurgedAll: everything, FilesCount: len(files), Files: files}, nil
}

func (s *stubCloudflareService) CloudflareQueryD1(_ context.Context, accountID, databaseIDOrName, sql string) (providerauth.CloudflareD1QueryResult, error) {
	s.lastAccount = accountID
	s.lastDB = databaseIDOrName
	s.lastSQL = sql
	return providerauth.CloudflareD1QueryResult{
		Success: true,
		Rows:    []map[string]any{{"name": "users"}},
	}, nil
}

func TestCloudflareTools(t *testing.T) {
	stub := &stubCloudflareService{}
	srv, _, _ := newTestServer(t, protocol.DaemonConfig{})
	srv.deps.Cloudflare = stub
	cs := connect(t, srv, "")

	var ov protocol.CloudflareOverview
	call(t, cs, "cloudflare_status", map[string]any{"accountId": "acct-1"}, &ov)
	if !ov.Connected || ov.SelectedAccountName != "Alex Production" || len(ov.Zones) != 1 || len(ov.Workers) != 1 || len(ov.R2Buckets) != 1 || len(ov.D1Databases) != 1 {
		t.Fatalf("unexpected cloudflare_status result: %+v", ov)
	}

	var dnsOut struct {
		Zone    string                         `json:"zone"`
		Count   int                            `json:"count"`
		Records []protocol.CloudflareDNSRecord `json:"records"`
	}
	call(t, cs, "cloudflare_dns_records", map[string]any{"zone": "example.com"}, &dnsOut)
	if dnsOut.Zone != "example.com" || dnsOut.Count != 1 || dnsOut.Records[0].Type != "A" {
		t.Fatalf("unexpected cloudflare_dns_records result: %+v", dnsOut)
	}

	var purgeOut providerauth.CloudflarePurgeResult
	call(t, cs, "cloudflare_purge_cache", map[string]any{"zone": "example.com", "everything": true}, &purgeOut)
	if !purgeOut.PurgedAll || !stub.lastPurge {
		t.Fatalf("unexpected cloudflare_purge_cache result: %+v", purgeOut)
	}

	var d1Out providerauth.CloudflareD1QueryResult
	call(t, cs, "cloudflare_d1_query", map[string]any{"database": "prod-db", "sql": "SELECT name FROM sqlite_master"}, &d1Out)
	if !d1Out.Success || len(d1Out.Rows) != 1 || stub.lastSQL != "SELECT name FROM sqlite_master" {
		t.Fatalf("unexpected cloudflare_d1_query result: %+v", d1Out)
	}

	// Read-only principal can inspect Cloudflare status and DNS, but cannot purge cache or run D1 SQL.
	readOnly := connectPrincipal(t, srv, protocol.AccessPrincipal{
		ID:          "reader",
		Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceRead},
	})
	call(t, readOnly, "cloudflare_status", map[string]any{}, &ov)
	if msg := callErr(t, readOnly, "cloudflare_purge_cache", map[string]any{"zone": "example.com", "everything": true}); !strings.Contains(msg, "unknown tool") && !strings.Contains(msg, "permission denied") {
		t.Fatalf("expected read-only principal to be denied cloudflare_purge_cache, got %q", msg)
	}
}
