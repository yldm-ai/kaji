# Agent Note: The phone's usage page is about the whole fleet

Status: implemented

## Problem

The usage page showed the quotas, history and processes of the active computer only. A phone no longer chooses a computer, so the user had no way to see what the others used, and the figures looked like the total although they were one computer's.

## Decision

`state.UsageFleet` holds which computers the usage view is about: all of them, the active one, or one `RemoteHost`. `AppState.usageSources` turns that choice into connections, the app's own client for the active computer and `callElsewhere` for the others, and each of the three tabs reads through it. Both the phone's page and the desktop's Usage dialog begin with all computers when opened, show a computer filter when remote hosts exist, and reset the filter to the active computer on close.

- History adds up the rows of every computer. Each computer answers in its own time and the view fills as they do. The last answers of the same period stay until new ones arrive, so a refresh does not count up from nothing.
- A quota belongs to an account, which several computers can share. A reading does not name its account, so two readings are of one account unless a window with the same ID starts over at another time. The newest reading gives the quota, and the sessions, tokens and recorded cost of the computers are added. A window that was over before the other computer read is not compared, since a reading kept from before a failure still has it. A kept quota gives way to one that was read, and goes before the history of a computer that is not signed in. Another account of the provider has a card of its own that names its computers.
- Cursor and OpenRouter report what the provider charged the whole account. `UsageSnapshot.AccountCost` marks that, and such a cost is not added.
- Resources has one row for each computer with its load, and a press shows what runs there. `ConfirmEndOn` ends it on that computer.
- Computers that do not answer are named under the totals, because the sum lacks them.

## Alternatives considered

- Have the active daemon add up its connected hosts. It would work for the desktop too, but a cloud node knows no other computers, and older daemons would lack it.
- Send a hash of the account with each reading. It is exact, but every usage source would have to learn its account ID, and several have none.

## Consequences

Two accounts whose windows start over within two minutes of each other are shown as one. Pins stay about the active computer, so only its cards have a pin.

## Verification

`TestUsageCards`, `TestUsageCardsWithAKeptReading`, `TestJoinHistories`, `TestKajiPhoneUsageOfEveryComputer`, `TestDesktopUsageDefaultsToAllComputersAndShowsClusterMachines`, and `TestKajiDesktopClusterFleetAndUsage`, which read two daemons from phone and desktop, filter by one computer and end a terminal there.
