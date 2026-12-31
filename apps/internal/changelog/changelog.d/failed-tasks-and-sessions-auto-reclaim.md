### Control center

- Old failed tasks from destroyed or removed hosts, failed dispatches without a session, one-shot bot worker failures, and failed sessions whose pull requests are already closed or merged now auto-archive after `archive_failed_after` without dropping unpushed branches or reclaimed worktree snapshots (which are also preserved in cloud salvage bundles).
