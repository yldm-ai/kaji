//go:build !js

package providerauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// CloudflareD1QueryResult is the structured result returned by CloudflareQueryD1.
type CloudflareD1QueryResult struct {
	Success bool             `json:"success"`
	Rows    []map[string]any `json:"rows,omitempty"`
	Meta    map[string]any   `json:"meta,omitempty"`
	// More has the results of the statements after the first, when the query has several.
	More []CloudflareD1QueryResult `json:"more,omitempty"`
}

// CloudflarePurgeResult is the structured result returned by CloudflarePurgeCache.
type CloudflarePurgeResult struct {
	ZoneID     string   `json:"zoneId"`
	PurgedAll  bool     `json:"purgedAll,omitempty"`
	FilesCount int      `json:"filesCount,omitempty"`
	Files      []string `json:"files,omitempty"`
}

type cfEnvelope[T any] struct {
	Success bool `json:"success"`
	Result  T    `json:"result"`
	Errors  []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
	ResultInfo struct {
		TotalPages int `json:"total_pages"`
	} `json:"result_info"`
}

func defaultCloudflareAgentActions(accountName string, zones []protocol.CloudflareZoneSummary, workers []protocol.CloudflareWorkerSummary) []protocol.CloudflareAgentAction {
	zoneHint := "my Cloudflare domains"
	if len(zones) > 0 && strings.TrimSpace(zones[0].Name) != "" {
		zoneHint = zones[0].Name
	}
	workerHint := "my Cloudflare Workers"
	if len(workers) > 0 && strings.TrimSpace(workers[0].Name) != "" {
		workerHint = "the " + workers[0].Name + " Worker"
	}
	acctHint := "my Cloudflare account"
	if strings.TrimSpace(accountName) != "" {
		acctHint = "my Cloudflare account (" + strings.TrimSpace(accountName) + ")"
	}
	return []protocol.CloudflareAgentAction{
		{
			ID:          "status",
			Tool:        "cloudflare_status",
			Title:       "Account overview",
			Description: "Summarize domains, Workers, R2 buckets, and D1 databases.",
			Prompt:      "Check " + acctHint + " status in Cloudflare and summarize my domains, Workers, R2 buckets, and D1 databases.",
		},
		{
			ID:          "dns",
			Tool:        "cloudflare_dns_records",
			Title:       "Check DNS records",
			Description: "Inspect DNS records, SSL routing, and custom domains.",
			Prompt:      "Inspect the DNS records for " + zoneHint + " on Cloudflare and flag any misconfigurations.",
		},
		{
			ID:          "purge",
			Tool:        "cloudflare_purge_cache",
			Title:       "Purge site cache",
			Description: "Clear cached pages or specific URLs after a deploy.",
			Prompt:      "Purge the Cloudflare cache for " + zoneHint + " and confirm once it completes.",
		},
		{
			ID:          "d1",
			Tool:        "cloudflare_d1_query",
			Title:       "Query D1 & Workers",
			Description: "Inspect D1 tables and check " + workerHint + ".",
			Prompt:      "Check my Cloudflare D1 databases and " + workerHint + ", and list the tables in each database.",
		},
	}
}

