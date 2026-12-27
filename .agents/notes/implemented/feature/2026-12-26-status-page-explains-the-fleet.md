# Agent Note: The status page of a daemon shows load over time and explains placement

Status: implemented

## Problem

`/status` was one inline HTML file with the current numbers of each host. It could not show whether a host is busy for a moment or for half an hour, and named a reason such as `cpu` without the reading and the limit behind it. Data, drawing and controls were in one script without tests, and inline code kept the content security policy loose.

## Decision

The daemon serves two views of the fleet. Status compares hosts. Control lists work that needs a person first, even when it comes from several hosts.

- **Files**. Both routes use the HTML and ES modules in `packages/daemon/server/fleetui`, embedded and served below `/status/` without a build step. `app.js` picks the JSON endpoint and view from the route. Both pages share sign-in, polling, pause, appearance and language. They start dark on a new display and offer full screen where the browser supports it. The [network port](2026-12-26-control-pages-on-the-network.md) serves the same files with the same policy. Text from a host must reach the page as text, never as markup.
- **Status**. `status.js` orders and filters the hosts from `model.js`. A row aligns CPU, memory and running sessions with the same readings on every other host. Opening a row enlarges the same plots and reveals limits, actions, version and rollout. `view.js` and `charts.js` keep the elements in place across readings so focus and the crosshair survive.
- **Comparison**. The totals select a subset of hosts. `trends.js` uses the same end time for each host in that subset. After a restart the time axis grows with the available history. A mean counts the readings in the chosen window, including zero. Gaps stay empty in the plot and the CSV. A host without a current reading contributes no line.
- **Reading the chart**. A click on a peak or the plot fixes a time in the sample window. The other readings stay at that time as the chart moves, until the reader returns to live data or that time leaves the window. The current limit belongs to the highlighted host. Automatic cycling uses the sample clock, so repeats of the same reading cannot advance it.
- **Alert changes**. `alerts.js` keeps the last 50 changes observed since the page opened, in memory. The first reading records the alerts already visible. Each later reading compares the reasons by server ID. Losing a host from the list does not establish that it recovered. The time is when the page observed a change. Polling can miss a short incident.
- **Review**. At each change the page copies up to five minutes of numeric samples, the readings and the limits for that host. The active list keeps its most recent change even if other hosts fill the log. The three plots in `review.js` end at the same observation time. Only the current column and host links follow the next poll. A missing host keeps its history and loses its links.
- **Following a host**. Both pages have a host picker. The alert list beside the chart stays fleet-wide. Opening an alert expands the host and clears a filter only if it hid that host. A link between the pages carries the server ID in the fragment. Each page still needs only one JSON response. An absent host stays selected until it returns or the reader clears the selection. Falling back to all hosts could show the wrong work.
- **Control**. `control-model.js` joins waits and task keys by host and session. A session can still be working while it needs an answer. Its row appears once, before failures, with the longest waits first in the default order. An offline host contributes neither live work nor free slots. `control.js` keeps one host, search and state filter across sessions, registered tasks and the [ledger](../architecture/2026-12-26-task-ledger.md). Searches include folded work and reveal matching rows. The counts tell the reader which view has matches.
- **Following work**. The details beside the list, or in a dialog on a phone, link a session to tasks and records on the same server. Progress uses the reported percentage, then steps, then the to-do counts. Search includes the kinds of open requests and leaves out their text. The tab remembers pins by kind, host and ID. Pins move a row up in its group and bring finished work out of the fold. A new reading keeps the selection by ID. The watchlist brings those rows together without copying them into storage. Every session counts once in the state breakdown, including a running session that is also waiting for input. The needs-input filter still finds that session.
- **Changes to pins**. Control compares the current state, progress and checks of each pin with what the reader last marked as seen. The first reading of a pin on this page starts the comparison. A mark applies only to the filtered results. A longer wait alone makes no change. Losing contact with a host only changes its reachability. The comparisons stay in memory and end on reload or sign-out.
- **Free slots**: a daemon [counts them itself](../bug-fix/2026-12-26-placement-counts-the-load-now.md) as `load.slots`, by which placement orders the hosts, and the page shows that number. Only for a daemon that predates it, `room` in `model.js` estimates how many more sessions fit now: the slots that the session limit leaves, or the session limit times the free share of the CPU or memory limit when that is less. The page then says "about" and names the limit. In the estimate a host that accepts tasks has at least one slot. One that takes none has none in either, so the total never counts a host that is full, off or out of reach.
- **Plain words first**: a host that is held back or out of reach says what is wrong and what to do, with the command where there is one. The error as the daemon reports it stays below, for whoever has to search for it. An active daemon that takes no tasks because of a problem is not shown as simply online.
- **Nothing old passes for now**: a host that runs without a load reading shows that the reading is missing and how old the last one is, never an empty card or the last numbers. A reading of the page older than 20 seconds, after a pause, a lost connection or a sleeping computer, shows its age and loses its colours. On Status, repeated responses with the same collection time count as a single reading even if HTTP still works. The control page does the same with a lost connection and with what an offline host last reported.
- **Pressure on the control page**: `control.json` names the resource that is short, its severity and since when. The processes behind it stay off the network, as before.
- **Sign-in**. Both pages use `storage.js` so one link opens both. When sign-in is required again, `app.js` removes the whole view, including all hidden rows and search results.
- **History**: the placer keeps 180 samples per host, one for each 10 seconds, as `FleetNode.history`. It keeps the first successful reading of each step. A host that does not answer leaves a gap, and one that leaves the list loses its history. The history is in memory only and starts empty with the daemon.
- **Reasons**: `blockedBy` in `model.js` tells a host that reached a cap from one below it that has no room for another session. For the disk it repeats the rule of `placement/gauge.go`; a change to one must be made in the other.
- **Attention**: a host counts as needing attention when it is out of reach, is held back by a limit or an outdated daemon, or failed to replace its daemon. One that is turned off, [tainted](2026-12-26-swarms-are-scheduled-like-a-cluster.md) or restarting does not: somebody chose that, or it ends by itself. A tainted host names its taints.
- **Low caps**: a CPU or memory cap reopens at 10 points below it or at half of it, whichever is higher. With a cap of 10 or less, 10 points below was a reading that never came, so the host stayed closed.
- **One collection at a time**: requests that arrive during a collection share its result through `singleflight`, so one slow host does not queue up the readers.

