//go:build !js

package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const rulesSchema = `
CREATE TABLE IF NOT EXISTS rules (
	id TEXT PRIMARY KEY,
	project_id TEXT NOT NULL,
	data TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
`

func (s *Store) migrateRules() error {
	_, err := s.db.Exec(rulesSchema)
	return err
}

// ListRules returns every rule of the host, with those that were deleted, oldest first.
func (s *Store) ListRules() ([]protocol.StoredRule, error) {
	var cacheGen uint64
	if s.cache != nil {
		if list, hit, gen := s.cache.getRules(); hit {
			return list, nil
		} else {
			cacheGen = gen
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listRules != nil {
		rows, err = s.stmts.listRules.Query()
	} else {
		rows, err = s.roDB().Query(`SELECT id, project_id, '', data FROM rules ORDER BY created_at, id`)
	}
	if err != nil {
		return nil, err
	}
	list, _, err := scanRecords[protocol.StoredRule](s, "rules", rows)
	if err == nil && s.cache != nil {
		s.cache.setRules(cacheGen, list)
	}
	return list, err
}

// RuleConflictError is returned when an optimistic lock check fails on SaveRuleChecked.
type RuleConflictError struct {
	ID              string
	ExpectedVersion int
	CurrentVersion  int
	Current         *protocol.StoredRule
}

func (e *RuleConflictError) Error() string {
	return fmt.Sprintf("rule conflict on %q: expected version %d, current version is %d", e.ID, e.ExpectedVersion, e.CurrentVersion)
}

// SaveRule adds r or replaces an older version of it, and returns the rule as it is stored then, which is another one when the stored version is not older than r.
func (s *Store) SaveRule(r protocol.StoredRule) (protocol.StoredRule, error) {
	return s.SaveRuleChecked(r, nil)
}

// SaveRuleChecked behaves like SaveRule, except when expectedVersion is non-nil it enforces strict optimistic locking:
// *expectedVersion == 0 requires creating a new rule; *expectedVersion > 0 requires matching the stored version.
func (s *Store) SaveRuleChecked(r protocol.StoredRule, expectedVersion *int) (protocol.StoredRule, error) {
	r.Body, r.Reason = strings.TrimSpace(r.Body), strings.TrimSpace(r.Reason)
	if r.ID == "" {
		return r, errors.New("a rule needs an ID")
	}
	if err := r.Validate(); err != nil {
		return r, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.ListRules()
	if err != nil {
		return r, err
	}
	i := slices.IndexFunc(list, func(o protocol.StoredRule) bool { return o.ID == r.ID })
	if expectedVersion != nil {
		want := *expectedVersion
		if want < 0 {
			return r, errors.New("expectedVersion must be >= 0")
		}
		curVer := 0
		var curPtr *protocol.StoredRule
		if i >= 0 {
			curVer = list[i].Version
			cp := list[i]
			curPtr = &cp
		}
		if curVer != want {
			return r, &RuleConflictError{ID: r.ID, ExpectedVersion: want, CurrentVersion: curVer, Current: curPtr}
		}
		if want > 0 && r.Version <= curVer {
			r.Version = curVer + 1
		}
	} else if i >= 0 && list[i].Version >= r.Version {
		return list[i], nil
	}
	if r.Deleted {
		r.Body, r.Reason, r.Source = "", "", ""
	} else if i < 0 || list[i].Deleted {
		live := 0
		for _, o := range list {
			if !o.Deleted {
				live++
			}
		}
		if live >= protocol.MaxStoredRules {
			return r, fmt.Errorf("a host keeps at most %d rules; delete some first", protocol.MaxStoredRules)
		}
	}
	r.UpdatedAt = time.Now().UTC()
	pb, data, err := encodePooledJSON(&r)
	if err != nil {
		return r, err
	}
	defer putPooledJSON(pb)
	if s.stmts != nil && s.stmts.upsertRule != nil {
		_, err = s.stmts.upsertRule.Exec(r.ID, r.ProjectID, bytesToString(data), r.UpdatedAt.UnixNano())
	} else {
		_, err = s.db.Exec(`INSERT INTO rules(id, project_id, data, created_at) VALUES (?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET project_id=excluded.project_id, data=excluded.data`, r.ID, r.ProjectID, bytesToString(data), r.UpdatedAt.UnixNano())
	}
	if err == nil && s.cache != nil {
		s.cache.invalidateRules()
	}
	return r, err
}
