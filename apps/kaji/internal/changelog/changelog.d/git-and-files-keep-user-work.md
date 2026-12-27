### Files and Git

- Discarding all changes, or going on with a mirrored workspace, no longer deletes files that only a discarded change of `.gitignore` ignored.
- Two saves of the same file at the same moment no longer overwrite one another: the second one is told that the file changed.
- Repositories that use SHA-256 show their first commit and the changes before it.

### Terminal

- A command that ends at once, such as a quick command of a terminal profile, no longer runs twice and shows its output.
- On Linux, the list of ports names the program and its workspace also for programs with a space in their name, such as the server of Next.js.
