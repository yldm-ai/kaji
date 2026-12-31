//go:build !js

package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// deleted turns a delete by ID that matched nothing into a "not found" error.
func deleted(res sql.Result, err error, what, id string) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	return fmt.Errorf("%s %q not found", what, id)
}

// --- Session Profiles ---

func (s *Store) SaveProfile(p protocol.SessionProfile) (protocol.SessionProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p.UpdatedAt = time.Now().UTC()
	pb, raw, err := encodePooledJSON(&p)
	if err != nil {
		return p, err
	}
	defer putPooledJSON(pb)
	if s.stmts != nil && s.stmts.upsertProfile != nil {
		_, err = s.stmts.upsertProfile.Exec(p.ID, bytesToString(raw), p.UpdatedAt.UnixNano())
	} else {
		_, err = s.db.Exec(`
			INSERT INTO session_profiles(id, data, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
		`, p.ID, bytesToString(raw), p.UpdatedAt.UnixNano())
	}
	if err == nil {
		s.profileChanges.Add(1)
		if s.cache != nil {
			s.cache.invalidateProfiles()
		}
	}
	return p, err
}

// ProfileChanges is a number that changes with every saved or deleted session profile, for those who keep the list in memory. Read it before ListProfiles, so a write in between is noticed the next time.
func (s *Store) ProfileChanges() uint64 { return s.profileChanges.Load() }