func (s *Service) cfAPIRequest(ctx context.Context, method, path string, body any) (int, []byte, error) {
	def, err := s.defFor(protocol.ProviderAuthCloudflare)
	if err != nil {
		return 0, nil, err
	}
	token, err := s.Token(ctx, protocol.ProviderAuthCloudflare)
	if err != nil {
		return 0, nil, err
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(raw)
	}
	apiURL := strings.TrimRight(def.APIURL, "/") + "/" + strings.TrimLeft(path, "/")
	req, err := http.NewRequestWithContext(ctx, method, apiURL, reader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.httpClient().Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("could not reach Cloudflare: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, raw, nil
}

func friendlyCFSectionError(section string, status int, raw []byte) string {
	switch status {
	case http.StatusUnauthorized:
		return "Your Cloudflare sign-in expired. Reconnect in your browser."
	case http.StatusForbidden:
		return "Not enabled for this sign-in (missing " + section + " permission)."
	}
	var env cfEnvelope[json.RawMessage]
	if json.Unmarshal(raw, &env) == nil && len(env.Errors) > 0 && strings.TrimSpace(env.Errors[0].Message) != "" {
		return strings.TrimSpace(env.Errors[0].Message)
	}
	return fmt.Sprintf("Cloudflare returned HTTP %d.", status)
}

// cfPageSize is the most that Cloudflare gives of accounts and domains at once.
const cfPageSize = 50

// cfList reads every page of a list. For what Cloudflare refuses it returns the text to show in place of the list, with section as the permission that is missing.
func cfList[T any](ctx context.Context, s *Service, section, path string) (list []T, problem string, err error) {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	list = []T{}
	for page := 1; ; page++ {
		code, body, err := s.cfAPIRequest(ctx, http.MethodGet, fmt.Sprintf("%s%sper_page=%d&page=%d", path, sep, cfPageSize, page), nil)
		if err != nil {
			return nil, "", err
		}
		if code < 200 || code >= 300 {
			return nil, friendlyCFSectionError(section, code, body), nil
		}
		var env cfEnvelope[[]T]
		if err := json.Unmarshal(body, &env); err != nil {
			return nil, "Could not read Cloudflare " + section + " response.", nil
		}
		list = append(list, env.Result...)
		// The list of D1 databases does not say how many pages there are, so a page that is not full is the last one.
		if len(env.Result) < cfPageSize || page == env.ResultInfo.TotalPages {
			return list, "", nil
		}
	}
}

// CloudflareOverview fetches Kaji's native connected-service snapshot:
// account details, Zones (domains & DNS), Workers, R2 storage buckets, D1 databases,
// and the plain-language actions agents can use.
func (s *Service) CloudflareOverview(ctx context.Context, req protocol.CloudflareOverviewRequest) (protocol.CloudflareOverview, error) {
	st, err := s.Status(protocol.ProviderAuthCloudflare)
	if err != nil {
		return protocol.CloudflareOverview{}, err
	}
	if !st.Connected {
		return protocol.CloudflareOverview{
			Connected:    false,
			AgentActions: defaultCloudflareAgentActions("", nil, nil),
		}, nil
	}

	overview := protocol.CloudflareOverview{
		Connected:     true,
		Method:        st.Method,
		AccountLabel:  st.Account,
		SectionErrors: map[string]string{},
		FetchedAt:     s.opts.Now().UTC(),
	}

	// 1. Fetch accounts.
	type account struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	accounts, problem, err := cfList[account](ctx, s, "account", "/accounts")
	if err != nil {
		return overview, err
	}
	if problem != "" {
		overview.SectionErrors["accounts"] = problem
	}
	for _, a := range accounts {
		if strings.TrimSpace(a.ID) == "" {
			continue
		}
		overview.Accounts = append(overview.Accounts, protocol.CloudflareAccountSummary{
			ID:   strings.TrimSpace(a.ID),
			Name: strings.TrimSpace(a.Name),
		})
	}

	wantAcct := strings.TrimSpace(req.AccountID)
	for _, a := range overview.Accounts {
		if wantAcct != "" && a.ID == wantAcct {
			overview.SelectedAccountID = a.ID
			overview.SelectedAccountName = a.Name
			break
		}
	}
	if overview.SelectedAccountID == "" && len(overview.Accounts) > 0 {
		overview.SelectedAccountID = overview.Accounts[0].ID
		overview.SelectedAccountName = overview.Accounts[0].Name
	}

	// 2. Fetch Zones, Workers, R2, and D1 concurrently with per-section resilience.
	var (
		wg sync.WaitGroup
		mu sync.Mutex
	)
	setSecErr := func(key, msg string) {
		if msg == "" {
			return
		}
		mu.Lock()
		overview.SectionErrors[key] = msg
		mu.Unlock()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		path := "/zones"
		if overview.SelectedAccountID != "" {
			path += "?account.id=" + url.QueryEscape(overview.SelectedAccountID)
		}
		type zone struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Status string `json:"status"`
			Paused bool   `json:"paused"`
			Plan   struct {
				Name string `json:"name"`
			} `json:"plan"`
		}
		list, problem, err := cfList[zone](ctx, s, "Zones", path)
		if err != nil {
			problem = err.Error()
		}
		if problem != "" {
			setSecErr("zones", problem)
			return
		}
		zones := make([]protocol.CloudflareZoneSummary, 0, len(list))
		for _, z := range list {
			zones = append(zones, protocol.CloudflareZoneSummary{
				ID:     strings.TrimSpace(z.ID),
				Name:   strings.TrimSpace(z.Name),
				Status: strings.TrimSpace(z.Status),
				Plan:   strings.TrimSpace(z.Plan.Name),
				Paused: z.Paused,
			})
		}
		mu.Lock()
		overview.Zones = zones
		mu.Unlock()
	}()

	if acctID := overview.SelectedAccountID; acctID != "" {
		escAcct := url.PathEscape(acctID)

		wg.Add(3)
		// Workers
		go func() {
			defer wg.Done()
			code, body, reqErr := s.cfAPIRequest(ctx, http.MethodGet, "/accounts/"+escAcct+"/workers/scripts", nil)
			if reqErr != nil {
				setSecErr("workers", reqErr.Error())
				return
			}
			if code < 200 || code >= 300 {
				setSecErr("workers", friendlyCFSectionError("Workers", code, body))
				return
			}
			var env cfEnvelope[[]struct {
				ID         string `json:"id"`
				ModifiedOn string `json:"modified_on"`
				UsageModel string `json:"usage_model"`
			}]
			if err := json.Unmarshal(body, &env); err != nil {
				setSecErr("workers", "Could not read Cloudflare Workers response.")
				return
			}
			workers := make([]protocol.CloudflareWorkerSummary, 0, len(env.Result))
			for _, w := range env.Result {
				if strings.TrimSpace(w.ID) == "" {
					continue
				}
				workers = append(workers, protocol.CloudflareWorkerSummary{
					Name:       strings.TrimSpace(w.ID),
					ModifiedOn: strings.TrimSpace(w.ModifiedOn),
					UsageModel: strings.TrimSpace(w.UsageModel),
				})
			}
			mu.Lock()
			overview.Workers = workers
			mu.Unlock()
		}()

		// R2 Buckets
		go func() {
			defer wg.Done()
			code, body, reqErr := s.cfAPIRequest(ctx, http.MethodGet, "/accounts/"+escAcct+"/r2/buckets?per_page=1000", nil)
			if reqErr != nil {
				setSecErr("r2", reqErr.Error())
				return
			}
			if code < 200 || code >= 300 {
				setSecErr("r2", friendlyCFSectionError("R2 storage", code, body))
				return
			}
			var env cfEnvelope[struct {
				Buckets []struct {
					Name         string `json:"name"`
					CreationDate string `json:"creation_date"`
					Location     string `json:"location"`
				} `json:"buckets"`
			}]
			if err := json.Unmarshal(body, &env); err != nil {
				setSecErr("r2", "Could not read Cloudflare R2 response.")
				return
			}
			buckets := make([]protocol.CloudflareR2BucketSummary, 0, len(env.Result.Buckets))
			for _, b := range env.Result.Buckets {
				if strings.TrimSpace(b.Name) == "" {
					continue
				}
				buckets = append(buckets, protocol.CloudflareR2BucketSummary{
					Name:         strings.TrimSpace(b.Name),
					CreationDate: strings.TrimSpace(b.CreationDate),
					Location:     strings.TrimSpace(b.Location),
				})
			}
			mu.Lock()
			overview.R2Buckets = buckets
			mu.Unlock()
		}()

		// D1 Databases
		go func() {
			defer wg.Done()
			type database struct {
				UUID      string `json:"uuid"`
				Name      string `json:"name"`
				NumTables int    `json:"num_tables"`
				FileSize  int64  `json:"file_size"`
				CreatedAt string `json:"created_at"`
			}
			list, problem, err := cfList[database](ctx, s, "D1 databases", "/accounts/"+escAcct+"/d1/database")
			if err != nil {
				problem = err.Error()
			}
			if problem != "" {
				setSecErr("d1", problem)
				return
			}
			dbs := make([]protocol.CloudflareD1DatabaseSummary, 0, len(list))
			for _, db := range list {
				if strings.TrimSpace(db.UUID) == "" && strings.TrimSpace(db.Name) == "" {
					continue
				}
				dbs = append(dbs, protocol.CloudflareD1DatabaseSummary{
					ID:            strings.TrimSpace(db.UUID),
					Name:          strings.TrimSpace(db.Name),
					NumTables:     db.NumTables,
					FileSizeBytes: db.FileSize,
					CreatedAt:     strings.TrimSpace(db.CreatedAt),
				})
			}
			mu.Lock()
			overview.D1Databases = dbs
			mu.Unlock()
		}()
	}

	wg.Wait()
	if len(overview.SectionErrors) == 0 {
		overview.SectionErrors = nil
	}
	overview.AgentActions = defaultCloudflareAgentActions(overview.SelectedAccountName, overview.Zones, overview.Workers)
	return overview, nil
}

// CloudflareListDNSRecords fetches DNS records for a zone by zone ID or domain name.
func (s *Service) CloudflareListDNSRecords(ctx context.Context, zoneIDOrName string) (string, []protocol.CloudflareDNSRecord, error) {
	zoneID, zoneName, err := s.resolveCloudflareZone(ctx, zoneIDOrName)
	if err != nil {
		return "", nil, err
	}
	records := []protocol.CloudflareDNSRecord{}
	for page, pages := 1, 1; page <= pages; page++ {
		code, body, err := s.cfAPIRequest(ctx, http.MethodGet, fmt.Sprintf("/zones/%s/dns_records?per_page=100&page=%d", url.PathEscape(zoneID), page), nil)
		if err != nil {
			return "", nil, err
		}
		if code < 200 || code >= 300 {
			return "", nil, errors.New(friendlyCFSectionError("DNS", code, body))
		}
		var env cfEnvelope[[]struct {
			ID      string `json:"id"`
			Type    string `json:"type"`
			Name    string `json:"name"`
			Content string `json:"content"`
			TTL     int    `json:"ttl"`
			Proxied bool   `json:"proxied"`
		}]
		if err := json.Unmarshal(body, &env); err != nil {
			return "", nil, errors.New("could not parse Cloudflare DNS records")
		}
		for _, r := range env.Result {
			records = append(records, protocol.CloudflareDNSRecord{
				ID:      r.ID,
				Type:    r.Type,
				Name:    r.Name,
				Content: r.Content,
				TTL:     r.TTL,
				Proxied: r.Proxied,
			})
		}
		pages = env.ResultInfo.TotalPages
	}
	return zoneName, records, nil
}

// CloudflarePurgeCache clears cached files or the full cache for a Cloudflare zone.
func (s *Service) CloudflarePurgeCache(ctx context.Context, zoneIDOrName string, everything bool, files []string) (CloudflarePurgeResult, error) {
	zoneID, _, err := s.resolveCloudflareZone(ctx, zoneIDOrName)
	if err != nil {
		return CloudflarePurgeResult{}, err
	}
	var cleanFiles []string
	for _, f := range files {
		if trimmed := strings.TrimSpace(f); trimmed != "" {
			cleanFiles = append(cleanFiles, trimmed)
		}
	}
	payload := map[string]any{"files": cleanFiles}
	switch {
	case everything:
		payload = map[string]any{"purge_everything": true}
	case len(cleanFiles) == 0:
		return CloudflarePurgeResult{}, errors.New("pass the URLs to purge in files, or set everything to purge the whole domain")
	}
	code, body, err := s.cfAPIRequest(ctx, http.MethodPost, "/zones/"+url.PathEscape(zoneID)+"/purge_cache", payload)
	if err != nil {
		return CloudflarePurgeResult{}, err
	}
	if code < 200 || code >= 300 {
		return CloudflarePurgeResult{}, errors.New(friendlyCFSectionError("Cache Purge", code, body))
	}
	return CloudflarePurgeResult{
		ZoneID:     zoneID,
		PurgedAll:  everything,
		FilesCount: len(cleanFiles),
		Files:      cleanFiles,
	}, nil
}

// CloudflareQueryD1 runs a SQL statement against a connected Cloudflare D1 database.
func (s *Service) CloudflareQueryD1(ctx context.Context, accountID, databaseIDOrName, sql string) (CloudflareD1QueryResult, error) {
	sql = strings.TrimSpace(sql)
	if sql == "" {
		return CloudflareD1QueryResult{}, errors.New("sql query is required")
	}
	ov, err := s.CloudflareOverview(ctx, protocol.CloudflareOverviewRequest{AccountID: accountID})
	if err != nil {
		return CloudflareD1QueryResult{}, err
	}
	if !ov.Connected {
		return CloudflareD1QueryResult{}, ErrNotConnected
	}
	acctID := strings.TrimSpace(accountID)
	if acctID == "" {
		acctID = ov.SelectedAccountID
	}
	if acctID == "" {
		return CloudflareD1QueryResult{}, errors.New("no Cloudflare account is available")
	}
	dbTarget := strings.TrimSpace(databaseIDOrName)
	dbID := ""
	for _, db := range ov.D1Databases {
		if strings.EqualFold(db.ID, dbTarget) || strings.EqualFold(db.Name, dbTarget) {
			dbID = db.ID
			break
		}
	}
	if dbID == "" {
		dbID = dbTarget
	}
	if dbID == "" {
		return CloudflareD1QueryResult{}, errors.New("database id or name is required")
	}
	path := "/accounts/" + url.PathEscape(acctID) + "/d1/database/" + url.PathEscape(dbID) + "/query"
	code, body, err := s.cfAPIRequest(ctx, http.MethodPost, path, map[string]any{"sql": sql})
	if err != nil {
		return CloudflareD1QueryResult{}, err
	}
	if code < 200 || code >= 300 {
		return CloudflareD1QueryResult{}, errors.New(friendlyCFSectionError("D1", code, body))
	}
	var env cfEnvelope[[]struct {
		Success bool             `json:"success"`
		Results []map[string]any `json:"results"`
		Meta    map[string]any   `json:"meta"`
	}]
	if err := json.Unmarshal(body, &env); err != nil {
		return CloudflareD1QueryResult{}, errors.New("could not parse Cloudflare D1 query result")
	}
	if !env.Success {
		return CloudflareD1QueryResult{}, errors.New(friendlyCFSectionError("D1", code, body))
	}
	// Cloudflare runs statements joined with semicolons as a batch, with a result for each.
	out := CloudflareD1QueryResult{Success: true}
	for i, r := range env.Result {
		one := CloudflareD1QueryResult{Success: r.Success, Rows: r.Results, Meta: r.Meta}
		if i == 0 {
			out = one
			continue
		}
		out.Success = out.Success && r.Success
		out.More = append(out.More, one)
	}
	return out, nil
}

func (s *Service) resolveCloudflareZone(ctx context.Context, zoneIDOrName string) (string, string, error) {
	target := strings.TrimSpace(zoneIDOrName)
	if target == "" {
		return "", "", errors.New("zone id or domain name is required")
	}
	ov, err := s.CloudflareOverview(ctx, protocol.CloudflareOverviewRequest{})
	if err != nil {
		return "", "", err
	}
	if !ov.Connected {
		return "", "", ErrNotConnected
	}
	for _, z := range ov.Zones {
		if strings.EqualFold(z.ID, target) || strings.EqualFold(z.Name, target) {
			return z.ID, z.Name, nil
		}
	}
	// If caller passed a raw zone ID directly that wasn't on page 1, allow it when it has no dots.
	if !strings.Contains(target, ".") {
		return target, target, nil
	}
	// The overview lists the first domains of one account only.
	code, body, err := s.cfAPIRequest(ctx, http.MethodGet, "/zones?name="+url.QueryEscape(strings.ToLower(target)), nil)
	if err != nil {
		return "", "", err
	}
	if code < 200 || code >= 300 {
		return "", "", errors.New(friendlyCFSectionError("Zones", code, body))
	}
	var env cfEnvelope[[]struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}]
	if err := json.Unmarshal(body, &env); err != nil {
		return "", "", errors.New("could not read Cloudflare zones response")
	}
	for _, z := range env.Result {
		if strings.EqualFold(z.Name, target) {
			return z.ID, z.Name, nil
		}
	}
	return "", "", fmt.Errorf("domain %q was not found in your connected Cloudflare account", target)
}
