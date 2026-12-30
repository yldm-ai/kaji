//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/metadata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// topicBatch is how many workspaces one request to the model sorts.
	topicBatch = 40
	// topicDelay lets the workspaces that start together be sorted by one request, after they got their titles.
	topicDelay = 20 * time.Second
	// topicPause is how long the daemon asks nothing on its own after the model failed.
	topicPause = 30 * time.Minute
)

// topicSorter sorts the daemon's workspaces by topic, one request at a time.
type topicSorter struct {
	sorting sync.Mutex

	mu     sync.Mutex
	timer  *time.Timer
	paused time.Time
	closed bool
}

func (t *topicSorter) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
	if t.timer != nil {
		t.timer.Stop()
	}
}

// failed starts or ends the pause after a failure.
func (t *topicSorter) failed(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.paused = time.Time{}
	if err != nil && !errors.Is(err, protocol.ErrTopicsOff) {
		t.paused = time.Now().Add(topicPause)
	}
}

// handleTopicRPC serves the topics of workspaces.
func (d *Daemon) handleTopicRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgWorkspaceTopicSetReq:
		var req protocol.WorkspaceTopicSetRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceTopicSetResp, sm.RequestID, nil, err)
			return true
		}
		ws, err := d.setWorkspaceTopic(req)
		d.sendSessionReply(client, protocol.MsgWorkspaceTopicSetResp, sm.RequestID, ws, err)
		return true

	case protocol.MsgWorkspaceTopicRenameReq:
		var req protocol.WorkspaceTopicRenameRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceTopicRenameResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgWorkspaceTopicRenameResp, sm.RequestID, struct{}{}, d.renameTopic(req))
		return true

	case protocol.MsgWorkspaceTopicSortReq:
		var req protocol.WorkspaceTopicSortRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceTopicSortResp, sm.RequestID, nil, err)
			return true
		}
		// What the model answers is paid for, so it is kept when the client that asked is gone.
		err := d.sortTopics(context.WithoutCancel(ctx), req.Anew)
		d.sendSessionReply(client, protocol.MsgWorkspaceTopicSortResp, sm.RequestID, struct{}{}, err)
		return true
	}
	return false
}

// topicNames are the topics of workspaces, the ones with the most workspaces first.
func topicNames(workspaces []protocol.Workspace, counts func(protocol.Workspace) bool) []string {
	members := map[string]int{}
	var names []string
	for _, w := range workspaces {
		if w.Topic == "" || !counts(w) {
			continue
		}
		if members[w.Topic] == 0 {
			names = append(names, w.Topic)
		}
		members[w.Topic]++
	}
	slices.SortFunc(names, func(a, b string) int { return cmp.Or(members[b]-members[a], strings.Compare(a, b)) })
	return names
}

// spelledTopic is the topic of the host that name means, or name itself for a new one.
func (d *Daemon) spelledTopic(name string) (string, error) {
	if name == "" {
		return "", nil
	}
	all, err := d.store.ListWorkspaces(true)
	if err != nil {
		return "", err
	}
	names := topicNames(all, func(protocol.Workspace) bool { return true })
	if slices.Contains(names, name) {
		return name, nil
	}
	if i := slices.IndexFunc(names, func(have string) bool { return strings.EqualFold(have, name) }); i >= 0 {
		return names[i], nil
	}
	return name, nil
}

// changeTopic writes the topic of a workspace, unless keep says that it is to stay.
func (d *Daemon) changeTopic(id, topic string, source protocol.TitleSource, keep func(protocol.Workspace) bool) (protocol.Workspace, error) {
	saved, ok, err := d.store.SetWorkspaceTopic(id, func(cur *protocol.Workspace) bool {
		if keep(*cur) || cur.Topic == topic && cur.TopicSource == source {
			return false
		}
		cur.Topic, cur.TopicSource = topic, source
		return true
	})
	if err == nil && ok {
		d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	}
	return saved, err
}

func (d *Daemon) setWorkspaceTopic(req protocol.WorkspaceTopicSetRequest) (protocol.Workspace, error) {
	topic, err := protocol.CheckTopic(req.Topic)
	if err != nil {
		return protocol.Workspace{}, err
	}
	ws, err := d.requireActiveWorkspace(req.WorkspaceID)
	if err != nil {
		return protocol.Workspace{}, err
	}
	if topic, err = d.spelledTopic(topic); err != nil {
		return ws, err
	}
	return d.changeTopic(ws.ID, topic, protocol.TitleSourceUser, func(protocol.Workspace) bool { return false })
}

