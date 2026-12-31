package state

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// topicSortTimeout is how long the app waits for the host to sort its workspaces, which goes on without it.
const topicSortTimeout = 10 * time.Minute

// TopicEdit is the topic whose name is being typed: a new one for WorkspaceIDs, or a new name for Topic.
type TopicEdit struct {
	WorkspaceIDs []string
	Topic        string
}

// TopicsState groups the workspaces of a host by topic. The host's metadata model sorts them once the user switched that on, and what the user sorts stays.
type TopicsState struct {
	app *AppState
	// Edit is what the name dialog is for; it is open while it is set.
	Edit *core.Signal[*TopicEdit]
	// ByHand is set once the user put the offer to have a model sort away, on this device.
	ByHand *core.Persisted[bool]
	// sorting is the host that sorts its workspaces at the user's request, "" for none.
	sorting *core.Signal[string]
}

func newTopicsState(cx *core.Scope, app *AppState) *TopicsState {
	return &TopicsState{app: app, Edit: core.NewSignal(cx, (*TopicEdit)(nil)), ByHand: core.NewPersisted(cx, "kaji.topicsByHand", false, core.PersistOptions{}), sorting: core.NewSignal(cx, "")}
}

// On reports whether the host sorts its workspaces by itself. Reactive.
func (t *TopicsState) On() bool { return t.app.DaemonConfig.Get().MetadataGeneration.SortTopics }

// Sorting reports whether the host is sorting its workspaces at the user's request. Reactive.
func (t *TopicsState) Sorting() bool {
	host := t.sorting.Get()
	return host != "" && host == t.app.ActiveHostID.Get()
}

// MaySwitch reports whether this device may switch the host's sorting on and off. Reactive.
func (t *TopicsState) MaySwitch() bool {
	return t.app.ConnStatus.Get() == "connected" && t.app.ConfigKnown() && t.app.ServerInfo.Get().Access.Allows(protocol.PermDaemonManage)
}

// OfferShown reports whether the list grouped by topic says that a model can sort it, until the user puts that away, or that it does so now. Reactive.
func (t *TopicsState) OfferShown() bool {
	return t.app.Shell.GroupingNow() == SidebarGroupTopic && (t.Sorting() || !t.On() && !t.ByHand.Get() && t.MaySwitch())
}

// ModelName is the model the user chose for short texts, "" while Kaji picks one. Reactive.
func (t *TopicsState) ModelName() string {
	list := t.app.DaemonConfig.Get().MetadataGeneration.Providers
	if len(list) == 0 {
		return ""
	}
	first := list[0]
	for _, p := range t.app.Providers.Get() {
		if p.Provider != first.Provider {
			continue
		}
		for _, m := range p.Models {
			if m.ID == first.Model && m.Label != "" {
				return m.Label
			}
		}
		if first.Model == "" && p.Label != "" {
			return p.Label
		}
	}
	if first.Model != "" {
		return first.Model
	}
	return first.Provider
}

// Names are the topics of the host's workspaces, in the order of the list. Reactive.
func (t *TopicsState) Names() []string { return topicNames(t.app.Workspaces.Get()) }

func topicNames(workspaces []protocol.Workspace) []string {
	if len(workspaces) == 0 {
		return nil
	}
	var names []string
	var seen map[string]struct{}
	for i := range workspaces {
		if workspaces[i].Archived {
			continue
		}
		name := workspaces[i].Topic
		if name == "" {
			continue
		}
		if seen != nil {
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			names = append(names, name)
			continue
		}
		if slices.Contains(names, name) {
			continue
		}
		names = append(names, name)
		if len(names) > 8 {
			seen = make(map[string]struct{}, len(names)*2)
			for _, n := range names {
				seen[n] = struct{}{}
			}
		}
	}
	slices.SortFunc(names, compareTopics)
	return names
}

func compareTopics(a, b string) int {
	return cmp.Or(compareFoldASCII(a, b), strings.Compare(a, b))
}

// SetOn switches the host's sorting on or off, and has it sort what is there once it is on.
func (t *TopicsState) SetOn(cx *core.Scope, on bool) {
	t.app.UpdateDaemonConfigLabeled(locales.MetadataSaveError(cx), func(cfg *protocol.DaemonConfig) { cfg.MetadataGeneration.SortTopics = on }, func(protocol.DaemonConfig) {
		if on {
			t.Sort(false)
		}
	})
}

// Sort has the host sort the workspaces without a topic, and with anew all but those the user sorted.
func (t *TopicsState) Sort(anew bool) {
	cl, host := t.app.askedClient(), t.app.ActiveHostID.GetUntracked()
	if cl == nil || t.sorting.GetUntracked() == host {
		return
	}
	t.sorting.Set(host)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), topicSortTimeout)
		defer cancel()
		err := cl.SortTopics(ctx, anew)
		t.app.Scope.Post(func() {
			if t.sorting.GetUntracked() == host {
				t.sorting.Set("")
			}
			if err != nil {
				t.app.NotifyError(err.Error())
			}
		})
	}()
}

