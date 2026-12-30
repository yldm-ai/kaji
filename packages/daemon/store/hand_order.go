//go:build !js

package store

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The store_meta rows with the orders by hand, each a JSON list.
const (
	promptOrderKey = "prompt_order"
	botOrderKey    = "bot_order"
)

// PromptOrder returns the names of the saved prompts that have a place by hand, first to last.
func (s *Store) PromptOrder() ([]string, error) { return s.handOrderRead(promptOrderKey) }

// OrderPrompts gives the prompts names their order by hand; see protocol.MergeOrder for those it leaves out.
func (s *Store) OrderPrompts(names []string) ([]string, error) {
	return s.setHandOrder(promptOrderKey, names)
}

// BotOrder returns the IDs of the bots that have a place by hand, first to last. A bot deleted since may still be among them.
func (s *Store) BotOrder() ([]string, error) { return s.handOrderRead(botOrderKey) }

// OrderBots gives the bots ids their order by hand; see protocol.MergeOrder for those it leaves out.
func (s *Store) OrderBots(ids []string) ([]string, error) { return s.setHandOrder(botOrderKey, ids) }

func (s *Store) handOrderRead(key string) ([]string, error) {
	var raw []byte
	var err error
	if s.stmts != nil && s.stmts.getStoreMeta != nil {
		err = s.stmts.getStoreMeta.QueryRow(key).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT value FROM store_meta WHERE key = ?`, key).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	err = unmarshalStoreJSON(raw, &ids)
	return ids, err
}

func handOrder(db *sql.DB, key string) ([]string, error) {
	var raw []byte
	err := db.QueryRow(`SELECT value FROM store_meta WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	err = unmarshalStoreJSON(raw, &ids)
	return ids, err
}

func (s *Store) setHandOrder(key string, given []string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept, err := handOrder(s.db, key)
	if err != nil {
		return nil, err
	}
	next := protocol.MergeOrder(kept, given)
	if len(next) > protocol.HandOrderMax {
		return nil, fmt.Errorf("an order holds at most %d entries", protocol.HandOrderMax)
	}
	pb, raw, err := encodePooledJSON(&next)
	if err != nil {
		return nil, err
	}
	defer putPooledJSON(pb)
	return next, s.setMeta(key, bytesToString(raw))
}
