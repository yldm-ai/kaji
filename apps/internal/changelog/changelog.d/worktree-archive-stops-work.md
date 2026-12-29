### Workspaces and projects

- `kaji worktree archive` also ends the sessions, terminals and scripts of the workspaces on that worktree, which used to go on in a folder that was no longer there.
- Removing a queued Ship from a session's queue also ends its "shipping" state, which used to stay until the next Ship.
- An agent that starts another one on the least busy computer is told why when that session cannot be created, instead of getting a workspace without one.