func (s *Store) ListProfiles() ([]protocol.SessionProfile, error) {
	var gen uint64
	if s.cache != nil {
		if entries, ok, g := s.cache.getProfiles(); ok {
			if len(entries) == 0 {
				return nil, nil
			}
			out := make([]protocol.SessionProfile, len(entries))
			for i := range entries {
				if entries[i].hasRaw {
					_ = unmarshalStoreJSON(entries[i].raw, &out[i])
				} else {
					out[i] = cloneSessionProfile(entries[i].p)
				}
			}
			return out, nil
		} else {
			gen = g
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listProfiles != nil {
		rows, err = s.stmts.listProfiles.Query()
	} else {
		rows, err = s.roDB().Query(`SELECT id, data FROM session_profiles ORDER BY updated_at DESC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	bp := getStoreJSONDecScratch()
	defer putStoreJSONDecScratch(bp)
	var (
		out     []protocol.SessionProfile
		entries []cachedProfile
		id, raw string
	)
	scanArgs := []any{&id, &raw}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, err
		}
		var p protocol.SessionProfile
		if err := unmarshalStoreJSONStringWith(bp, raw, &p); err != nil {
			s.tellUnreadable("session_profiles", id, err)
			continue
		}
		out = append(out, p)
		if s.cache != nil {
			if len(p.ProviderOptions) > 0 {
				entries = append(entries, cachedProfile{raw: []byte(raw), hasRaw: true})
			} else {
				entries = append(entries, cachedProfile{p: cloneSessionProfile(p)})
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setProfiles(gen, entries)
	}
	return out, nil
}

func (s *Store) DeleteProfile(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if s.stmts != nil && s.stmts.deleteProfile != nil {
		_, err = s.stmts.deleteProfile.Exec(id)
	} else {
		_, err = s.db.Exec(`DELETE FROM session_profiles WHERE id = ?`, id)
	}
	if err == nil {
		s.profileChanges.Add(1)
		if s.cache != nil {
			s.cache.invalidateProfiles()
		}
	}
	return err
}

// --- Plugin Settings ---

func (s *Store) GetPluginSettings(pluginID string) (map[string]any, error) {
	var gen uint64
	if s.cache != nil {
		if raw, ok, g := s.cache.getPluginSettingsRaw(pluginID); ok {
			if len(raw) == 0 {
				return map[string]any{}, nil
			}
			var m map[string]any
			if err := unmarshalStoreJSON(raw, &m); err != nil || m == nil {
				return map[string]any{}, nil
			}
			return m, nil
		} else {
			gen = g
		}
	}
	var (
		raw string
		err error
	)
	if s.stmts != nil && s.stmts.getPluginSettings != nil {
		err = s.stmts.getPluginSettings.QueryRow(pluginID).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT data FROM plugin_settings WHERE plugin_id = ?`, pluginID).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		if s.cache != nil {
			s.cache.cachePluginSettingsRaw(gen, pluginID, nil)
		}
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.cachePluginSettingsRaw(gen, pluginID, []byte(raw))
	}
	var m map[string]any
	if err := unmarshalStoreJSONString(raw, &m); err != nil || m == nil {
		return map[string]any{}, nil
	}
	return m, nil
}

func (s *Store) SavePluginSettings(pluginID string, values map[string]any) error {
	if values == nil {
		values = map[string]any{}
	}
	pb, raw, err := encodePooledJSON(values)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC().UnixNano()
	if s.stmts != nil && s.stmts.upsertPluginSettings != nil {
		_, err = s.stmts.upsertPluginSettings.Exec(pluginID, bytesToString(raw), now)
	} else {
		_, err = s.db.Exec(`
			INSERT INTO plugin_settings(plugin_id, data, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(plugin_id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
		`, pluginID, bytesToString(raw), now)
	}
	if err == nil && s.cache != nil {
		s.cache.setPluginSettingsRaw(pluginID, raw)
	}
	return err
}

// --- Workflows & Runs ---

func (s *Store) SaveWorkflow(wf protocol.WorkflowSpec) (protocol.WorkflowSpec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	wf.UpdatedAt = time.Now().UTC()
	pb, b, err := encodePooledJSON(&wf)
	if err != nil {
		return wf, err
	}
	defer putPooledJSON(pb)
	if s.stmts != nil && s.stmts.upsertWorkflow != nil {
		_, err = s.stmts.upsertWorkflow.Exec(wf.ID, bytesToString(b), wf.UpdatedAt.UnixNano())
	} else {
		_, err = s.db.Exec(`
			INSERT INTO workflows(id, data, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
		`, wf.ID, bytesToString(b), wf.UpdatedAt.UnixNano())
	}
	if err == nil && s.cache != nil {
		s.cache.setWorkflow(wf, b)
	}
	return wf, err
}

func (s *Store) GetWorkflow(id string) (protocol.WorkflowSpec, bool, error) {
	var gen uint64
	if s.cache != nil {
		if entry, ok, g := s.cache.getWorkflow(id); ok {
			if entry.hasRaw {
				var wf protocol.WorkflowSpec
				return wf, true, unmarshalStoreJSON(entry.raw, &wf)
			}
			return entry.wf, true, nil
		} else {
			gen = g
		}
	}
	var (
		raw string
		err error
	)
	if s.stmts != nil && s.stmts.getWorkflow != nil {
		err = s.stmts.getWorkflow.QueryRow(id).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT data FROM workflows WHERE id = ?`, id).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.WorkflowSpec{}, false, nil
	}
	if err != nil {
		return protocol.WorkflowSpec{}, false, err
	}
	var wf protocol.WorkflowSpec
	if err := unmarshalStoreJSONString(raw, &wf); err != nil {
		return wf, true, err
	}
	if s.cache != nil {
		s.cache.cacheWorkflowReadString(gen, wf, raw)
	}
	return wf, true, nil
}

func (s *Store) ListWorkflows() ([]protocol.WorkflowSpec, error) {
	var gen uint64
	if s.cache != nil {
		if out, rawByIdx, ok, g := s.cache.getWorkflowList(); ok {
			if rawByIdx != nil {
				for i, raw := range rawByIdx {
					if raw != nil {
						if err := unmarshalStoreJSON(raw, &out[i]); err != nil {
							return nil, err
						}
					}
				}
			}
			return out, nil
		} else {
			gen = g
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listWorkflows != nil {
		rows, err = s.stmts.listWorkflows.Query()
	} else {
		rows, err = s.roDB().Query(`SELECT id, data FROM workflows ORDER BY updated_at DESC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	bp := getStoreJSONDecScratch()
	defer putStoreJSONDecScratch(bp)
	var (
		out     []protocol.WorkflowSpec
		ids     []string
		entries []cachedWorkflow
		id      string
		raw     string
	)
	scanArgs := []any{&id, &raw}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, err
		}
		var wf protocol.WorkflowSpec
		if err := unmarshalStoreJSONStringWith(bp, raw, &wf); err != nil {
			s.tellUnreadable("workflows", id, err)
			continue
		}
		out = append(out, wf)
		if s.cache != nil {
			ids = append(ids, id)
			entries = append(entries, makeCachedWorkflowString(wf, raw))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setWorkflowList(gen, ids, entries)
	}
	return out, nil
}

// deleteOrphanedWorkflowRuns deletes the runs of workflow ?1 when it is gone, except those that still go on or wait at a gate: they are read again until they end.
const deleteOrphanedWorkflowRuns = `
	DELETE FROM workflow_runs WHERE workflow_id = ?1 AND NOT EXISTS (SELECT 1 FROM workflows WHERE id = ?1)
	AND CASE WHEN json_valid(data) THEN json_extract(data, '$.status') NOT IN ('running', 'waiting_gate') ELSE 1 END`

// DeleteWorkflow deletes a workflow and its runs. One that has not ended goes when it does (see SaveWorkflowRun).
func (s *Store) DeleteWorkflow(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`DELETE FROM workflows WHERE id = ?`, id)
	if err := deleted(res, err, "workflow", id); err != nil {
		return err
	}
	if _, err := tx.Exec(deleteOrphanedWorkflowRuns, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.deleteWorkflow(id)
	}
	return nil
}

// WorkflowRunLimit is how many runs of one workflow are kept, for the reasons of ScheduleRunLimit.
const WorkflowRunLimit = 1000

// SaveWorkflowRun saves a run and forgets the oldest ones of its workflow beyond WorkflowRunLimit, but never one that has not ended or a failure that nobody has seen. One that ended after its workflow was deleted leaves no record.
func (s *Store) SaveWorkflowRun(run protocol.WorkflowRun) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	pb, b, err := encodePooledJSON(&run)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`
		INSERT INTO workflow_runs(id, workflow_id, data, started_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data
	`, run.ID, run.WorkflowID, bytesToString(b), run.StartedAt.UnixNano()); err != nil {
		return err
	}
	if _, err := tx.Exec(deleteOrphanedWorkflowRuns, run.WorkflowID); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		DELETE FROM workflow_runs WHERE workflow_id = ?1
			AND CASE WHEN json_valid(data) THEN json_extract(data, '$.status') NOT IN ('queued', 'running', 'waiting_gate') AND json_extract(data, '$.unseen') IS NOT 1 ELSE 1 END
			AND started_at < (SELECT started_at FROM workflow_runs WHERE workflow_id = ?1 ORDER BY started_at DESC LIMIT 1 OFFSET ?2)
	`, run.WorkflowID, WorkflowRunLimit-1); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListWorkflowRuns(workflowID string, limit int) ([]protocol.WorkflowRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	var (
		rows *sql.Rows
		err  error
	)
	if workflowID != "" {
		rows, err = s.roDB().Query(`SELECT id, data FROM workflow_runs WHERE workflow_id = ? ORDER BY started_at DESC LIMIT ?`, workflowID, limit)
	} else {
		rows, err = s.roDB().Query(`SELECT id, data FROM workflow_runs ORDER BY started_at DESC LIMIT ?`, limit)
	}
	if err != nil {
		return nil, err
	}
	return scanJSONRows[protocol.WorkflowRun](s, "workflow_runs", rows)
}

// ListUnfinishedWorkflowRuns returns the runs of workflowID, or of every workflow when it is "", that are queued, running or waiting, newest first. Such a run may be older than any number of finished ones.
func (s *Store) ListUnfinishedWorkflowRuns(workflowID string) ([]protocol.WorkflowRun, error) {
	rows, err := s.roDB().Query(`SELECT id, data FROM workflow_runs WHERE (? = '' OR workflow_id = ?) AND CASE WHEN json_valid(data) THEN json_extract(data, '$.status') IN ('queued', 'running', 'waiting_gate') END ORDER BY started_at DESC`, workflowID, workflowID)
	if err != nil {
		return nil, err
	}
	return scanJSONRows[protocol.WorkflowRun](s, "workflow_runs", rows)
}

// ListUnseenWorkflowRuns returns the failed runs of workflowID, or of every workflow when it is "", that the user has not seen, newest first.
func (s *Store) ListUnseenWorkflowRuns(workflowID string) ([]protocol.WorkflowRun, error) {
	rows, err := s.roDB().Query(`SELECT id, data FROM workflow_runs WHERE (? = '' OR workflow_id = ?) AND CASE WHEN json_valid(data) THEN json_extract(data, '$.unseen') = 1 END ORDER BY started_at DESC`, workflowID, workflowID)
	if err != nil {
		return nil, err
	}
	return scanJSONRows[protocol.WorkflowRun](s, "workflow_runs", rows)
}

func (s *Store) GetWorkflowRun(id string) (protocol.WorkflowRun, bool, error) {
	var raw string
	var run protocol.WorkflowRun
	err := s.roDB().QueryRow(`SELECT data FROM workflow_runs WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return run, false, nil
	}
	if err != nil {
		return run, false, err
	}
	if err := unmarshalStoreJSONString(raw, &run); err != nil {
		return run, false, err
	}
	return run, true, nil
}

