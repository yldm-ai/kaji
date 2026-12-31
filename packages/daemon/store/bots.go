//go:build !js

package store

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func (s *Store) migrateBots() error {
	schema := `
CREATE TABLE IF NOT EXISTS bots (
	id TEXT PRIMARY KEY,
	handle TEXT NOT NULL UNIQUE,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS studio_accounts (
    id TEXT PRIMARY KEY,
    data TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS studio_reports (
    id TEXT PRIMARY KEY,
    data TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS studio_employees (
	id TEXT PRIMARY KEY,
	room TEXT NOT NULL,
	seat INTEGER NOT NULL,
	data TEXT NOT NULL,
	UNIQUE(room, seat)
);

CREATE TABLE IF NOT EXISTS bot_items (
	id TEXT PRIMARY KEY,
	bot_id TEXT NOT NULL,
	group_id TEXT NOT NULL DEFAULT '',
	number INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_bot_items_bot ON bot_items(bot_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_items_group ON bot_items(group_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_items_bot_status ON bot_items(bot_id, status, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_items_bot_number ON bot_items(bot_id, number DESC);

CREATE TABLE IF NOT EXISTS bot_groups (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS bot_group_messages (
	id TEXT PRIMARY KEY,
	group_id TEXT NOT NULL,
	data TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_bot_group_msgs ON bot_group_messages(group_id, created_at ASC);

CREATE TABLE IF NOT EXISTS bot_suggestions (
	id TEXT PRIMARY KEY,
	bot_id TEXT NOT NULL,
	status TEXT NOT NULL,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_bot_suggestions_bot ON bot_suggestions(bot_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_suggestions_bot_status ON bot_suggestions(bot_id, status, updated_at DESC);

CREATE TABLE IF NOT EXISTS bot_access_rules (
	id TEXT PRIMARY KEY,
	bot_id TEXT NOT NULL,
	source TEXT NOT NULL,
	principal TEXT NOT NULL,
	data TEXT NOT NULL,
	added_at INTEGER NOT NULL,
	UNIQUE(bot_id, source, principal)
);
CREATE INDEX IF NOT EXISTS idx_bot_access_bot ON bot_access_rules(bot_id);

CREATE TABLE IF NOT EXISTS bot_connectors (
	id TEXT PRIMARY KEY,
	bot_id TEXT NOT NULL,
	kind TEXT NOT NULL,
	webhook_secret TEXT NOT NULL DEFAULT '',
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_bot_connectors_bot ON bot_connectors(bot_id);

CREATE TABLE IF NOT EXISTS bot_chats (
	address TEXT PRIMARY KEY,
	connector_id TEXT NOT NULL,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_bot_chats_connector ON bot_chats(connector_id, updated_at);
`
	_, err := s.db.Exec(schema)
	return err
}

// --- Bots ---

func (s *Store) SaveBot(b protocol.Bot) (protocol.Bot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveBotLocked(b)
}

// UpdateBot applies change to the stored bot and saves it in one step, so a caller that read the bot earlier cannot write its old copy over what others saved since. It reports false when the bot no longer exists.
func (s *Store) UpdateBot(id string, change func(*protocol.Bot)) (protocol.Bot, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok, err := s.getBot(s.db, id)
	if err != nil || !ok {
		return protocol.Bot{}, false, err
	}
	change(&b)
	saved, err := s.saveBotLocked(b)
	return saved, true, err
}

func (s *Store) saveBotLocked(b protocol.Bot) (protocol.Bot, error) {
	now := time.Now().UTC()
	if b.CreatedAt.IsZero() {
		b.CreatedAt = now
	}
	b.UpdatedAt = now
	pb, raw, err := encodePooledJSON(&b)
	if err != nil {
		return b, err
	}
	defer putPooledJSON(pb)
	if s.stmts != nil && s.stmts.upsertBot != nil {
		_, err = s.stmts.upsertBot.Exec(b.ID, b.Handle, bytesToString(raw), now.UnixNano())
	} else {
		_, err = s.db.Exec(
			`INSERT INTO bots(id, handle, data, updated_at) VALUES(?,?,?,?)
			 ON CONFLICT(id) DO UPDATE SET handle=excluded.handle, data=excluded.data, updated_at=excluded.updated_at`,
			b.ID, b.Handle, bytesToString(raw), now.UnixNano(),
		)
	}
	if err == nil && s.cache != nil {
		s.cache.setBot(b)
	}
	return b, err
}

func (s *Store) GetBot(idOrHandle string) (protocol.Bot, bool, error) {
	return s.getBot(s.roDB(), idOrHandle)
}

func (s *Store) getBot(db *sql.DB, idOrHandle string) (protocol.Bot, bool, error) {
	var (
		botGen   uint64
		countGen uint64
	)
	if s.cache != nil {
		b, hasBot, hasCounts, bg, cg := s.cache.getBot(idOrHandle)
		if hasBot && hasCounts {
			return b, true, nil
		}
		if hasBot {
			if err := s.populateBotCounts(db, &b); err != nil {
				return protocol.Bot{}, false, err
			}
			s.cache.cacheBotCounts(cg, b.ID, botCounts{
				needsYou:        b.NeedsYouCount,
				openItems:       b.OpenItemsCount,
				openSuggestions: b.OpenSuggestions,
			})
			return b, true, nil
		}
		botGen, countGen = bg, cg
	}
	var (
		raw string
		err error
	)
	q := strings.TrimSpace(idOrHandle)
	norm := protocol.NormalizeBotHandle(q)
	if db == s.roDB() && s.stmts != nil && s.stmts.getBot != nil {
		err = s.stmts.getBot.QueryRow(q, norm).Scan(&raw)
	} else {
		err = db.QueryRow(`SELECT data FROM bots WHERE id = ? OR handle = ? LIMIT 1`, q, norm).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.Bot{}, false, nil
	}
	if err != nil {
		return protocol.Bot{}, false, err
	}
	var b protocol.Bot
	if err := unmarshalStoreJSONString(raw, &b); err != nil {
		return protocol.Bot{}, false, err
	}
	if err := s.populateBotCounts(db, &b); err != nil {
		return protocol.Bot{}, false, err
	}
	if s.cache != nil {
		s.cache.cacheBotRead(botGen, countGen, b, botCounts{
			needsYou:        b.NeedsYouCount,
			openItems:       b.OpenItemsCount,
			openSuggestions: b.OpenSuggestions,
		})
	}
	return b, true, nil
}

