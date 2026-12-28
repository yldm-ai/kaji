# Agent Note: Automatic approvals follow links afresh

Status: implemented

## Problem

The static policy of automatic approvals allows a write without a question when the file lies in the workspace. Some writes outside it were allowed as well:

- **A remembered folder.** Since #445 the resolved location of a folder was kept and compared by the identity (device, inode) of the folder and of the names on the way to it. With `a -> b -> folder`, moving the folder out of the workspace and turning `b` to its new place changed neither the identity of the folder nor that of `a`, so the old location was used.
- **A link whose target does not exist yet.** It counted as a plain name inside the workspace, but a write through it creates the target. A repository can bring such a link with it. This is older than the cache.
- **`link/../x`.** The check removes the `..` from the text. A program follows the link first and goes up from the folder it leads to. This is older than the cache too.

## Decision

- **Nothing about links is remembered.** `resolvePath` walks a path name by name for every decision and follows each link as it is then, also one to a missing target. Links in a circle resolve to nothing, which lies in no folder. On Windows the longest existing part still goes through `filepath.EvalSymlinks`, which also evens out short names, and links to missing targets are followed by hand.
- **Going up from a link needs a review.** Whether a program cleans a path before it opens it depends on the program, so no reading of the text is right for all of them.

## Alternatives considered

- **Check every link of the chain in the cache.** The cache would have to hold each link's target and compare all of them, which costs as much as following them, and inode numbers can be given out again.
- **Follow `..` as the system does.** Right for `touch` and `cat`, wrong for a tool that cleans the path first.

## Consequences

- Each write is resolved again for each decision, a few system calls for each name of the path.
- Removing or replacing a link that leads outside the workspace, also one with a missing target, needs a review.
- **The time between the check and the write stays open.** A program that is running already can put a link in place of a folder after the check. Only a write through an open folder, or a sandbox around the agent, would close that, and the agents do the writing themselves. Such a program had to be allowed before.
- A hard link to a file outside the workspace looks like any file in it.
- A rule for exactly one command allows that command again, wherever its links lead by then.

## Verification

`links_test.go` changes the links between two identical requests and writes with an edit, a command, a redirect and a build output. With the sources before this change its tests fail for the moved folder, the missing targets, the circle and `link/..`. They pass there for a link that leads to another folder, a parent replaced by a link and a link made after the first question, which were right before. The Windows code is only compiled and vetted.