// --- Connected Hosts (Hub) ---

func (s *Store) SaveConnectedHost(h protocol.ConnectedHost) (protocol.ConnectedHost, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveConnectedHost(h)
}

// UpdateConnectedHost conditionally updates the latest saved host and reports whether it did, so two changes made at the same time both last. A host that is gone stays gone, and the returned one is then empty. The callback runs under the store lock and must not call the store.
func (s *Store) UpdateConnectedHost(id string, change func(*protocol.ConnectedHost) bool) (protocol.ConnectedHost, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var (
		raw string
		err error
	)
	if s.stmts != nil && s.stmts.getConnectedHostWrite != nil {
		err = s.stmts.getConnectedHostWrite.QueryRow(id).Scan(&raw)
	} else {
		err = s.db.QueryRow(`SELECT data FROM connected_hosts WHERE id = ?`, id).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.ConnectedHost{}, false, nil
	}
	if err != nil {
		return protocol.ConnectedHost{}, false, err
	}
	var h protocol.ConnectedHost
	if err := unmarshalStoreJSONString(raw, &h); err != nil {
		return protocol.ConnectedHost{}, false, err
	}
	if !change(&h) {
		return h, false, nil
	}
	saved, err := s.saveConnectedHost(h)
	return saved, err == nil, err
}