func (s *Store) ListBots() ([]protocol.Bot, error) {
	var (
		botGen   uint64
		countGen uint64
	)
	if s.cache != nil {
		if list, ok, bg, cg := s.cache.getBotList(); ok {
			return list, nil
		} else {
			botGen, countGen = bg, cg
		}
	}
	db := s.roDB()
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listBots != nil {
		rows, err = s.stmts.listBots.Query()
	} else {
		rows, err = db.Query(`SELECT id, data FROM bots ORDER BY updated_at DESC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	bp := getStoreJSONDecScratch()
	defer putStoreJSONDecScratch(bp)
	out := make([]protocol.Bot, 0, 16)
	var id, raw string
	scanArgs := []any{&id, &raw}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, err
		}
		out = append(out, protocol.Bot{})
		if err := unmarshalStoreJSONStringWith(bp, raw, &out[len(out)-1]); err != nil {
			out = out[:len(out)-1]
			s.tellUnreadable("bots", id, err)
			continue
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		if s.cache != nil {
			s.cache.setBotList(botGen, countGen, out)
		}
		return out, nil
	}
	// Populate all bot item & suggestion counts in two covering-index GROUP BY queries instead of 3*N queries.
	type itemCounts struct{ needs, open int }
	itemsByBot := make(map[string]itemCounts, len(out))
	var itemRows *sql.Rows
	if s.stmts != nil && s.stmts.listBotItemCounts != nil {
		itemRows, err = s.stmts.listBotItemCounts.Query()
	} else {
		itemRows, err = db.Query(`SELECT bot_id, SUM(CASE WHEN status = 'needs_you' THEN 1 ELSE 0 END), COUNT(*) FROM bot_items WHERE status != 'closed' GROUP BY bot_id`)
	}
	if err != nil {
		return nil, err
	}
	defer itemRows.Close()
	for itemRows.Next() {
		var botID string
		var c itemCounts
		if err := itemRows.Scan(&botID, &c.needs, &c.open); err != nil {
			return nil, err
		}
		itemsByBot[botID] = c
	}
	if err := itemRows.Err(); err != nil {
		return nil, err
	}
	sugByBot := make(map[string]int, len(out))
	var sugRows *sql.Rows
	if s.stmts != nil && s.stmts.listBotSuggestionCounts != nil {
		sugRows, err = s.stmts.listBotSuggestionCounts.Query()
	} else {
		sugRows, err = db.Query(`SELECT bot_id, COUNT(*) FROM bot_suggestions WHERE status = 'open' GROUP BY bot_id`)
	}
	if err != nil {
		return nil, err
	}
	defer sugRows.Close()
	for sugRows.Next() {
		var botID string
		var cnt int
		if err := sugRows.Scan(&botID, &cnt); err != nil {
			return nil, err
		}
		sugByBot[botID] = cnt
	}
	if err := sugRows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		c := itemsByBot[out[i].ID]
		out[i].NeedsYouCount = c.needs
		out[i].OpenItemsCount = c.open
		out[i].OpenSuggestions = sugByBot[out[i].ID]
	}
	if s.cache != nil {
		s.cache.setBotList(botGen, countGen, out)
	}
	return out, nil
}

func (s *Store) populateBotCounts(db *sql.DB, b *protocol.Bot) error {
	var needs, openItems, openSug int
	var itemErr, sugErr error
	if db == s.roDB() && s.stmts != nil && s.stmts.botItemCountsByBot != nil && s.stmts.botSugCountByBot != nil {
		itemErr = s.stmts.botItemCountsByBot.QueryRow(b.ID).Scan(&needs, &openItems)
		sugErr = s.stmts.botSugCountByBot.QueryRow(b.ID).Scan(&openSug)
	} else {
		itemErr = db.QueryRow(
			`SELECT COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0), COUNT(*) FROM bot_items WHERE bot_id = ? AND status != ?`,
			string(protocol.BotItemNeedsYou), b.ID, string(protocol.BotItemClosed),
		).Scan(&needs, &openItems)
		sugErr = db.QueryRow(`SELECT COUNT(*) FROM bot_suggestions WHERE bot_id = ? AND status = ?`, b.ID, string(protocol.BotSuggestionOpen)).Scan(&openSug)
	}
	b.NeedsYouCount = needs
	b.OpenItemsCount = openItems
	b.OpenSuggestions = openSug
	return cmp.Or(itemErr, sugErr)
}

func (s *Store) DeleteBot(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, stmt := range []string{
		`DELETE FROM studio_employees WHERE id = ? AND seat = 0`,
		`DELETE FROM bot_items WHERE bot_id = ?`,
		`DELETE FROM bot_suggestions WHERE bot_id = ?`,
		`DELETE FROM bot_access_rules WHERE bot_id = ?`,
		`DELETE FROM bot_chats WHERE connector_id IN (SELECT id FROM bot_connectors WHERE bot_id = ?)`,
		`DELETE FROM bot_connectors WHERE bot_id = ?`,
		`DELETE FROM bots WHERE id = ?`,
	} {
		if _, err := tx.Exec(stmt, id); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.deleteBot(id)
	}
	return nil
}

// --- Bot Items ---

func (s *Store) SaveBotItem(item protocol.BotItem) (protocol.BotItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, err := s.saveBotItem(item, nil)
	if err == nil && s.cache != nil {
		s.cache.afterSaveBotItem(saved.BotID, saved.Number)
	}
	return saved, err
}

// SaveStudioCycle publishes all dependencies atomically before any manager can claim work.
func (s *Store) SaveStudioCycle(items []protocol.BotItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, it := range items {
		if items[i], err = s.saveBotItem(it, tx); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.cache != nil {
		for _, it := range items {
			s.cache.setBotItemMaxNum(it.BotID, it.Number)
		}
		s.cache.invalidateBotItems()
	}
	return nil
}

// SaveStudioRevision replaces a pending review and opens its successor in one transaction. A concurrent decision invalidates the observed version.
func (s *Store) SaveStudioRevision(prior, next protocol.BotItem) (protocol.BotItem, protocol.BotItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return prior, next, err
	}
	defer tx.Rollback()
	var stamp int64
	if err := tx.QueryRow("SELECT updated_at FROM bot_items WHERE id=? AND status=?", prior.ID, protocol.BotItemNeedsYou).Scan(&stamp); err != nil {
		return prior, next, err
	}
	if stamp != prior.UpdatedAt.UnixNano() || prior.Studio == nil || prior.Studio.Phase != "review" {
		return prior, next, errors.New("the delivery changed during review")
	}
	m := *prior.Studio
	m.Phase = "returned"
	prior.Studio, prior.Status = &m, protocol.BotItemClosed
	if prior, err = s.saveBotItem(prior, tx); err != nil {
		return prior, next, err
	}
	if next, err = s.saveBotItem(next, tx); err != nil {
		return prior, next, err
	}
	if err := tx.Commit(); err != nil {
		return prior, next, err
	}
	if s.cache != nil {
		s.cache.setBotItemMaxNum(prior.BotID, prior.Number)
		s.cache.setBotItemMaxNum(next.BotID, next.Number)
		s.cache.invalidateBotItems()
	}
	return prior, next, nil
}

func (s *Store) saveBotItem(item protocol.BotItem, tx *sql.Tx) (protocol.BotItem, error) {
	now := time.Now().UTC()
	if item.CreatedAt.IsZero() {
		item.CreatedAt = now
	}
	item.UpdatedAt = now
	if item.Number <= 0 {
		var maxNum int
		var cached bool
		if tx == nil && s.cache != nil {
			maxNum, cached = s.cache.getBotItemMaxNum(item.BotID)
		}
		if !cached {
			var err error
			if tx != nil {
				if s.stmts != nil && s.stmts.maxBotItemNum != nil {
					st := tx.Stmt(s.stmts.maxBotItemNum)
					err = st.QueryRow(item.BotID).Scan(&maxNum)
					_ = st.Close()
				} else {
					err = tx.QueryRow(`SELECT COALESCE(MAX(number), 0) FROM bot_items WHERE bot_id = ?`, item.BotID).Scan(&maxNum)
				}
			} else if s.stmts != nil && s.stmts.maxBotItemNum != nil {
				err = s.stmts.maxBotItemNum.QueryRow(item.BotID).Scan(&maxNum)
			} else {
				err = s.db.QueryRow(`SELECT COALESCE(MAX(number), 0) FROM bot_items WHERE bot_id = ?`, item.BotID).Scan(&maxNum)
			}
			if err != nil {
				return item, err
			}
		}
		item.Number = maxNum + 1
	}
	pb, raw, err := encodePooledJSON(&item)
	if err != nil {
		return item, err
	}
	defer putPooledJSON(pb)
	rawStr := bytesToString(raw)
	if tx != nil {
		if s.stmts != nil && s.stmts.upsertBotItem != nil {
			st := tx.Stmt(s.stmts.upsertBotItem)
			_, err = st.Exec(item.ID, item.BotID, item.GroupID, item.Number, string(item.Status), rawStr, now.UnixNano())
			_ = st.Close()
		} else {
			_, err = tx.Exec(
				`INSERT INTO bot_items(id, bot_id, group_id, number, status, data, updated_at) VALUES(?,?,?,?,?,?,?)
				 ON CONFLICT(id) DO UPDATE SET bot_id=excluded.bot_id, group_id=excluded.group_id, number=excluded.number, status=excluded.status, data=excluded.data, updated_at=excluded.updated_at`,
				item.ID, item.BotID, item.GroupID, item.Number, string(item.Status), rawStr, now.UnixNano(),
			)
		}
	} else if s.stmts != nil && s.stmts.upsertBotItem != nil {
		_, err = s.stmts.upsertBotItem.Exec(item.ID, item.BotID, item.GroupID, item.Number, string(item.Status), rawStr, now.UnixNano())
	} else {
		_, err = s.db.Exec(
			`INSERT INTO bot_items(id, bot_id, group_id, number, status, data, updated_at) VALUES(?,?,?,?,?,?,?)
			 ON CONFLICT(id) DO UPDATE SET bot_id=excluded.bot_id, group_id=excluded.group_id, number=excluded.number, status=excluded.status, data=excluded.data, updated_at=excluded.updated_at`,
			item.ID, item.BotID, item.GroupID, item.Number, string(item.Status), rawStr, now.UnixNano(),
		)
	}
	return item, err
}

func (s *Store) GetBotItem(id string) (protocol.BotItem, bool, error) {
	return s.getBotItem(s.roDB(), id)
}

// UpdateBotItem conditionally updates the latest saved item. The callback runs under the store lock and must not call the store.
func (s *Store) UpdateBotItem(id string, change func(*protocol.BotItem) bool) (protocol.BotItem, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok, err := s.getBotItem(s.db, id)
	if err != nil || !ok || !change(&item) {
		return item, false, err
	}
	saved, err := s.saveBotItem(item, nil)
	if err == nil && s.cache != nil {
		s.cache.afterSaveBotItem(saved.BotID, saved.Number)
	}
	return saved, err == nil, err
}

func (s *Store) getBotItem(db *sql.DB, id string) (protocol.BotItem, bool, error) {
	var gen uint64
	if s.cache != nil {
		if entry, ok, g := s.cache.getBotItem(id); ok {
			if entry.hasRaw {
				var item protocol.BotItem
				if err := unmarshalStoreJSON(entry.raw, &item); err != nil {
					return protocol.BotItem{}, false, err
				}
				return item, true, nil
			}
			return entry.item, true, nil
		} else {
			gen = g
		}
	}
	var (
		raw []byte
		err error
	)
	if db == s.roDB() && s.stmts != nil && s.stmts.getBotItem != nil {
		err = s.stmts.getBotItem.QueryRow(id).Scan(&raw)
	} else {
		err = db.QueryRow(`SELECT data FROM bot_items WHERE id = ?`, id).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.BotItem{}, false, nil
	}
	if err != nil {
		return protocol.BotItem{}, false, err
	}
	var item protocol.BotItem
	if err := unmarshalStoreJSON(raw, &item); err != nil {
		return protocol.BotItem{}, false, err
	}
	if s.cache != nil {
		s.cache.cacheBotItemRead(gen, item, raw)
	}
	return item, true, nil
}

func (s *Store) ListBotItems(req protocol.BotItemListRequest) ([]protocol.BotItem, error) {
	var gen uint64
	if s.cache != nil {
		if out, rawByIdx, ok, g := s.cache.getBotItemList(req); ok {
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
	if req.BotID != "" && req.GroupID == "" && req.Status == "" && !req.IncludeClosed && s.stmts != nil && s.stmts.listBotItemsByBotOpen != nil {
		rows, err = s.stmts.listBotItemsByBotOpen.Query(req.BotID)
	} else {
		var (
			clauses []string
			args    []any
		)
		if req.BotID != "" {
			clauses = append(clauses, "bot_id = ?")
			args = append(args, req.BotID)
		}
		if req.GroupID != "" {
			clauses = append(clauses, "group_id = ?")
			args = append(args, req.GroupID)
		}
		if req.Status != "" {
			clauses = append(clauses, "status = ?")
			args = append(args, string(req.Status))
		} else if !req.IncludeClosed {
			clauses = append(clauses, "status != ?")
			args = append(args, string(protocol.BotItemClosed))
		}
		query := `SELECT id, data FROM bot_items`
		if len(clauses) > 0 {
			query += ` WHERE ` + strings.Join(clauses, " AND ")
		}
		query += ` ORDER BY CASE status WHEN 'needs_you' THEN 0 WHEN 'in_progress' THEN 1 WHEN 'waiting' THEN 2 WHEN 'planned' THEN 3 ELSE 4 END, updated_at DESC`
		rows, err = s.roDB().Query(query, args...)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.BotItem, 0, 32)
	var cached []cachedBotItem
	var id, raw sql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var item protocol.BotItem
		if err := unmarshalStoreJSON(raw, &item); err != nil {
			s.tellUnreadable("bot_items", string(id), err)
			continue
		}
		out = append(out, item)
		if s.cache != nil {
			cached = append(cached, makeCachedBotItem(item, raw))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setBotItemList(req, gen, cached)
	}
	return out, nil
}

func (s *Store) DeleteBotItem(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(`DELETE FROM bot_items WHERE id = ?`, id); err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.invalidateBotItemMaxNum("")
		s.cache.invalidateBotItems()
	}
	return nil
}

// --- Bot Suggestions (Look Around) ---

func (s *Store) SaveBotSuggestion(sug protocol.BotSuggestion) (protocol.BotSuggestion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if sug.CreatedAt.IsZero() {
		sug.CreatedAt = now
	}
	sug.UpdatedAt = now
	pb, raw, err := encodePooledJSON(&sug)
	if err != nil {
		return sug, err
	}
	defer putPooledJSON(pb)
	if s.stmts != nil && s.stmts.upsertBotSuggestion != nil {
		_, err = s.stmts.upsertBotSuggestion.Exec(sug.ID, sug.BotID, string(sug.Status), bytesToString(raw), now.UnixNano())
	} else {
		_, err = s.db.Exec(
			`INSERT INTO bot_suggestions(id, bot_id, status, data, updated_at) VALUES(?,?,?,?,?)
			 ON CONFLICT(id) DO UPDATE SET status=excluded.status, data=excluded.data, updated_at=excluded.updated_at`,
			sug.ID, sug.BotID, string(sug.Status), bytesToString(raw), now.UnixNano(),
		)
	}
	if err == nil && s.cache != nil {
		s.cache.setBotSuggestion(sug)
	}
	return sug, err
}

func (s *Store) GetBotSuggestion(id string) (protocol.BotSuggestion, bool, error) {
	var gen uint64
	if s.cache != nil {
		if sug, ok, g := s.cache.getBotSuggestion(id); ok {
			return sug, true, nil
		} else {
			gen = g
		}
	}
	var (
		raw []byte
		err error
	)
	if s.stmts != nil && s.stmts.getBotSuggestion != nil {
		err = s.stmts.getBotSuggestion.QueryRow(id).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT data FROM bot_suggestions WHERE id = ?`, id).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.BotSuggestion{}, false, nil
	}
	if err != nil {
		return protocol.BotSuggestion{}, false, err
	}
	var sug protocol.BotSuggestion
	if err := unmarshalStoreJSON(raw, &sug); err != nil {
		return protocol.BotSuggestion{}, false, err
	}
	if s.cache != nil {
		s.cache.cacheBotSuggestionRead(gen, sug)
	}
	return sug, true, nil
}

