### Workspaces and projects

- A workspace whose worktree was removed and restored shows changes to its files at once again, instead of up to 30 seconds later.

### Bots and automation

- A wait step of a workflow that was due while the computer slept ends shortly after it wakes up, instead of being late by the time it slept.

### Connected computers

- A session that is moved again after the other computer's daemon was replaced in the middle keeps its branch name, and no unused worktree stays behind.
- A device whose permissions change while one of its requests is being answered gets only what its new permissions allow.
- A public address that is closed while it is still being opened, or while Kaji quits, does not stay open.
