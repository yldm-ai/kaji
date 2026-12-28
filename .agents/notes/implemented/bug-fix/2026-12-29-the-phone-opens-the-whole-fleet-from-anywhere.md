# Agent Note: The phone opens the whole fleet from any computer

Status: implemented

## Problem

A phone reaches the computers of a fleet through one of them. On a real iPhone, two states left sessions listed that nothing opened:

- The paired computer did not answer, so the phone entered by another one, which it does not save. Its sessions were listed from the background session the phone keeps to it. A press on one did nothing, and said nothing, because `remoteHostEntry` looked for a host with a session of its own among the saved ones only. The list of computers left it out as well while a further computer was shown through it.
- The phone showed a cloud node. A node belongs to the one daemon that pays for it and is told of no other computer, so its list of connected hosts is empty. That list was the only source of the computers that the phone can go to, and everything else of the fleet became unreachable until the user went back to the first computer.

## Decision

- While the active computer is reached through another one, the app also reads what that one is linked to (`entryLinks`), together with the list of the active computer and whenever the entry pushes a change. `linkedHosts` is the active computer's list followed by those that only the entry has, by `serverId`. The remote sessions, the list of computers, the nodes, session links and the session list use it.
- A remote host that only the entry leads to carries `Through`, the ID of the entry. Requests to it are routed by the background session to the entry, because the active computer does not know it. Whether its daemon can be managed follows from the rights at the entry.
- The unsaved computer that the app entered by is an entry like a saved one: `remoteHostEntry`, `Computers` and `Nodes.List` include it.
- A press on work of a computer that nothing leads to any more says so.
- An empty list of connected hosts is kept as an empty list, not as nil. Nil means that the active computer has not answered yet, and the session list waits then.

## Alternatives considered

- Telling cloud nodes of the other computers. A node is a rented machine with the reach of its owner only, and this would give it the addresses of all.
- Always reading the connected hosts from the entry instead of from the active computer. The settings edit that list on the active computer, its placement refers to it, and a phone connected to a saved computer directly has no entry.
- Going back to the entry first and opening the session from there. It is two switches for one press, and the lists would still lack the other computers.

## Consequences

- One more request to the entry with each refresh of the connected hosts while the active computer is reached through it.
- Sending a session to another computer and referring to one in a message still use the active computer's own list, because that daemon does the work.

## Verification

- `TestAPhoneGoesOnFromACloudNode`: from the paired computer to a node, on to another computer, back to the node and home, with all three computers and their sessions listed at each stop.
- `TestAPhoneKeepsTheFleetWithoutItsComputer` presses on the work of the computer that the phone entered by, and counts the computers.
