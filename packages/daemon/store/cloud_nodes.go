//go:build !js

package store

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Machines this daemon created in a cloud, one row each. A row is written before the machine is requested and removed after the provider reports it gone, so no machine keeps costing money unnoticed.
const cloudNodesSchema = `
CREATE TABLE IF NOT EXISTS cloud_nodes (
	id TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
`

// CloudNodeRecord is one node with what only the daemon needs to know about it.
type CloudNodeRecord struct {
	Node protocol.CloudNode `json:"node"`
	// Image is the provider's image, chosen with the quote so that a repeated create request is identical.
	Image string `json:"image,omitempty"`
	// Zones lists, separated by spaces, the zones that are still to be tried when the node's zone has no machine left.
	Zones string `json:"zones,omitempty"`
	// RequestedAt is when the machine was last requested; Seen is whether the provider listed it since.
	RequestedAt time.Time `json:"requestedAt,omitzero"`
	Seen        bool      `json:"seen,omitempty"`
	// ZoneLeft is set once a machine that did not start or did not get its tools was given up for one in another zone, which happens once.
	ZoneLeft  bool `json:"zoneLeft,omitempty"`
	SetupDone bool `json:"setupDone,omitempty"`
	// Prepared is set once the node was ready, so that a machine that was only stopped gets its keys and projects once.
	Prepared bool `json:"prepared,omitempty"`
	// Provision is the image layer whose tools have to be installed, because the machine starts from plain Ubuntu.
	Provision     string `json:"provision,omitempty"`
	ProvisionDone bool   `json:"provisionDone,omitempty"`
	// ProvisionAt is when that began on the machine, so that a restart of the daemon does not give it its whole time again.
	ProvisionAt time.Time `json:"provisionAt,omitzero"`
	// Sealed is set once a machine that makes an image has no keys and accounts any more, and BuiltImage is that image.
	Sealed     bool   `json:"sealed,omitempty"`
	BuiltImage string `json:"builtImage,omitempty"`
	// TokenQuotaUSD limits the node's EveryAPI token, unless it is UnlimitedEveryAPIQuotaUSD; 0 means that it gets none. TokenRequested is saved before the token exists and cleared once it is revoked; TokenDone is whether the node had its one chance to get it.
	TokenQuotaUSD  float64 `json:"tokenQuotaUsd,omitempty"`
	TokenRequested bool    `json:"tokenRequested,omitempty"`
	TokenDone      bool    `json:"tokenDone,omitempty"`
	// DeployRepos lists, separated by spaces, the GitHub repositories that may hold a deploy key of the node; until they are removed the record stays. AddedLayers lists in the same way the image layers whose tools were installed for later work.
	DeployRepos string `json:"deployRepos,omitempty"`
	// AppRepos lists in the same way those that the node opens with tokens of the GitHub App alone.
	AppRepos    string `json:"appRepos,omitempty"`
	AddedLayers string `json:"addedLayers,omitempty"`
	// Android is the revision of the script that last put Tinydroid and adb on the node.
	Android string `json:"android,omitempty"`
	// RemoteDesktopDefaulted records that the cloud manager ensured remote_desktop was enabled once for simulators/Tinydroid so a later manual switch-off lasts.
	RemoteDesktopDefaulted bool `json:"remoteDesktopDefaulted,omitempty"`
	// NoAccess has a line for each repository the node could not get access to, as Node.Missing says it; work for one of them tries again.
	NoAccess string `json:"noAccess,omitempty"`
	// TokenRepos lists, separated by spaces, the repositories that the node got a GitHub token for. AccessNote is the part of Node.Missing about commits and pull requests, which goes once they work.
	TokenRepos      string `json:"tokenRepos,omitempty"`
	TokenRepository string `json:"tokenRepository,omitempty"` // repository whose installation the next token should use
	AccessNote      string `json:"accessNote,omitempty"`
	// OnTailnet is saved before the node may become a device of the tailnet and cleared once that is removed.
	OnTailnet bool `json:"onTailnet,omitempty"`
	// Failure is why the node did not come up or was lost; it stays when the machine is gone.
	Failure string `json:"failure,omitempty"`
	// FailedAt is when its machine was gone after that.
	FailedAt time.Time `json:"failedAt,omitzero"`
	// Salvaged is the archive on this computer with the unsaved work of a node that is being destroyed.
	Salvaged string `json:"salvaged,omitempty"`
	// CheckedAt is the last answer about the node's activity.
	CheckedAt time.Time `json:"checkedAt,omitzero"`
	// Damaged is set for what stands in for a record that does not parse. Only Node.ID is known then, and it is not saved.
	Damaged bool `json:"-"`
}

func (s *Store) migrateCloudNodes() error {
	if _, err := s.db.Exec(cloudNodesSchema + cloudSpendSchema); err != nil {
		return err
	}
	return s.importCloudCharges()
}

// SaveCloudNode inserts or replaces one node.
func (s *Store) SaveCloudNode(rec CloudNodeRecord) error {
	if rec.Damaged {
		return fmt.Errorf("the record of the cloud node %s is damaged and stays as it is", rec.Node.ID)
	}
	pb, b, err := encodePooledJSON(&rec)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stmts != nil && s.stmts.upsertCloudNode != nil {
		_, err = s.stmts.upsertCloudNode.Exec(rec.Node.ID, bytesToString(b), time.Now().UTC().UnixNano())
	} else {
		_, err = s.db.Exec(`
			INSERT INTO cloud_nodes(id, data, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
		`, rec.Node.ID, bytesToString(b), time.Now().UTC().UnixNano())
	}
	if err == nil && s.cache != nil {
		s.cache.invalidateCloudNodes()
	}
	return err
}

// DeleteCloudNode removes a node whose machine is gone.
func (s *Store) DeleteCloudNode(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if s.stmts != nil && s.stmts.deleteCloudNode != nil {
		_, err = s.stmts.deleteCloudNode.Exec(id)
	} else {
		_, err = s.db.Exec(`DELETE FROM cloud_nodes WHERE id = ?`, id)
	}
	if err == nil && s.cache != nil {
		s.cache.invalidateCloudNodes()
	}
	return err
}

// ListCloudNodes returns every node, oldest first. One whose record does not parse is listed too, with Damaged set: its machine may exist and cost money.
func (s *Store) ListCloudNodes() ([]CloudNodeRecord, error) {
	var cacheGen uint64
	if s.cache != nil {
		if cached, hit, gen := s.cache.getCloudNodes(); hit {
			return cached, nil
		} else {
			cacheGen = gen
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listCloudNodes != nil {
		rows, err = s.stmts.listCloudNodes.Query()
	} else {
		rows, err = s.roDB().Query(`SELECT id, data FROM cloud_nodes ORDER BY rowid`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CloudNodeRecord
	for rows.Next() {
		var id, data string
		if err := rows.Scan(&id, &data); err != nil {
			return nil, err
		}
		var rec CloudNodeRecord
		if err := unmarshalStoreJSONString(data, &rec); err != nil {
			s.tellUnreadable("cloud_nodes", id, err)
			rec = CloudNodeRecord{Damaged: true, Node: protocol.CloudNode{ID: id}}
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setCloudNodes(cacheGen, out)
	}
	return out, nil
}
