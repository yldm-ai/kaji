# Agent Note: The pull requests of all projects on one page

Status: implemented

## Problem

Agents open pull requests in several repositories at once. Kaji showed them one checkout at a time in the Git pane, so what could be merged, what conflicted and what lay forgotten had to be looked up on the forge. The sidebar of Kaji Desktop listed every task, and what waited for a decision, what ran and on which computer were spread over Home, the list and the host menu.

## Decision

Kaji Desktop has a page for the open change requests of every project of the active host, and its sidebar begins with an overview.

- **`state.PullsState` reads the lists through the daemon's forge layer.** It asks each repository once, however many projects are checkouts of it, four at a time. A repository that does not answer keeps the rows it had and is named above the list. A project without a remote is no failure. An answer for another host is dropped.
- **The forge is asked when somebody looks, and rarely otherwise.** The page reads a list older than 5 minutes again, the badge in the sidebar one older than 15. GitHub works out whether a pull request merges only once asked, so a list with an unknown answer is read once more after 5 seconds. See [GitHub is not asked at every look at a checkout](../bug-fix/2026-12-28-github-is-not-asked-at-every-look.md).
- **`PullRequest.Block` is the one rule for what can be merged.** The filter, the badge, the button and its reason all use it. Running checks do not hold a merge back unless the forge says so, and the question before the merge counts them. A failed check or a request for changes does, even where the forge would allow the merge.
- **A merge is of the commit that was on show.** The client sends `expectedHeadSha`, which the daemon already took, and GitHub refuses a head that moved. Reviews are pinned in the same way. Merging, approving and requesting changes ask first.
- **`PullRequestInfo` carries the verdict of the reviews and the size of the change.** `reviewDecision`, `additions`, `deletions` and `changedFiles` are empty from older daemons and from forges that do not say. GitHub decides nothing where the base branch requires no review. The daemon then takes the last reviews of owners, members and collaborators, and leaves out those of strangers.
- **Review again starts a reviewer beside the session that opened the pull request.** Without such a session it puts a task into Home's message box, for the user to read over and send.
- **The overview replaces the list of tasks until the user asks for the list.** It has the main chat, the pull requests, what waits for a decision and what runs on every host, recent sessions and the computers. All tasks turns to the list of [the editor's layout](../architecture/2026-12-27-kaji-desktop-is-laid-out-as-an-editor.md) with its rail, which is remembered. A label, the archive or a search shows the list for as long as it lasts, as only the list has them.

## Alternatives considered

- **A list in the Git pane**: it is there already for one checkout. It needs an open workspace of the repository, and nothing shows across repositories.
- **A list kept by the daemon**: every client would share one reading, and events could keep it current. It needs a store and a subscription for a page that is open some minutes a day. `packages/daemon/repo/repowatch` can feed it later.
- **Taking the list of tasks away**: one sidebar less to maintain. Its groups, filters, selection and keys have no other place.
- **Offering every merge that GitHub allows**: a failed optional check would not stand in the way. The page is for merging quickly down a list, where a red check is easily missed. The forge is one press away for the exception.

## Consequences

- GitHub answers with at most 30 open pull requests of a repository, and the page says so when one reaches that.
- The page shows the active host only. The overview counts work on every host.
- The first start after the update shows the overview to everybody. The list is one press away and stays once chosen.
- A pull request shows as conflicting or ready up to 5 minutes late unless it is selected or the list is read again by hand.

## Verification

`TestPullRequestBlock` covers the states of GitHub, GitLab and Gitea. `TestPullsFilterAndKeepWhatIsKnown` covers the filters, a repository that does not answer and a change of host. `TestPullRequestsSayWhatTheReviewsDecided` reads the new fields from `gh`. The scenarios `TestKajiDesktopPullRequests`, `TestKajiDesktopPullsNarrow` and `TestKajiDesktopOverview` run the page and the overview on a daemon with a `gh` of their own, down to the command that merges.