## Alternatives considered

- **Rebuild an alert from the latest series**. This saves a copy, but the last point can change on the next poll and a new limit would change the meaning of an old reading.
- **Sample only while the page is open**: a daemon nobody looks at does no extra work. The charts would then start empty exactly when somebody opens the page to see what happened.
- **Keep every reading, one each 3 seconds**: spikes would show better. It takes three times the memory and the traffic for charts about 120 pixels wide.
- **Put the history into the placer's `Status()`**: one call would return everything. Each placement of work asks for that status, and would copy samples it never reads.
- **Keep Control inline**. One request loads the page, but it needs a separate content security policy and a second implementation of sign-in and stale readings.
- **Keep every host expanded**. Its limits and version are immediately visible, but a comparison between hosts needs scrolling past the details of each one.
- **Show running sessions against the sum of all session limits**: exact and simple, and what the page showed first. It read as "36 of 114" while most of the 114 were on hosts that were full, off or out of memory.
- **Estimate from what each running session uses**: closer for a steady load. Sessions differ too much, other programs count as well, and an idle host has nothing to divide by.

## Consequences

- The charts are filled as soon as the page opens, for about 6 KB of memory per host. Connected hosts get no more requests than before.
- A daemon without connected hosts now measures itself every 10 seconds, which it did only on demand before.
- The free slots are a guess: a heavy session can use up what three light ones would have.
- With several hosts the version and rollout cost an extra click. With one host its row starts open.
- Control loads more files than a single HTML response. The two pages share the same cache entries and the same handling of expired links and stale readings.
- Hosts that cannot be read come after the others in every order.

## Verification

`make test-status-page` runs the Node tests of both models, the comparison and CSV, links between records, the texts and the kept token, also in CI. `packages/daemon/placement` tests the history and the reopening of low caps, and `TestFleetPage*` in `packages/daemon/server` the files, the headers and the sign-in. `TestControlPagesListener` checks that the port for the network serves the files too. Layout checks run separately in Chromium, with light and dark appearances and all three languages at widths from 320 to 1920. The Node tests also cover the alert log rolling over, gaps, changes to pins and marking a subset as seen.