func (s *Store) saveConnectedHost(h protocol.ConnectedHost) (protocol.ConnectedHost, error) {
	now := time.Now().UTC()
	if h.CreatedAt.IsZero() {
		h.CreatedAt = now
	}
	pb, b, err := encodePooledJSON(&h)
	if err != nil {
		return h, err
	}
	defer putPooledJSON(pb)
	if s.stmts != nil && s.stmts.upsertConnectedHost != nil {
		_, err = s.stmts.upsertConnectedHost.Exec(h.ID, bytesToString(b), now.UnixNano())
	} else {
		_, err = s.db.Exec(`
		INSERT INTO connected_hosts(id, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, h.ID, bytesToString(b), now.UnixNano())
	}
	if err == nil && s.cache != nil {
		s.cache.invalidateConnectedHosts()
	}
	return h, err
}

func (s *Store) ListConnectedHosts() ([]protocol.ConnectedHost, error) {
	var gen uint64
	if s.cache != nil {
		if list, ok, g := s.cache.getConnectedHosts(); ok {
			return list, nil
		} else {
			gen = g
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listConnectedHosts != nil {
		rows, err = s.stmts.listConnectedHosts.Query()
	} else {
		rows, err = s.roDB().Query(`SELECT id, data FROM connected_hosts ORDER BY updated_at DESC`)
	}
	if err != nil {
		return nil, err
	}
	out, err := scanJSONRows[protocol.ConnectedHost](s, "connected_hosts", rows)
	if err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setConnectedHosts(gen, out)
	}
	return out, nil
}

func (s *Store) DeleteConnectedHost(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var (
		res sql.Result
		err error
	)
	if s.stmts != nil && s.stmts.deleteConnectedHost != nil {
		res, err = s.stmts.deleteConnectedHost.Exec(id)
	} else {
		res, err = s.db.Exec(`DELETE FROM connected_hosts WHERE id = ?`, id)
	}
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		if err == nil && s.cache != nil {
			s.cache.invalidateConnectedHosts()
		}
		return err
	}
	return fmt.Errorf("connected host %q %w", id, protocol.ErrHostNotFound)
}

// --- Push Devices ---

func (s *Store) SavePushDevice(d protocol.PushDevice) (protocol.PushDevice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d.RegisteredAt.IsZero() {
		d.RegisteredAt = time.Now().UTC()
	}
	pb, b, err := encodePooledJSON(&d)
	if err != nil {
		return d, err
	}
	defer putPooledJSON(pb)
	_, err = s.db.Exec(`
		INSERT INTO push_devices(token, data, registered_at) VALUES (?, ?, ?)
		ON CONFLICT(token) DO UPDATE SET data=excluded.data, registered_at=excluded.registered_at
	`, d.Token, bytesToString(b), d.RegisteredAt.UnixNano())
	return d, err
}

func (s *Store) ListPushDevices() ([]protocol.PushDevice, error) {
	rows, err := s.roDB().Query(`SELECT rowid, data FROM push_devices ORDER BY registered_at DESC`)
	if err != nil {
		return nil, err
	}
	// The key of a row is the token of the device, which does not belong in a log.
	return scanJSONRows[protocol.PushDevice](s, "push_devices", rows)
}

func (s *Store) DeletePushDevice(token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM push_devices WHERE token = ?`, token)
	return err
}
