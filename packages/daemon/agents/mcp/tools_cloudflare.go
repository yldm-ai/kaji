//go:build !js

package mcp

import (
	"context"
	"errors"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/system/providerauth"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CloudflareService exposes daemon-backed Cloudflare operations using Kaji's sealed credential.
type CloudflareService interface {
	CloudflareOverview(ctx context.Context, req protocol.CloudflareOverviewRequest) (protocol.CloudflareOverview, error)
	CloudflareListDNSRecords(ctx context.Context, zoneIDOrName string) (string, []protocol.CloudflareDNSRecord, error)
	CloudflarePurgeCache(ctx context.Context, zoneIDOrName string, everything bool, files []string) (providerauth.CloudflarePurgeResult, error)
	CloudflareQueryD1(ctx context.Context, accountID, databaseIDOrName, sql string) (providerauth.CloudflareD1QueryResult, error)
}

type cloudflareStatusInput struct {
	AccountID string `json:"accountId,omitempty" jsonschema:"Optional Cloudflare account ID when the signed-in user has multiple accounts"`
}

type cloudflareDNSRecordsInput struct {
	Zone string `json:"zone" jsonschema:"Domain name (for example example.com) or Cloudflare zone ID"`
}

type cloudflarePurgeCacheInput struct {
	Zone       string   `json:"zone" jsonschema:"Domain name (for example example.com) or Cloudflare zone ID"`
	Everything bool     `json:"everything,omitempty" jsonschema:"Set true to purge all cached files for this domain"`
	Files      []string `json:"files,omitempty" jsonschema:"Specific full URLs to purge when everything is false"`
}

type cloudflareD1QueryInput struct {
	AccountID string `json:"accountId,omitempty" jsonschema:"Optional Cloudflare account ID when multiple accounts are connected"`
	Database  string `json:"database" jsonschema:"D1 database name or UUID"`
	SQL       string `json:"sql" jsonschema:"SQL statement to execute against the D1 database"`
}

// registerCloudflareTools exposes connected Cloudflare account status and actions to agents without revealing credentials.
func (s *Server) registerCloudflareTools(c *catalog) {
	cf := s.deps.Cloudflare
	if cf == nil {
		return
	}
	const g = protocol.KajiToolGroupWorkspace

	addTool(c, g, &sdkmcp.Tool{
		Name:        "cloudflare_status",
		Description: "Inspect the connected Cloudflare account, domains (zones), Workers, R2 storage buckets, and D1 databases using Kaji's stored Cloudflare sign-in. Credentials never leave the daemon.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in cloudflareStatusInput) (*sdkmcp.CallToolResult, any, error) {
		ov, err := cf.CloudflareOverview(ctx, protocol.CloudflareOverviewRequest{
			AccountID: strings.TrimSpace(in.AccountID),
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(ov), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "cloudflare_dns_records",
		Description: "List DNS records for a domain or zone in the connected Cloudflare account (type, name, target content, proxy status, and TTL).",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in cloudflareDNSRecordsInput) (*sdkmcp.CallToolResult, any, error) {
		zone := strings.TrimSpace(in.Zone)
		if zone == "" {
			return nil, nil, errors.New("zone is required (pass a domain name or zone ID)")
		}
		zoneName, records, err := cf.CloudflareListDNSRecords(ctx, zone)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{
			"zone":    zoneName,
			"count":   len(records),
			"records": records,
		}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "cloudflare_purge_cache",
		Description: "Purge Cloudflare cached files for a domain (zone), either all cached files (everything: true) or specific URLs in files.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in cloudflarePurgeCacheInput) (*sdkmcp.CallToolResult, any, error) {
		zone := strings.TrimSpace(in.Zone)
		if zone == "" {
			return nil, nil, errors.New("zone is required (pass a domain name or zone ID)")
		}
		res, err := cf.CloudflarePurgeCache(ctx, zone, in.Everything, in.Files)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "cloudflare_d1_query",
		Description: "Run a SQL query against a Cloudflare D1 database by name or UUID using Kaji's stored Cloudflare sign-in.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in cloudflareD1QueryInput) (*sdkmcp.CallToolResult, any, error) {
		db := strings.TrimSpace(in.Database)
		if db == "" {
			return nil, nil, errors.New("database is required (pass a D1 database name or UUID)")
		}
		sqlText := strings.TrimSpace(in.SQL)
		if sqlText == "" {
			return nil, nil, errors.New("sql is required")
		}
		res, err := cf.CloudflareQueryD1(ctx, strings.TrimSpace(in.AccountID), db, sqlText)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})
}