// Move gives workspaces a topic, "" for none.
func (t *TopicsState) Move(topic string, workspaceIDs ...string) {
	t.app.forWorkspaces(workspaceIDs, func(ctx context.Context, cl *client.Client, id string) error {
		ws, err := cl.SetWorkspaceTopic(ctx, id, topic)
		if err == nil {
			t.app.Scope.Post(func() { t.app.upsertWorkspace(ws) })
		}
		return err
	})
}

// Drop moves a workspace that was dragged to a topic, and the rest of the selection with it when it is selected.
func (t *TopicsState) Drop(topic, workspaceID string) {
	t.app.Scope.Untrack(func() {
		ids := t.app.Shell.SelectedIDs()
		if !slices.Contains(ids, workspaceID) {
			ids = []string{workspaceID}
		}
		t.Move(topic, ids...)
	})
}

// Rename gives the workspaces of a topic another one, or none when to is empty.
func (t *TopicsState) Rename(topic, to string) {
	cl := t.app.askedClient()
	if cl == nil || topic == "" || topic == to {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.RenameTopic(ctx, topic, to)
		t.app.Scope.Post(func() {
			if err != nil {
				t.app.NotifyError(err.Error())
			}
		})
	}()
}

// SaveEdit takes the name typed into the dialog and closes it.
func (t *TopicsState) SaveEdit(name string) {
	edit := t.Edit.GetUntracked()
	if name = protocol.CleanTopic(name); edit == nil || name == "" {
		return
	}
	t.Edit.Set(nil)
	if len(edit.WorkspaceIDs) > 0 {
		t.Move(name, edit.WorkspaceIDs...)
		return
	}
	t.Rename(edit.Topic, name)
}

// BuildWorkspaceTopicSections groups workspaces by their topic, in the order of the names, which stays while workspaces come and go. The ones without a topic are last. Each group keeps the order the workspaces are in.
func BuildWorkspaceTopicSections(workspaces []protocol.Workspace) []SidebarSection {
	if len(workspaces) == 0 {
		return nil
	}
	type topicGroup struct {
		name  string
		count int
	}
	var (
		slotStack [128]int
		wsSlot    []int
	)
	if len(workspaces) <= len(slotStack) {
		wsSlot = slotStack[:len(workspaces)]
	} else {
		wsSlot = make([]int, len(workspaces))
	}
	byTopic := make(map[string]int, min(len(workspaces), 32))
	var groups []topicGroup
	for i := range workspaces {
		name := workspaces[i].Topic
		slot, ok := byTopic[name]
		if !ok {
			slot = len(groups)
			byTopic[name] = slot
			groups = append(groups, topicGroup{name: name})
		}
		groups[slot].count++
		wsSlot[i] = slot
	}
	order := make([]int, len(groups))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(ai, bi int) int {
		a, b := groups[ai].name, groups[bi].name
		if a == "" || b == "" {
			return cmp.Compare(len(b), len(a))
		}
		return compareTopics(a, b)
	})
	// Build contiguous "topic:" + name key slab and one flat Workspace slab.
	keyBytes := 0
	for _, g := range groups {
		keyBytes += len("topic:") + len(g.name)
	}
	var keyBuf strings.Builder
	keyBuf.Grow(keyBytes)
	sections := make([]SidebarSection, len(order))
	slab := make([]protocol.Workspace, len(workspaces))
	slotToSec := make([]int, len(groups))
	wsOff := 0
	for secIdx, slot := range order {
		slotToSec[slot] = secIdx
		g := groups[slot]
		kStart := keyBuf.Len()
		keyBuf.WriteString("topic:")
		keyBuf.WriteString(g.name)
		sections[secIdx] = SidebarSection{
			Kind:       "topic",
			Name:       g.name,
			Workspaces: slab[wsOff : wsOff : wsOff+g.count],
		}
		wsOff += g.count
		// Temporarily store key start/end via slices after keyBuf finishes.
		_ = kStart
	}
	allKeys := keyBuf.String()
	kPos := 0
	for secIdx, slot := range order {
		kEnd := kPos + len("topic:") + len(groups[slot].name)
		sections[secIdx].Key = allKeys[kPos:kEnd]
		kPos = kEnd
	}
	for i := range workspaces {
		secIdx := slotToSec[wsSlot[i]]
		sections[secIdx].Workspaces = append(sections[secIdx].Workspaces, workspaces[i])
	}
	return sections
}