func (s *Store) ListBotSuggestions(botID string, includeResolved bool) ([]protocol.BotSuggestion, error) {
	var gen uint64
	if s.cache != nil {
		if list, ok, g := s.cache.getBotSuggestionList(botID, includeResolved); ok {
			return list, nil
		} else {
			gen = g
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if includeResolved {
		if s.stmts != nil && s.stmts.listBotSugsAll != nil {
			rows, err = s.stmts.listBotSugsAll.Query(botID)
		} else {
			rows, err = s.roDB().Query(`SELECT id, data FROM bot_suggestions WHERE bot_id = ? ORDER BY updated_at DESC`, botID)
		}
	} else {
		if s.stmts != nil && s.stmts.listBotSugsOpen != nil {
			rows, err = s.stmts.listBotSugsOpen.Query(botID)
		} else {
			rows, err = s.roDB().Query(`SELECT id, data FROM bot_suggestions WHERE bot_id = ? AND status = ? ORDER BY updated_at DESC`, botID, string(protocol.BotSuggestionOpen))
		}
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.BotSuggestion, 0)
	var id, raw sql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var sug protocol.BotSuggestion
		if err := unmarshalStoreJSON(raw, &sug); err != nil {
			s.tellUnreadable("bot_suggestions", string(id), err)
			continue
		}
		out = append(out, sug)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setBotSuggestionList(botID, includeResolved, gen, out)
	}
	return out, nil
}

// --- Bot Groups ---

func (s *Store) SaveBotGroup(g protocol.BotGroup) (protocol.BotGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveBotGroupLocked(g)
}

// UpdateBotGroup changes the stored group under the write lock, so concurrent changes of different fields all survive; it reports false when the group does not exist.
func (s *Store) UpdateBotGroup(id string, change func(*protocol.BotGroup)) (protocol.BotGroup, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok, err := s.getBotGroup(s.db, id)
	if err != nil || !ok {
		return protocol.BotGroup{}, false, err
	}
	change(&g)
	saved, err := s.saveBotGroupLocked(g)
	return saved, true, err
}

// ProjectTeam reads the same group that owns the chat and its shared memory. A group whose last bot was deleted is no team, since nobody in it could take the work.
func (s *Store) ProjectTeam(projectID string) (protocol.BotGroup, error) {
	if projectID == "" {
		return protocol.BotGroup{}, nil
	}
	var raw []byte
	err := s.roDB().QueryRow("SELECT data FROM bot_groups WHERE CASE WHEN json_valid(data) THEN json_extract(data, '$.projectId') = ? END", projectID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.BotGroup{}, nil
	}
	if err != nil {
		return protocol.BotGroup{}, err
	}
	var g protocol.BotGroup
	if err := unmarshalStoreJSON(raw, &g); err != nil {
		return protocol.BotGroup{}, err
	}
	if len(g.MemberBotIDs) == 0 {
		return protocol.BotGroup{}, nil
	}
	return g, nil
}

func (s *Store) saveBotGroupLocked(g protocol.BotGroup) (protocol.BotGroup, error) {
	// Serialize competing assignments with the group write, including two simultaneous creates.
	if id := g.ProjectKey(); id != "" {
		var taken bool
		if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM bot_groups WHERE id <> ? AND CASE WHEN json_valid(data) THEN json_extract(data, '$.projectId') = ? END)", g.ID, id).Scan(&taken); err != nil {
			return g, err
		}
		if taken {
			return g, errors.New("this project already has a team")
		}
	}
	now := time.Now().UTC()
	if g.CreatedAt.IsZero() {
		g.CreatedAt = now
	}
	g.UpdatedAt = now
	pb, raw, err := encodePooledJSON(&g)
	if err != nil {
		return g, err
	}
	defer putPooledJSON(pb)
	_, err = s.db.Exec(
		`INSERT INTO bot_groups(id, name, data, updated_at) VALUES(?,?,?,?)
		 ON CONFLICT(id) DO UPDATE SET name=excluded.name, data=excluded.data, updated_at=excluded.updated_at`,
		g.ID, g.Name, bytesToString(raw), now.UnixNano(),
	)
	return g, err
}