func (d *Daemon) renameTopic(req protocol.WorkspaceTopicRenameRequest) error {
	to, err := protocol.CheckTopic(req.To)
	if err != nil {
		return err
	}
	if req.Topic == "" {
		return errors.New("no topic to rename")
	}
	// Another topic takes the workspaces in, while the topic itself may change its upper and lower case.
	if !strings.EqualFold(to, req.Topic) {
		if to, err = d.spelledTopic(to); err != nil {
			return err
		}
	}
	all, err := d.store.ListWorkspaces(true)
	if err != nil {
		return err
	}
	found := false
	for _, w := range all {
		if w.Topic != req.Topic {
			continue
		}
		found = true
		if _, err := d.changeTopic(w.ID, to, protocol.TitleSourceUser, func(cur protocol.Workspace) bool { return cur.Topic != req.Topic }); err != nil {
			return err
		}
	}
	if !found {
		return errors.New("no workspace has this topic any more")
	}
	return nil
}

// sortTopicsSoon sorts the workspaces that came since the last time, in a moment and once for all that come until then.
func (d *Daemon) sortTopicsSoon() {
	if !d.cfgMgr.Config().MetadataGeneration.SortTopics {
		return
	}
	t := &d.topics
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.timer != nil || time.Now().Before(t.paused) {
		return
	}
	t.timer = time.AfterFunc(topicDelay, func() {
		t.mu.Lock()
		t.timer = nil
		closed := t.closed
		t.mu.Unlock()
		if closed {
			return
		}
		if err := d.sortTopics(context.Background(), false); err != nil && !errors.Is(err, protocol.ErrTopicsOff) {
			log.Printf("metadata: sorting workspaces by topic failed: %v", err)
		}
	})
}

// sortTopics has the metadata model sort the workspaces nobody sorted yet, and with anew also those it sorted itself before.
func (d *Daemon) sortTopics(ctx context.Context, anew bool) (err error) {
	on := func() bool { return d.cfgMgr.Config().MetadataGeneration.SortTopics }
	if !on() {
		return protocol.ErrTopicsOff
	}
	d.topics.sorting.Lock()
	defer d.topics.sorting.Unlock()
	defer func() { d.topics.failed(err) }()
	all, err := d.store.ListWorkspaces(false)
	if err != nil {
		return err
	}
	known := topicNames(all, func(w protocol.Workspace) bool { return !anew || w.TopicSource == protocol.TitleSourceUser })
	slices.SortStableFunc(all, func(a, b protocol.Workspace) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	var open []protocol.Workspace
	var subjects []metadata.TopicSubject
	for _, w := range all {
		if w.TopicSource == protocol.TitleSourceUser || w.TopicSource != "" && !anew {
			continue
		}
		subject, ok, err := d.topicSubject(w)
		if err != nil {
			return err
		}
		if ok {
			open, subjects = append(open, w), append(subjects, subject)
		}
	}
	for len(open) > 0 {
		if !on() {
			return protocol.ErrTopicsOff
		}
		n := min(len(open), topicBatch)
		cwd := topicFolder(open[:n])
		topics, err := d.metadataService().SortIntoTopics(ctx, cwd, known, subjects[:n], d.metadataSelectionForCwd(cwd))
		if err != nil {
			return err
		}
		for i, topic := range topics {
			seen := open[i]
			// A choice the user made while the model was at it stays.
			if _, err := d.changeTopic(seen.ID, topic, protocol.TitleSourceAuto, func(cur protocol.Workspace) bool {
				return cur.Topic != seen.Topic || cur.TopicSource != seen.TopicSource
			}); err != nil {
				return err
			}
			if topic != "" && !slices.Contains(known, topic) {
				known = append(known, topic)
			}
		}
		open, subjects = open[n:], subjects[n:]
	}
	return nil
}

// topicSubject is what the model reads of w. There is nothing to go by yet while w has neither a prompt nor a title of the user's.
func (d *Daemon) topicSubject(w protocol.Workspace) (metadata.TopicSubject, bool, error) {
	prompt, err := d.workspaceFirstPrompt(w)
	if err != nil || prompt == "" && !w.UserTitled() {
		return metadata.TopicSubject{}, false, err
	}
	subject := metadata.TopicSubject{Title: w.Title, Branch: w.Branch, Prompt: prompt}
	if w.ProjectID != "" {
		project, ok, err := d.store.GetProject(w.ProjectID)
		if err != nil {
			return subject, false, err
		}
		if ok {
			subject.Project = project.Name
		}
	}
	return subject, true, nil
}

// topicFolder is where the model runs: the folder of the first workspace that is there and whose files the user trusts.
func topicFolder(workspaces []protocol.Workspace) string {
	for _, w := range workspaces {
		if info, err := os.Stat(w.Cwd); w.UntrustedSource == nil && err == nil && info.IsDir() {
			return w.Cwd
		}
	}
	return os.TempDir()
}
