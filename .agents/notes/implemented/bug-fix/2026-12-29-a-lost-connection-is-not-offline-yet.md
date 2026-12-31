# Agent Note: A lost connection is not offline yet

Status: implemented

## Problem

The phone said "offline" many times a day although every computer was running. This was read from the code and reproduced with severed connections, not measured on a phone. Five causes added up.

- Any dropped socket showed the offline bar at once. iOS drops them whenever it suspends the app or the network changes, and the next connection is there seconds later. The bar also came up at the start of the app, over the copy that the phone keeps of the lists.
- A computer linked to the active one was offline after one failed list. Its two lists and the projects shared 8 seconds, and a daemon reads the state of every checkout before it answers for the workspaces, so a busy computer is late.
- A computer whose last list was 36 seconds old was worded as offline.
- The background session with another saved computer gave its lists 10 seconds, then hung up a connection that worked and dialed again. A busy computer never got out of that.
- The app's own Tailscale node was asked for a peer before it ran. It knows none then, so the first dials after a start failed at once, and each failure lengthened the wait for the next.

## Decision

- **`regainGrace`, 20 seconds, stands between losing a connection and calling it offline.** That is one dial that runs into its limit of 10 seconds, the wait after it, and the next dial. It starts at a drop, at the start of the app and at the return from the background, pauses while the app is suspended in `LifecycleBackground`, and ends at once when only the user can help, as after a refusal. Drops that happen in the background or right after reopening also get a 5-second `silentGrace` so reopening the phone app does not flash "Connecting" or "Offline" (see [Phone resumes silently without reconnect or offline flash](./2026-12-30-phone-resumes-silently-without-reconnect-flash.md)).
- **`ConnStatus` stays the truth about the socket, and what needs the connection asks it.** What the user reads asks `ShownStatus`, `Unreachable` or `Regaining`. Buttons that send are therefore off during the grace, and the top of the page says "Connecting".
- **Other computers get the same time** (`RemoteHost.lose`): they are `RemoteStale` first. `Lost` is kept until their lists are there, so a computer that takes every connection and always hangs up is offline in the end.
- **The list of computers gives the same time** (`Nodes.List`). A linked computer whose link dropped stays `Node.Reachable` and keeps its last readings, as one with a session of the app's own does. Counts go by `Node.Online`, which also holds for the active computer while its connection is regained, and not by the phase: a computer that is slow to answer, is updating or is being regained is not one less. A link that gave up, or a computer that was never reached, gets no such time.
- **A computer that gives no answer has not failed** (`nodeReading.silent`). Its connection stands for up to 40 seconds after it fell silent, and it counts as online for that time, so its card says "Checking" with the reason below it. The same goes when the daemon that leads to it says that the link is down (`linkDown`), which are its words and not those of the computer. "Failed" is for a computer that answers with an error or refuses the link.
- **The fleet stays when the app enters it by another computer** (`AppState.fleetHosts`). A paired computer that is slow to answer makes the app [go to the next one](../architecture/2026-12-27-the-fleet-outlives-its-entry.md), whose own list comes only once it is connected. Until then the computers known before are carried along as links that are being opened, with `regainGrace` from the switch, and what the app asks other computers by itself leaves them out (`AppState.asks`): the next daemon does not know their IDs, and a refusal would mark them as missing from the list of sessions. Each daemon has its own IDs for the others, so `syncHubHosts` finds the state of a computer by its `serverId`. The list of the next computer has the last word: what it does not name is gone. Nothing is carried to a computer that the fleet does not list. After a start the app knows the fleet only from its copy, which leaves out computers without workspaces, so the entries of the paired computer count as its list too (`isFleetEntry`).
- **The number in the header and the list under Hosts have one rule** (`OnlineComputers`, `activeReturning`): the active computer counts while its connection is regained, and while the app dials one that the fleet had online. A saved computer that the app cannot reach itself shows by the link of the active one for as long as that link does not count as offline, so both numbers fall at the same moment.
- **An answer goes only to a computer that is connected** (`RemoteHost.connected`), not to every one that is not offline: during the grace the request stays on screen and the app says that there is no connection, and an answer from the Lock Screen waits for the next one.
- **A late list is no sign of being offline.** Whether a computer is there is for the ping of its connection to say, or for the daemon that is linked to it. A list that runs out of time is asked for again over the same connection (`listPatiently`).
- **A dial over the app's own Tailscale node waits until the node runs** (`awaitRunning`), within the limit of the dial. A node that needs a sign-in says so.
- **The copy of a conversation is named as one after 5 seconds** when the computer answers, as every kept conversation opens with its copy.

## Alternatives considered

- **Delay `ConnStatus` itself**: one place to change. Everything that sends would then try to on a dead connection.
- **A delay of its own for the number in the Hosts tab**: only the text would be calm, while the cards below it still changed, and it would disagree with every other list.
- **Keep `HubHosts` through a switch**: no second list. It is what the active daemon is linked to, and requests go by it, so they would be sent to a daemon that does not know these IDs.
- **Go to another computer later**: fewer switches. Each would still empty the list, and a phone whose computer is gone would wait longer.
- **Ping more often, or allow more silence**: a drop is noticed within 40 seconds already and soon after a wake, and neither changes what one drop looks like.
- **Only longer timeouts for the lists**: a computer that is busier still would be offline again.
- **Keep the connection alive in the background**: iOS does not let an app do that.

## Consequences

- A computer that really goes away is called offline 20 seconds later than before, and again 20 seconds after each return to the app.
- A computer that is linked and never answers its lists stays "Connecting" as long as the daemon reports its link as up.
- The desktop shows other computers with the same delay.

## Verification

`TestABriefDropIsNotOffline` severs the connections to a real daemon and fails if anything counts as offline before they are back. `TestNodePhase` and `TestAComputerSaysInPlainWordsWhyItDoesNotAnswer` cover the words of a silent one, `TestALinkThatIsDownIsNoFailure` those of a link that is down. `TestAComputerThatStaysAwayIsOffline`, `TestARefusalEndsTheWait` and `TestAHostThatAlwaysHangsUpIsOffline` cover the other side, `TestADroppedHostTakesNoAnswer` and `TestLiveActivityLinkedComputerDrops` the answers, `TestLateListsKeepTheConnection`, `TestRemoteHostStatus` and `TestSyncHubHostsDegradesOneHost` the busy computer, and `TestAwaitRunning` the start of Tailscale. `TestHostsTabCountSurvivesShortDrops` refreshes the Hosts tab while a link and the connection drop and return, and after both stayed away. `TestTheCountStaysWhenThePhoneEntersByAnotherComputer` has a fleet of 19, goes to another of its computers that is slow to answer and then lists links it is still opening, and allows no number but 19 in the header and the list; before, they went 19, 0, 1. The same was tried in the iOS simulator on 2026-12-31 with eight real daemons, by closing the one the phone was paired with: 8, 0, 1, 8 before and 8 throughout after, until the closed one counted as offline. `TestAnotherFleetTakesNoComputersAlong` and `TestTheNextComputersWordCountsAfterTheSwitch` are the limits of that. `TestTheComputerLeftBehindDropsFromBothCountsAtOnce` follows the computer that the app left until it is offline. No test has a cellular network or suspends an app: both have to be tried on an iPhone.
