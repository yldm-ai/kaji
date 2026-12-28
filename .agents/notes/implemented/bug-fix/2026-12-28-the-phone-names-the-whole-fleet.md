# Agent Note: The phone names the whole fleet at its top

Status: implemented

## Problem

A phone paired with one computer of a fleet showed that one at the top and nothing else. Its daemon listed eight others, all online, and gave them to the phone, which used them for the Hosts tab and for the sessions of Control. The header and the list behind it read `AppState.Hosts`, which holds paired computers only. The page of a linked computer said nothing about going there, although the app can [open it through the one it entered by](../architecture/2026-12-27-every-computer-opens-the-fleet.md). Once there, the Hosts tab left out the current computer, which was neither paired nor linked to itself.

## Decision

- **`AppState.Computers` is the one list of what the app can show**: the paired computers, the current one if it is not saved, and those the current one links to. A computer is recognized by its `serverId`, because each daemon has another ID for the same host. The unpaired ones are sorted by name, so the list looks the same from every computer.
- **The list at the top shows all of them**, and a press opens a linked one through the entry. So does "Switch to this host" on its page.
- **The header says how many others there are** ("+8"). Beside the title of Control a small phone has room for little more than a dot, so the chevron gives way first, then the name, and the number last. The label for assistive technology always says all.
- **`Nodes.List` has the current computer too when it is not saved.**
- The computers in Settings and on the page without a connection stay the paired ones, which are what can be renamed, removed or dialed there.

## Alternatives considered

- **Save the linked computers as paired ones**: every list would show them without a change. Each would appear twice, a removed one would come back, and the phone would keep a connection to each, as [the fleet outlives its entry](../architecture/2026-12-27-the-fleet-outlives-its-entry.md) found.
- **Only complete the list, without the number**: less in a narrow header. The top would still name one computer, and nothing would tell that a press shows more.
- **"All computers" instead of the name**: Spaces and a new session belong to one computer, and the header is what says which.

## Consequences

- In a fleet a phone 390 points wide shows no name of the computer beside the title of Control, where only the chevron stood before.
- While another computer is being connected, the list is short until that one has sent its own.

## Verification

`computers_test.go` in `internal/state` lists a fleet from two of its computers. `TestAPhoneOpensTheFleetThroughOneComputer` does so with three daemons and a paired phone with the rights of an operator. `TestKajiMobileFleetFromHeader` goes from the header to a linked computer and back, and there again from its page, and looks at the header at 390 and 320 points.