func (s *Store) GetBotGroup(id string) (protocol.BotGroup, bool, error) {
	return s.getBotGroup(s.roDB(), id)
}

func (s *Store) getBotGroup(db *sql.DB, id string) (protocol.BotGroup, bool, error) {
	var raw []byte
	err := db.QueryRow(`SELECT data FROM bot_groups WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.BotGroup{}, false, nil
	}
	if err != nil {
		return protocol.BotGroup{}, false, err
	}
	var g protocol.BotGroup
	if err := unmarshalStoreJSON(raw, &g); err != nil {
		return protocol.BotGroup{}, false, err
	}
	return g, true, nil
}

func (s *Store) ListBotGroups() ([]protocol.BotGroup, error) {
	rows, err := s.roDB().Query(`SELECT id, data FROM bot_groups ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.BotGroup, 0)
	for rows.Next() {
		var id, raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var g protocol.BotGroup
		if err := unmarshalStoreJSON(raw, &g); err != nil {
			s.tellUnreadable("bot_groups", string(id), err)
			continue
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) DeleteBotGroup(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM bot_group_messages WHERE group_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM bot_groups WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) AppendBotGroupMessage(msg protocol.BotGroupMessage) (protocol.BotGroupMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = time.Now().UTC()
	}
	pb, raw, err := encodePooledJSON(&msg)
	if err != nil {
		return msg, err
	}
	defer putPooledJSON(pb)
	_, err = s.db.Exec(
		`INSERT INTO bot_group_messages(id, group_id, data, created_at) VALUES(?,?,?,?)`,
		msg.ID, msg.GroupID, bytesToString(raw), msg.CreatedAt.UnixNano(),
	)
	return msg, err
}

func (s *Store) ListBotGroupMessages(groupID string, limit int) ([]protocol.BotGroupMessage, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.roDB().Query(
		`SELECT id, data FROM (SELECT id, data, created_at FROM bot_group_messages WHERE group_id = ? ORDER BY created_at DESC LIMIT ?) ORDER BY created_at ASC`,
		groupID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.BotGroupMessage, 0)
	for rows.Next() {
		var id, raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var m protocol.BotGroupMessage
		if err := unmarshalStoreJSON(raw, &m); err != nil {
			s.tellUnreadable("bot_group_messages", string(id), err)
			continue
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) GetBotGroupMessage(id string) (protocol.BotGroupMessage, bool, error) {
	var raw []byte
	err := s.roDB().QueryRow(`SELECT data FROM bot_group_messages WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.BotGroupMessage{}, false, nil
	}
	if err != nil {
		return protocol.BotGroupMessage{}, false, err
	}
	var m protocol.BotGroupMessage
	if err := unmarshalStoreJSON(raw, &m); err != nil {
		return protocol.BotGroupMessage{}, false, err
	}
	return m, true, nil
}

func (s *Store) ClearBotGroupMessages(groupID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM bot_group_messages WHERE group_id = ?`, groupID)
	return err
}

// --- Bot Access Control (Who Can Ask) ---

func (s *Store) SaveBotAccessRule(rule protocol.BotAccessRule) (protocol.BotAccessRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rule.AddedAt.IsZero() {
		rule.AddedAt = time.Now().UTC()
	}
	pb, raw, err := encodePooledJSON(&rule)
	if err != nil {
		return rule, err
	}
	defer putPooledJSON(pb)
	principal := strings.ToLower(strings.TrimSpace(rule.Principal))
	if s.stmts != nil && s.stmts.upsertBotAccessRule != nil {
		_, err = s.stmts.upsertBotAccessRule.Exec(rule.ID, rule.BotID, string(rule.Source), principal, bytesToString(raw), rule.AddedAt.UnixNano())
	} else {
		_, err = s.db.Exec(
			`INSERT INTO bot_access_rules(id, bot_id, source, principal, data, added_at) VALUES(?,?,?,?,?,?)
			 ON CONFLICT(bot_id, source, principal) DO UPDATE SET id=excluded.id, data=excluded.data, added_at=excluded.added_at`,
			rule.ID, rule.BotID, string(rule.Source), principal, bytesToString(raw), rule.AddedAt.UnixNano(),
		)
	}
	if err == nil && s.cache != nil {
		s.cache.invalidateBotAccessRules(rule.BotID)
	}
	return rule, err
}

func (s *Store) ListBotAccessRules(botID string) ([]protocol.BotAccessRule, error) {
	var gen uint64
	if s.cache != nil {
		if list, ok, g := s.cache.getBotAccessRules(botID); ok {
			return list, nil
		} else {
			gen = g
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listBotAccessRules != nil {
		rows, err = s.stmts.listBotAccessRules.Query(botID)
	} else {
		rows, err = s.roDB().Query(`SELECT id, data FROM bot_access_rules WHERE bot_id = ? ORDER BY added_at ASC`, botID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.BotAccessRule, 0)
	var id, raw sql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var r protocol.BotAccessRule
		if err := unmarshalStoreJSON(raw, &r); err != nil {
			s.tellUnreadable("bot_access_rules", string(id), err)
			continue
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setBotAccessRules(botID, gen, out)
	}
	return out, nil
}

func (s *Store) DeleteBotAccessRule(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Rules added again by earlier versions carry their new id in data only.
	res, err := s.db.Exec(`DELETE FROM bot_access_rules WHERE id = ?1 OR CASE WHEN json_valid(data) THEN json_extract(data, '$.id') = ?1 ELSE 0 END`, id)
	err = deleted(res, err, "access rule", id)
	if err == nil && s.cache != nil {
		s.cache.invalidateBotAccessRules("")
	}
	return err
}

func (s *Store) ClearBotAccessRules(botID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM bot_access_rules WHERE bot_id = ?`, botID)
	if err == nil && s.cache != nil {
		s.cache.invalidateBotAccessRules(botID)
	}
	return err
}

// --- Bot Connectors ---

func (s *Store) SaveBotConnector(conn protocol.BotConnector, webhookSecret string) (protocol.BotConnector, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	conn.UpdatedAt = now
	pb, raw, err := encodePooledJSON(&conn)
	if err != nil {
		return conn, err
	}
	defer putPooledJSON(pb)
	if webhookSecret != "" {
		if s.stmts != nil && s.stmts.upsertBotConnectorSecret != nil {
			_, err = s.stmts.upsertBotConnectorSecret.Exec(conn.ID, conn.BotID, string(conn.Kind), webhookSecret, bytesToString(raw), now.UnixNano())
		} else {
			_, err = s.db.Exec(
				`INSERT INTO bot_connectors(id, bot_id, kind, webhook_secret, data, updated_at) VALUES(?,?,?,?,?,?)
				 ON CONFLICT(id) DO UPDATE SET kind=excluded.kind, webhook_secret=excluded.webhook_secret, data=excluded.data, updated_at=excluded.updated_at`,
				conn.ID, conn.BotID, string(conn.Kind), webhookSecret, bytesToString(raw), now.UnixNano(),
			)
		}
	} else {
		if s.stmts != nil && s.stmts.upsertBotConnectorNoSecret != nil {
			_, err = s.stmts.upsertBotConnectorNoSecret.Exec(conn.ID, conn.BotID, string(conn.Kind), bytesToString(raw), now.UnixNano())
		} else {
			_, err = s.db.Exec(
				`INSERT INTO bot_connectors(id, bot_id, kind, webhook_secret, data, updated_at) VALUES(?,?,?,'',?,?)
				 ON CONFLICT(id) DO UPDATE SET kind=excluded.kind, data=excluded.data, updated_at=excluded.updated_at`,
				conn.ID, conn.BotID, string(conn.Kind), bytesToString(raw), now.UnixNano(),
			)
		}
	}
	if err == nil && s.cache != nil {
		s.cache.invalidateBotConnectors(conn.ID, conn.BotID)
	}
	return conn, err
}

// ChangeBotConnectorSecrets saves for each connector with a secret what change returns for it, and leaves nothing of the replaced ones in the database file.
func (s *Store) ChangeBotConnectorSecrets(change func(id, secret string) (string, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT id, webhook_secret FROM bot_connectors WHERE webhook_secret <> ''`)
	if err != nil {
		return err
	}
	defer rows.Close()
	changed := map[string]string{}
	for rows.Next() {
		var id, old string
		if err := rows.Scan(&id, &old); err != nil {
			return err
		}
		secret, err := change(id, old)
		if err != nil {
			return err
		}
		if secret != old {
			changed[id] = secret
		}
	}
	if err := rows.Err(); err != nil || len(changed) == 0 {
		return err
	}
	// Without it, SQLite only marks the place of an old value as free. The database has one connection for writing.
	var before int
	if err := s.db.QueryRow(`PRAGMA secure_delete`).Scan(&before); err != nil {
		return err
	}
	if _, err := s.db.Exec(`PRAGMA secure_delete = ON`); err != nil {
		return err
	}
	defer s.db.Exec(fmt.Sprintf(`PRAGMA secure_delete = %d`, before))
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for id, secret := range changed {
		if _, err := tx.Exec(`UPDATE bot_connectors SET webhook_secret = ? WHERE id = ?`, secret, id); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.cache != nil {
		for id := range changed {
			s.cache.invalidateBotConnectors(id, "")
		}
	}
	// The write-ahead log holds the old pages until it starts again.
	_, err = s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	return err
}

// UpdateBotConnector changes a connector as it is saved now and keeps its secret, so that settings saved meanwhile stay. A connector that is gone stays gone. change returns false to leave it as it is.
func (s *Store) UpdateBotConnector(id string, change func(*protocol.BotConnector) bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var raw []byte
	err := s.db.QueryRow(`SELECT data FROM bot_connectors WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		if s.cache != nil {
			s.cache.invalidateBotConnectors(id, "")
		}
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var conn protocol.BotConnector
	if err := unmarshalStoreJSON(raw, &conn); err != nil {
		return false, err
	}
	if !change(&conn) {
		return false, nil
	}
	conn.UpdatedAt = time.Now().UTC()
	pb, encoded, err := encodePooledJSON(&conn)
	if err != nil {
		return false, err
	}
	defer putPooledJSON(pb)
	res, err := s.db.Exec(`UPDATE bot_connectors SET data = ?, updated_at = ? WHERE id = ?`, bytesToString(encoded), conn.UpdatedAt.UnixNano(), id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err == nil && s.cache != nil {
		s.cache.invalidateBotConnectors(id, conn.BotID)
	}
	return n == 1, err
}

func (s *Store) GetBotConnector(id string) (protocol.BotConnector, string, bool, error) {
	var gen uint64
	if s.cache != nil {
		if c, sec, found, hit, g := s.cache.getBotConnector(id); hit {
			return c, sec, found, nil
		} else {
			gen = g
		}
	}
	var (
		raw    []byte
		secret string
		err    error
	)
	if s.stmts != nil && s.stmts.getBotConnector != nil {
		err = s.stmts.getBotConnector.QueryRow(id).Scan(&raw, &secret)
	} else {
		err = s.roDB().QueryRow(`SELECT data, webhook_secret FROM bot_connectors WHERE id = ?`, id).Scan(&raw, &secret)
	}
	if errors.Is(err, sql.ErrNoRows) {
		if s.cache != nil {
			s.cache.cacheBotConnectorRead(gen, id, protocol.BotConnector{}, "", false)
		}
		return protocol.BotConnector{}, "", false, nil
	}
	if err != nil {
		return protocol.BotConnector{}, "", false, err
	}
	var c protocol.BotConnector
	if err := unmarshalStoreJSON(raw, &c); err != nil {
		return protocol.BotConnector{}, "", false, err
	}
	if s.cache != nil {
		s.cache.cacheBotConnectorRead(gen, id, c, secret, true)
	}
	return c, secret, true, nil
}

func (s *Store) ListBotConnectors(botID string) ([]protocol.BotConnector, error) {
	var gen uint64
	if s.cache != nil {
		if list, ok, g := s.cache.getBotConnectorList(botID); ok {
			return list, nil
		} else {
			gen = g
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listBotConnectors != nil {
		rows, err = s.stmts.listBotConnectors.Query(botID)
	} else {
		rows, err = s.roDB().Query(`SELECT id, data FROM bot_connectors WHERE bot_id = ? ORDER BY updated_at DESC`, botID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.BotConnector, 0)
	var id, raw sql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var c protocol.BotConnector
		if err := unmarshalStoreJSON(raw, &c); err != nil {
			s.tellUnreadable("bot_connectors", string(id), err)
			continue
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setBotConnectorList(botID, gen, out)
	}
	return out, nil
}

func (s *Store) DeleteBotConnector(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(`DELETE FROM bot_chats WHERE connector_id = ?`, id); err != nil {
		return err
	}
	res, err := s.db.Exec(`DELETE FROM bot_connectors WHERE id = ?`, id)
	err = deleted(res, err, "connector", id)
	if err == nil && s.cache != nil {
		s.cache.invalidateBotConnectors(id, "")
		s.cache.invalidateBotChats()
	}
	return err
}

// BotChat is a chat in which somebody who may ask a bot wrote to it.
type BotChat struct {
	Address     string `json:"address"`
	ConnectorID string `json:"connectorId"`
	// Chat and Thread are what the chat service calls it.
	Chat   string `json:"chat"`
	Thread string `json:"thread,omitempty"`
	// PersonID, Username and Person are who wrote last.
	PersonID string `json:"personId"`
	Username string `json:"username,omitempty"`
	Person   string `json:"person,omitempty"`
	// Place is the name of a group.
	Place string    `json:"place,omitempty"`
	At    time.Time `json:"at"`
	BotChatSettings
}

// BotChatSettings are what was set for a chat, which stays when somebody writes there.
type BotChatSettings struct {
	// Model is the model that somebody chose in the chat, while the bot has the provider and model of ModelInsteadOf.
	Model          string `json:"model,omitempty"`
	ModelInsteadOf string `json:"modelInsteadOf,omitempty"`
	// ProjectID and Prompt are those of protocol.BotChat.
	ProjectID string `json:"projectId,omitempty"`
	Prompt    string `json:"prompt,omitempty"`
	// ProjectAsked is set once the owner was told that no project is chosen for a connector.
	ProjectAsked bool `json:"projectAsked,omitempty"`
}

func (s *Store) getBotChatLocked(address string) (BotChat, bool, error) {
	if s.cache != nil {
		if c, found, hit, _ := s.cache.getBotChat(address); hit {
			return c, found, nil
		}
	}
	var raw []byte
	err := s.db.QueryRow(`SELECT data FROM bot_chats WHERE address = ?`, address).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return BotChat{}, false, nil
	}
	if err != nil {
		return BotChat{}, false, err
	}
	var c BotChat
	if err := unmarshalStoreJSON(raw, &c); err != nil {
		return BotChat{}, false, err
	}
	return c, true, nil
}

// SaveBotChat notes who wrote in a chat last. Its settings stay as they are.
func (s *Store) SaveBotChat(c BotChat) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, _, err := s.getBotChatLocked(c.Address)
	if err != nil {
		return err
	}
	c.BotChatSettings = old.BotChatSettings
	return s.putBotChat(c)
}

// UpdateBotChat changes the settings of a chat.
func (s *Store) UpdateBotChat(address string, change func(*BotChatSettings)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok, err := s.getBotChatLocked(address)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no chat %q", address)
	}
	change(&c.BotChatSettings)
	return s.putBotChat(c)
}

func (s *Store) putBotChat(c BotChat) error {
	pb, raw, err := encodePooledJSON(&c)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	if s.stmts != nil && s.stmts.upsertBotChat != nil {
		_, err = s.stmts.upsertBotChat.Exec(c.Address, c.ConnectorID, bytesToString(raw), c.At.UnixNano())
	} else {
		_, err = s.db.Exec(
			`INSERT INTO bot_chats(address, connector_id, data, updated_at) VALUES(?,?,?,?)
			 ON CONFLICT(address) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`,
			c.Address, c.ConnectorID, bytesToString(raw), c.At.UnixNano(),
		)
	}
	if err == nil && s.cache != nil {
		s.cache.setBotChat(c)
	}
	return err
}

// ListBotChats returns the chats of a connector in which somebody wrote last.
func (s *Store) ListBotChats(connectorID string, limit int) ([]BotChat, error) {
	var gen uint64
	if s.cache != nil {
		if list, ok, g := s.cache.getBotChatList(connectorID, limit); ok {
			return list, nil
		} else {
			gen = g
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listBotChats != nil {
		rows, err = s.stmts.listBotChats.Query(connectorID, limit)
	} else {
		rows, err = s.roDB().Query(`SELECT address, data FROM bot_chats WHERE connector_id = ? ORDER BY updated_at DESC LIMIT ?`, connectorID, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BotChat
	var address, raw sql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&address, &raw); err != nil {
			return nil, err
		}
		var c BotChat
		if err := unmarshalStoreJSON(raw, &c); err != nil {
			s.tellUnreadable("bot_chats", string(address), err)
			continue
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setBotChatList(connectorID, limit, gen, out)
	}
	return out, nil
}

func (s *Store) GetBotChat(address string) (BotChat, bool, error) {
	var gen uint64
	if s.cache != nil {
		if c, found, hit, g := s.cache.getBotChat(address); hit {
			return c, found, nil
		} else {
			gen = g
		}
	}
	var (
		raw []byte
		err error
	)
	if s.stmts != nil && s.stmts.getBotChat != nil {
		err = s.stmts.getBotChat.QueryRow(address).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT data FROM bot_chats WHERE address = ?`, address).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		if s.cache != nil {
			s.cache.cacheBotChatRead(gen, address, BotChat{}, false)
		}
		return BotChat{}, false, nil
	}
	if err != nil {
		return BotChat{}, false, err
	}
	var c BotChat
	if err := unmarshalStoreJSON(raw, &c); err != nil {
		return BotChat{}, false, err
	}
	if s.cache != nil {
		s.cache.cacheBotChatRead(gen, address, c, true)
	}
	return c, true, nil
}

func (s *Store) SaveStudioReport(report protocol.StudioReport) error {
	pb, raw, err := encodePooledJSON(&report)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	key := report.At.Format("2006-01-02") + "/" + map[string]string{"morning": "09", "evening": "18", "week": "19"}[report.Period]
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec("INSERT INTO studio_reports(id,data) VALUES(?,?) ON CONFLICT(id) DO NOTHING", key, bytesToString(raw))
	return err
}

func (s *Store) StudioReports() ([]protocol.StudioReport, error) {
	rows, err := s.roDB().Query("SELECT id, data FROM studio_reports ORDER BY id DESC LIMIT 16")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var reports []protocol.StudioReport
	for rows.Next() {
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var r protocol.StudioReport
		if err := unmarshalStoreJSON(raw, &r); err != nil {
			s.tellUnreadable("studio_reports", id, err)
			continue
		}
		reports = append(reports, r)
	}
	return reports, rows.Err()
}

// StudioStaff returns the people of the company whose record can be read. The others are in StudioRoster.
func (s *Store) StudioStaff() ([]protocol.StudioEmployee, error) {
	staff, _, err := s.StudioRoster()
	return staff, err
}

// StudioRoster returns the people of the company, and with only their ID and desk those whose record does not parse. Their desks stay taken.
func (s *Store) StudioRoster() (staff, unreadable []protocol.StudioEmployee, err error) {
	rows, err := s.roDB().Query("SELECT id, room, seat, data FROM studio_employees ORDER BY room, seat")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, roomKey string
		var seat int
		var raw []byte
		if err := rows.Scan(&id, &roomKey, &seat, &raw); err != nil {
			return nil, nil, err
		}
		var employee protocol.StudioEmployee
		if err := unmarshalStoreJSON(raw, &employee); err != nil {
			s.tellUnreadable("studio_employees", id, err)
			room, level := studioRoomOf(roomKey)
			unreadable = append(unreadable, protocol.StudioEmployee{ID: id, Room: room, Level: level, Upper: level > 0, Seat: seat})
			continue
		}
		staff = append(staff, employee)
	}
	return staff, unreadable, rows.Err()
}

// studioRoomKey is the room of a desk with its storey. Headquarters keep the unqualified key that they had before there were storeys.
func studioRoomKey(employee *protocol.StudioEmployee) string {
	if !employee.Upper {
		return employee.Room
	}
	return strconv.Itoa(employee.Level+1) + "/" + employee.Room
}

// studioRoomOf is the reverse of studioRoomKey.
func studioRoomOf(key string) (room string, level int) {
	if storey, name, ok := strings.Cut(key, "/"); ok {
		if n, err := strconv.Atoi(storey); err == nil {
			return name, n - 1
		}
	}
	return key, 0
}

func (s *Store) SaveStudioEmployee(employee protocol.StudioEmployee) error {
	return s.SaveStudioEmployees([]protocol.StudioEmployee{employee})
}

// SaveStudioEmployees commits a recruitment round as a single unit, even when departments share a hiring plan.
func (s *Store) SaveStudioEmployees(staff []protocol.StudioEmployee) error {
	if len(staff) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	pb := getPooledJSONBuf()
	defer putPooledJSON(pb)
	for i := range staff {
		employee := &staff[i]
		pb.buf.Reset()
		if _, _, err := pb.encode(employee); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO studio_employees(id,room,seat,data) VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET room=excluded.room, seat=excluded.seat, data=excluded.data", employee.ID, studioRoomKey(employee), employee.Seat, pb.buf.Bytes()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteStudioLead frees the head seat a bot holds. The bot itself and any specialist record stay.
func (s *Store) DeleteStudioLead(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM studio_employees WHERE id = ? AND seat = 0`, id)
	return err
}

// The Studio service serializes the read-modify-write sequence for these small account snapshots.
func (s *Store) StudioAccount(id string, out any) error {
	var data []byte
	err := s.roDB().QueryRow("SELECT data FROM studio_accounts WHERE id=?", id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return unmarshalStoreJSON(data, out)
}

func (s *Store) SaveStudioAccount(id string, v any) error {
	pb, data, err := encodePooledJSON(v)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec("INSERT INTO studio_accounts(id,data) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data", id, bytesToString(data))
	return err
}
