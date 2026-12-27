//go:build !js

package server

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// worktreeRoot is the folder new worktrees go to, "" for beside their repository.
func (d *Daemon) worktreeRoot() string {
	return expandHome(strings.TrimSpace(d.cfgMgr.Config().Worktrees.Root))
}

func (d *Daemon) branchPrefix() string {
	return strings.TrimSpace(d.cfgMgr.Config().Worktrees.BranchPrefix)
}

func (d *Daemon) baseBranch() string {
	return strings.TrimSpace(d.cfgMgr.Config().Worktrees.Base)
}

// checkWorktrees refuses what differs from current in next and cannot be used.
func (d *Daemon) checkWorktrees(ctx context.Context, next *protocol.WorktreesConfig, current protocol.WorktreesConfig) error {
	next.BranchPrefix, next.Base = strings.TrimSpace(next.BranchPrefix), strings.TrimSpace(next.Base)
	if next.Root != current.Root {
		if err := checkWorktreeFolder(*next); err != nil {
			return err
		}
	}
	if prefix := next.BranchPrefix; prefix != "" && prefix != current.BranchPrefix {
		if len(prefix) > protocol.MaxBranchPrefix {
			return fmt.Errorf("the prefix of new branches can have %d characters: %s", protocol.MaxBranchPrefix, prefix)
		}
		if d.git.CheckBranchName(ctx, prefix+"a") != nil {
			return fmt.Errorf("a branch cannot begin with %q", prefix)
		}
	}
	if next.Base != "" && next.Base != current.Base {
		return d.git.CheckBranchName(ctx, next.Base)
	}
	return nil
}

// followBaseBranch brings the branch each project names for new work in line with the one the user chose.
func (d *Daemon) followBaseBranch(ctx context.Context) {
	projects, err := d.store.ListProjects()
	if err != nil {
		d.logger().Warn("the projects keep their base branch", "err", err)
		return
	}
	for _, p := range projects {
		if !p.IsGitRepo || requireDirectory(p.Path) != nil {
			continue
		}
		base := d.git.BaseBranch(ctx, p.Path)
		saved, changed, err := d.store.UpdateProject(p.ID, func(p *protocol.Project) bool {
			change := p.DefaultBranch != base
			p.DefaultBranch = base
			return change
		})
		if err != nil {
			d.logger().Warn("a project keeps its base branch", "project", p.ID, "err", err)
		}
		if changed {
			d.broadcastSessionEvent(protocol.MsgProjectUpdateEvent, saved)
		}
	}
}

// checkWorktreeFolder makes the folder and writes to it once, so that one on a disk that is missing or read-only is refused when it is chosen and not when the next session starts.
func checkWorktreeFolder(c protocol.WorktreesConfig) error {
	root := expandHome(strings.TrimSpace(c.Root))
	if root == "" {
		return nil
	}
	if err := c.Validate(); err != nil {
		return err
	}
	err := os.MkdirAll(root, 0o755)
	if err == nil {
		var probe *os.File
		if probe, err = os.CreateTemp(root, ".kaji-*"); err == nil {
			_ = probe.Close()
			err = os.Remove(probe.Name())
		}
	}
	if err != nil {
		return fmt.Errorf("worktrees cannot go to %s: %w", root, err)
	}
	return nil
}
