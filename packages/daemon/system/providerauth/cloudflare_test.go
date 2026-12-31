//go:build !js

package providerauth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCloudflareOverviewAndAgentActions(t *testing.T) {
	var purgedPayload map[string]any
	var d1SQL string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cf-live-tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/user/tokens/verify":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": map[string]any{"status": "active"}})
		case r.URL.Path == "/user":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": map[string]any{"email": "owner@example.com"}})
		case r.URL.Path == "/accounts":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result":  []map[string]any{{"id": "acct-1", "name": "Kaji Studio"}},
			})
		case r.URL.Path == "/zones":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result": []map[string]any{
					{"id": "zone-1", "name": "kaji.dev", "status": "active", "plan": map[string]any{"name": "Pro"}},
					{"id": "zone-2", "name": "staging.kaji.dev", "status": "pending", "plan": map[string]any{"name": "Free"}},
				},
			})
		case r.URL.Path == "/accounts/acct-1/workers/scripts":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result": []map[string]any{
					{"id": "api-edge", "modified_on": "2026-12-29T18:00:00Z", "usage_model": "standard"},
				},
			})
		case r.URL.Path == "/accounts/acct-1/r2/buckets":
			// Simulate R2 permission missing to verify partial resilience.
			if r.Header.Get("X-Deny-R2") == "1" {
				http.Error(w, `{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`, http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result": map[string]any{
					"buckets": []map[string]any{
						{"name": "kaji-uploads", "creation_date": "2026-11-01T00:00:00Z", "location": "WNAM"},
					},
				},
			})
		case r.URL.Path == "/accounts/acct-1/d1/database":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result": []map[string]any{
					{"uuid": "db-1", "name": "kaji-prod", "num_tables": 8, "file_size": 245760, "created_at": "2026-10-12T00:00:00Z"},
				},
			})
		case r.URL.Path == "/zones/zone-1/dns_records":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result": []map[string]any{
					{"id": "rec-1", "type": "A", "name": "kaji.dev", "content": "198.51.100.10", "ttl": 1, "proxied": true},
				},
			})
		case r.URL.Path == "/zones/zone-1/purge_cache":
			_ = json.NewDecoder(r.Body).Decode(&purgedPayload)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": map[string]any{"id": "zone-1"}})
		case r.URL.Path == "/accounts/acct-1/d1/database/db-1/query":
			var body struct {
				SQL string `json:"sql"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			d1SQL = body.SQL
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result": []map[string]any{
					{
						"success": true,
						"results": []map[string]any{{"name": "sessions"}},
						"meta":    map[string]any{"rows_read": 1},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := New(Options{
		Store:      newMemStore(),
		HTTPClient: srv.Client(),
		Endpoints: map[string]ProviderEndpoints{
			protocol.ProviderAuthCloudflare: {
				AuthURL:  srv.URL + "/auth",
				TokenURL: srv.URL + "/token",
				APIURL:   srv.URL,
			},
		},
	})

	ctx := context.Background()
	if _, err := svc.SaveToken(ctx, protocol.ProviderAuthSaveTokenRequest{
		Provider: protocol.ProviderAuthCloudflare,
		Token:    "cf-live-tok",
	}); err != nil {
		t.Fatalf("SaveToken: %v", err)
	}

	ov, err := svc.CloudflareOverview(ctx, protocol.CloudflareOverviewRequest{})
	if err != nil {
		t.Fatalf("CloudflareOverview: %v", err)
	}
	if !ov.Connected || ov.SelectedAccountID != "acct-1" || ov.SelectedAccountName != "Kaji Studio" {
		t.Fatalf("unexpected overview account: %+v", ov)
	}
	if len(ov.Zones) != 2 || ov.Zones[0].Name != "kaji.dev" {
		t.Fatalf("unexpected zones: %+v", ov.Zones)
	}
	if len(ov.Workers) != 1 || ov.Workers[0].Name != "api-edge" {
		t.Fatalf("unexpected workers: %+v", ov.Workers)
	}
	if len(ov.R2Buckets) != 1 || ov.R2Buckets[0].Name != "kaji-uploads" {
		t.Fatalf("unexpected r2 buckets: %+v", ov.R2Buckets)
	}
	if len(ov.D1Databases) != 1 || ov.D1Databases[0].Name != "kaji-prod" || ov.D1Databases[0].NumTables != 8 {
		t.Fatalf("unexpected d1 databases: %+v", ov.D1Databases)
	}
	if len(ov.AgentActions) < 4 {
		t.Fatalf("expected agent actions, got %+v", ov.AgentActions)
	}

	zoneName, recs, err := svc.CloudflareListDNSRecords(ctx, "kaji.dev")
	if err != nil {
		t.Fatalf("CloudflareListDNSRecords: %v", err)
	}
	if zoneName != "kaji.dev" || len(recs) != 1 || recs[0].Type != "A" {
		t.Fatalf("unexpected dns records: zone=%q recs=%+v", zoneName, recs)
	}

	purged, err := svc.CloudflarePurgeCache(ctx, "kaji.dev", false, []string{"https://kaji.dev/"})
	if err != nil {
		t.Fatalf("CloudflarePurgeCache: %v", err)
	}
	if purged.ZoneID != "zone-1" || purged.FilesCount != 1 {
		t.Fatalf("unexpected purge result: %+v", purged)
	}
	if _, ok := purgedPayload["files"]; !ok {
		t.Fatalf("expected files payload, got %+v", purgedPayload)
	}

	// Without URLs it does not empty the cache of the whole domain unless that was asked for.
	purgedPayload = nil
	if _, err := svc.CloudflarePurgeCache(ctx, "kaji.dev", false, []string{" "}); err == nil || purgedPayload != nil {
		t.Fatalf("a purge that names nothing: err %v, payload %+v", err, purgedPayload)
	}
	if purged, err = svc.CloudflarePurgeCache(ctx, "kaji.dev", true, nil); err != nil || !purged.PurgedAll || purgedPayload["purge_everything"] != true {
		t.Fatalf("a purge of everything: %+v, %v, payload %+v", purged, err, purgedPayload)
	}

	qres, err := svc.CloudflareQueryD1(ctx, "", "kaji-prod", "SELECT name FROM sqlite_master WHERE type='table'")
	if err != nil {
		t.Fatalf("CloudflareQueryD1: %v", err)
	}
	if !qres.Success || len(qres.Rows) != 1 || !strings.Contains(d1SQL, "sqlite_master") {
		t.Fatalf("unexpected D1 query result: %+v sql=%q", qres, d1SQL)
	}
}

// TestCloudflareBeyondTheFirstPage looks up a domain that the overview does not list, and all of its records.
func TestCloudflareBeyondTheFirstPage(t *testing.T) {
	const records = 230
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var result any = []any{}
		info := map[string]any{}
		switch r.URL.Path {
		case "/user":
			result = map[string]any{"email": "owner@example.com"}
		case "/accounts":
			result = []map[string]any{{"id": "acct-1", "name": "First"}, {"id": "acct-2", "name": "Second"}}
		case "/zones":
			if r.URL.Query().Get("name") == "far.example" {
				result = []map[string]any{{"id": "zone-far", "name": "far.example"}}
			}
		case "/zones/zone-far/dns_records":
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			page = max(page, 1)
			list := []map[string]any{}
			for i := (page - 1) * 100; i < min(page*100, records); i++ {
				list = append(list, map[string]any{"id": fmt.Sprint("rec-", i), "type": "A"})
			}
			result, info = list, map[string]any{"page": page, "per_page": 100, "total_pages": 3, "total_count": records}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": result, "result_info": info})
	}))
	t.Cleanup(srv.Close)
	svc := New(Options{Store: newMemStore(), HTTPClient: srv.Client(), Endpoints: map[string]ProviderEndpoints{protocol.ProviderAuthCloudflare: {APIURL: srv.URL}}})
	if err := svc.save(storedCredential{Provider: protocol.ProviderAuthCloudflare, Method: protocol.ProviderAuthMethodToken, AccessToken: "tok"}); err != nil {
		t.Fatal(err)
	}
	zone, got, err := svc.CloudflareListDNSRecords(t.Context(), "Far.example")
	if err != nil || zone != "far.example" {
		t.Fatalf("zone %q, %v", zone, err)
	}
	if len(got) != records || got[records-1].ID != fmt.Sprint("rec-", records-1) {
		t.Errorf("%d records, want %d", len(got), records)
	}
	if _, _, err := svc.CloudflareListDNSRecords(t.Context(), "unknown.example"); err == nil || !strings.Contains(err.Error(), "was not found") {
		t.Errorf("an unknown domain: %v", err)
	}
}

// TestCloudflareOverviewListsEveryPage has more accounts, domains and databases than one page of Cloudflare holds.
func TestCloudflareOverviewListsEveryPage(t *testing.T) {
	const total = 120
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var result any = []any{}
		info := map[string]any{}
		switch r.URL.Path {
		case "/user":
			result = map[string]any{"email": "owner@example.com"}
		case "/accounts", "/zones", "/accounts/item-0/d1/database":
			size, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			page, size = max(page, 1), min(max(size, 1), 50)
			list := []map[string]any{}
			for i := (page - 1) * size; i < min(page*size, total); i++ {
				id := fmt.Sprint("item-", i)
				list = append(list, map[string]any{"id": id, "uuid": id, "name": id})
			}
			result, info = list, map[string]any{"page": page, "per_page": size, "total_count": total}
			if r.URL.Path != "/accounts/item-0/d1/database" { // which does not tell its pages
				info["total_pages"] = (total + size - 1) / size
			}
		case "/accounts/item-0/r2/buckets":
			result = map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": result, "result_info": info})
	}))
	t.Cleanup(srv.Close)
	svc := New(Options{Store: newMemStore(), HTTPClient: srv.Client(), Endpoints: map[string]ProviderEndpoints{protocol.ProviderAuthCloudflare: {APIURL: srv.URL}}})
	if err := svc.save(storedCredential{Provider: protocol.ProviderAuthCloudflare, Method: protocol.ProviderAuthMethodToken, AccessToken: "tok"}); err != nil {
		t.Fatal(err)
	}
	got, err := svc.CloudflareOverview(t.Context(), protocol.CloudflareOverviewRequest{})
	if err != nil || len(got.SectionErrors) != 0 {
		t.Fatalf("%v, %v", err, got.SectionErrors)
	}
	if len(got.Accounts) != total || len(got.Zones) != total || len(got.D1Databases) != total {
		t.Fatalf("%d accounts, %d domains and %d databases, want %d of each", len(got.Accounts), len(got.Zones), len(got.D1Databases), total)
	}
	if last := got.Zones[total-1].ID; last != fmt.Sprint("item-", total-1) {
		t.Errorf("the last domain is %s", last)
	}
}
