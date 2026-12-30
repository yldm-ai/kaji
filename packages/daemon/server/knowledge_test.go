//go:build !js

package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestKnowledgeRPCOptimisticLockAndPermissions(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())

	changed := make(chan struct{}, 8)
	owner := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{OnEvent: func(sm protocol.SessionMessage) {
		if sm.Type == protocol.MsgKnowledgeChangedEvent {
			changed <- struct{}{}
		}
	}})
	if !owner.ServerInfo().Features.Knowledge {
		t.Fatal("daemon did not advertise Features.Knowledge")
	}

	p, err := owner.CreateProject(ctx, protocol.CreateProjectRequest{Path: t.TempDir(), Name: "Shop"})
	if err != nil {
		t.Fatal(err)
	}

	v0 := 0
	entry, err := owner.SetKnowledge(ctx, protocol.KnowledgeSetRequest{
		Entry: protocol.KnowledgeEntry{
			Kind:      protocol.KnowledgeKindSkill,
			Scope:     protocol.KnowledgeScopeProject,
			ProjectID: p.ID,
			Key:       "release-check",
			Title:     "Release checklist",
			Summary:   "Verify notes and changelog before tagging",
			Body:      "Full checklist body",
			Tags:      []string{"release"},
		},
		ExpectedVersion: &v0,
	})
	if err != nil || entry.Version != 1 {
		t.Fatalf("SetKnowledge = %+v, %v", entry, err)
	}
	select {
	case <-changed:
	case <-ctx.Done():
		t.Fatal("did not receive knowledge.changed event")
	}

	// Guest with workspace.manage can write project-scoped knowledge, but not host-scoped.
	inv, err := owner.CreateInvitation(ctx, protocol.CreateInvitationRequest{
		Label:       "Guest",
		Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite, protocol.PermWorkspaceManage},
	})
	if err != nil {
		t.Fatal(err)
	}
	guest, err := dialAs(t, d, inv.Offer.AuthToken, client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := guest.SetKnowledge(ctx, protocol.KnowledgeSetRequest{
		Entry: protocol.KnowledgeEntry{
			Kind:  protocol.KnowledgeKindRule,
			Scope: protocol.KnowledgeScopeHost,
			Key:   "host-only",
			Body:  "denied",
		},
		ExpectedVersion: &v0,
	}); err == nil {
		t.Fatal("guest was allowed to create host-scoped knowledge")
	}

	// Stale expectedVersion returns conflict error.
	if _, err := guest.SetKnowledge(ctx, protocol.KnowledgeSetRequest{
		Entry: protocol.KnowledgeEntry{
			ID:        entry.ID,
			Kind:      entry.Kind,
			Scope:     entry.Scope,
			ProjectID: p.ID,
			Key:       entry.Key,
			Body:      "stale",
		},
		ExpectedVersion: &v0,
	}); err == nil || !strings.Contains(err.Error(), "conflict") {
		t.Fatalf("expected conflict error, got %v", err)
	}

	// Matching expectedVersion succeeds and stamps guest author.
	v1 := 1
	updated, err := guest.SetKnowledge(ctx, protocol.KnowledgeSetRequest{
		Entry: protocol.KnowledgeEntry{
			ID:        entry.ID,
			Kind:      entry.Kind,
			Scope:     entry.Scope,
			ProjectID: p.ID,
			Key:       entry.Key,
			Title:     "Release checklist v2",
			Body:      "Updated checklist body",
		},
		ExpectedVersion: &v1,
	})
	if err != nil || updated.Version != 2 || updated.Author == "" {
		t.Fatalf("guest update = %+v, %v", updated, err)
	}

	// StoredRule CAS via SaveRuleWithExpectedVersion / DeleteRuleWithExpectedVersion.
	rule, err := owner.SaveRule(ctx, protocol.StoredRule{Scope: protocol.RuleScopeHost, Body: "Initial rule"})
	if err != nil || rule.Version != 1 {
		t.Fatalf("SaveRule = %+v, %v", rule, err)
	}
	if _, err := owner.SaveRuleWithExpectedVersion(ctx, protocol.StoredRule{
		ID: rule.ID, Scope: rule.Scope, Body: "Conflict", Version: 2,
	}, 99); err == nil {
		t.Fatal("expected rule optimistic lock conflict")
	}
	rule2, err := owner.SaveRuleWithExpectedVersion(ctx, protocol.StoredRule{
		ID: rule.ID, Scope: rule.Scope, Body: "Updated rule", Version: 2,
	}, 1)
	if err != nil || rule2.Version != 2 {
		t.Fatalf("SaveRuleWithExpectedVersion = %+v, %v", rule2, err)
	}
	if err := owner.DeleteRuleWithExpectedVersion(ctx, rule.ID, 1); err == nil {
		t.Fatal("expected delete conflict on stale rule version")
	}
	if err := owner.DeleteRuleWithExpectedVersion(ctx, rule.ID, 2); err != nil {
		t.Fatalf("DeleteRuleWithExpectedVersion = %v", err)
	}
}
