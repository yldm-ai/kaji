### Workspaces and projects

- Failed sessions are archived automatically after 2 hours (configurable via `archive_failed_after`) and their worktrees are cleaned up after snapshotting uncommitted changes to `refs/kaji/reclaimed/<workspaceId>` in the main repository while keeping unmerged branches intact.
