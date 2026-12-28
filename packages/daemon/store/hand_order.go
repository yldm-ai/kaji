//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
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
func (s *Store) PromptOrder() ([]string, error) { return handOrder(s.roDB(), promptOrderKey) }

// OrderPrompts gives the prompts names their order by hand; see protocol.MergeOrder for those it leaves out.
func (s *Store) OrderPrompts(names []string) ([]string, error) {
	return s.setHandOrder(promptOrderKey, names)
}

// BotOrder returns the IDs of the bots that have a place by hand, first to last. A bot deleted since may still be among them.
func (s *Store) BotOrder() ([]string, error) { return handOrder(s.roDB(), botOrderKey) }

// OrderBots gives the bots ids their order by hand; see protocol.MergeOrder for those it leaves out.
func (s *Store) OrderBots(ids []string) ([]string, error) { return s.setHandOrder(botOrderKey, ids) }

func handOrder(db *sql.DB, key string) ([]string, error) {
	var raw string
	err := db.QueryRow(`SELECT value FROM store_meta WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	err = json.Unmarshal([]byte(raw), &ids)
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
	raw, err := json.Marshal(next)
	if err != nil {
		return nil, err
	}
	return next, s.setMeta(key, string(raw))
}
