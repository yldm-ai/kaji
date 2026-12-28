package protocol

import (
	"cmp"
	"slices"
	"strings"
)

// The order the user gives saved prompts and bots by hand. The host keeps it, so that it is the same in every connected app. ServerFeatures.HandOrder says that a daemon knows these requests.
const (
	MsgPromptOrderReq  = "prompt.order.request"
	MsgPromptOrderResp = "prompt.order.response"
	MsgBotOrderReq     = "bot.order.request"
	MsgBotOrderResp    = "bot.order.response"
	// MsgBotsOrderedEvent carries a BotsOrderedEvent. A new order of the prompts comes as MsgPromptsChangedEvent.
	MsgBotsOrderedEvent = "bot.ordered"
)

// HandOrderMax caps how many places an order holds.
const HandOrderMax = 5000

// OrderRequest gives an order by hand: the names of saved prompts, or the IDs of bots, first to last. What it leaves out keeps the place it had.
type OrderRequest struct {
	IDs []string `json:"ids"`
}

// BotsOrderedEvent holds the bots that have a place by hand, first to last.
type BotsOrderedEvent struct {
	BotIDs []string `json:"botIds"`
}

// MergeOrder is the order kept with given applied: the places that given's entries have in kept go to them in given's order, and those that had none follow at the end. A list that does not show everything, as the prompts of one repository, leaves the others where they were.
func MergeOrder(kept, given []string) []string {
	clean := func(list []string) []string {
		out, seen := make([]string, 0, len(list)), make(map[string]bool, len(list))
		for _, id := range list {
			if id = strings.TrimSpace(id); id != "" && !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
		return out
	}
	kept, given = clean(kept), clean(given)
	moves := make(map[string]bool, len(given))
	for _, id := range given {
		moves[id] = true
	}
	next := 0
	for i, id := range kept {
		if moves[id] {
			kept[i] = given[next]
			next++
		}
	}
	return append(kept, given[next:]...)
}

// MoveInOrder is ids with id at the place of to, and whether that is a move at all.
func MoveInOrder(ids []string, id, to string) ([]string, bool) {
	from, at := slices.Index(ids, id), slices.Index(ids, to)
	if from < 0 || at < 0 || from == at {
		return nil, false
	}
	next := slices.Delete(slices.Clone(ids), from, from+1)
	return slices.Insert(next, at, id), true
}

// SortBots sorts bots as every list shows them: those with a place by hand first, then the main bot, then the others in the order they were made.
func SortBots(bots []Bot) {
	slices.SortStableFunc(bots, func(a, b Bot) int {
		if (a.Order > 0) != (b.Order > 0) {
			if a.Order > 0 {
				return -1
			}
			return 1
		}
		if a.IsPrimary != b.IsPrimary && a.Order == 0 {
			if a.IsPrimary {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.Order, b.Order), a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
}
