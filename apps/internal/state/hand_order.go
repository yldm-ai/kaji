package state

import (
	"context"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// canOrder reports whether the active host keeps an order by hand and lets this app change it (tracked).
func (s *AppState) canOrder(perm protocol.DaemonPermission) bool {
	info := s.ServerInfo.Get()
	return info.Features.HandOrder && info.Access.Allows(perm)
}

// saveOrder sends a new order that the app already shows. One is on its way at a time, so that they arrive as they were made. failed brings back what the host has.
func (s *AppState) saveOrder(saving *core.Signal[bool], send func(context.Context, *client.Client) error, failed func()) {
	cl := s.Client()
	saving.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := send(ctx, cl)
		s.Scope.Post(func() {
			saving.Set(false)
			if err != nil && s.Client() == cl {
				s.NotifyError(err.Error())
				failed()
			}
		})
	}()
}

// CanOrder reports whether the user can put the bots in order by hand (tracked).
func (b *BotsState) CanOrder() bool { return b.app.canOrder(protocol.PermWorkspaceWrite) }

// SortedIDs are the IDs of SortedBots (tracked).
func (b *BotsState) SortedIDs() []string {
	list := b.SortedBots()
	ids := make([]string, len(list))
	for i, bot := range list {
		ids[i] = bot.ID
	}
	return ids
}

// Move puts the bot id at the place of the bot to, on every device.
func (b *BotsState) Move(id, to string) {
	next, ok := protocol.MoveInOrder(core.Untracked(b.app.Scope, b.SortedIDs), id, to)
	if !ok || b.Ordering.GetUntracked() || b.app.askedClient() == nil {
		return
	}
	b.ApplyOrder(next)
	b.app.saveOrder(b.Ordering, func(ctx context.Context, cl *client.Client) error { return cl.OrderBots(ctx, next) }, b.Refresh)
}

// ApplyOrder shows the bots in the order of ids, those without a place after them. A list asked for before has the old order, which gives way to this one (Refresh).
func (b *BotsState) ApplyOrder(ids []string) {
	b.order, b.orderAt = ids, b.writes.Add(1)
	list := slices.Clone(b.Bots.GetUntracked())
	placeBots(list, ids)
	b.Bots.Set(list)
}

// placeBots gives each bot of list its place in ids.
func placeBots(list []protocol.Bot, ids []string) {
	if len(list) > 4 && len(ids) > 8 {
		pos := make(map[string]int, len(ids))
		for i, id := range ids {
			if _, exists := pos[id]; !exists {
				pos[id] = i + 1
			}
		}
		for i := range list {
			list[i].Order = pos[list[i].ID]
		}
		return
	}
	for i := range list {
		list[i].Order = slices.Index(ids, list[i].ID) + 1
	}
}

// Names are the names of the listed prompts (tracked).
func (p *PromptsState) Names() []string {
	list := p.List.Get()
	names := make([]string, len(list))
	for i, sp := range list {
		names[i] = sp.Name
	}
	return names
}

// CanOrder reports whether the user can put the saved prompts in order by hand (tracked).
func (p *PromptsState) CanOrder() bool { return p.app.canOrder(protocol.PermDaemonManage) }

// Move puts the prompt name at the place of the prompt to, on every device.
func (p *PromptsState) Move(name, to string) {
	next, ok := protocol.MoveInOrder(core.Untracked(p.app.Scope, p.Names), name, to)
	if !ok || p.Ordering.GetUntracked() || p.app.askedClient() == nil {
		return
	}
	list := slices.Clone(p.List.GetUntracked())
	rank := make(map[string]int, len(next))
	for i, n := range next {
		if _, exists := rank[n]; !exists {
			rank[n] = i + 1
		}
	}
	slices.SortStableFunc(list, func(a, b protocol.SavedPrompt) int {
		return rank[a.Name] - rank[b.Name]
	})
	// A list asked for before the move has the old order.
	p.listGen++
	p.List.Set(list)
	p.app.saveOrder(p.Ordering, func(ctx context.Context, cl *client.Client) error { return cl.OrderPrompts(ctx, next) }, p.Refresh)
}
