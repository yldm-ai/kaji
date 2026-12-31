# Agent Note: A paired device says who it is

Status: implemented

## Problem

A device can be revoked, but the list of devices did not say which one it was: devices that came with a pairing link had no name, and another daemon was called "Kaji host link" or by the address it was added with. `kaji daemon devices` did not print the times, and the time of the last connection was the one at which the device came, also when it stayed for days.

A pairing link works once. `kaji --host <link>` used it up with its first command, and the second one was refused, although the help says that `--host` and `KAJI_HOST` take a link.

## Decision

- **A client names itself in its hello, and the daemon takes that name for a device that has none** (`deviceNameOf`). `kaji` gives the name of its computer. A link between daemons gives it in `HelloClientInfo.Computer`: its `Name` is the same for all of them and what the list of connected apps shows.
  - The label of an invitation comes first, as somebody chose it. A name that is there is never replaced.
  - Only a client of the kind that was paired names a device, since an app that comes through another daemon uses the credential of that one.
  - Characters that do not print are left out and the name is cut at 64, because it is shown in terminals.
- **The name travels with the fleet exchange** without a new time of change (`MergeFleetDevice`): it is no change by a user and must not win against one.
- **`LastSeenAt` is written when a device leaves too.**
- **`kaji` keeps the credential it was issued for a link**, in `paired-links.json` in its home, by the digest of the invitation. The next command with the same link uses it. The file has the rights of a credential file, and a link that was revoked is refused as before.

## Alternatives considered

- **Let the daemon take a link more than once from the same address**: the CLI would store nothing. Everybody behind one router has the same address, and "works once" is what makes a link safe to send.
- **Save the computer as a named connection of the CLI on first use**: a link given for one command would leave something the user has to clean up, and `KAJI_HOST` would still name the link.
- **Ask for a name when a device is paired**: a phone has nobody at its keyboard who wants to answer that, and the name of the device is what people would type.
- **Put the computer into `Name` of a link**: no new field. The list of connected apps would then show two entries with the name of the computer and not say which of them is the link.

## Consequences

- A device from before this version gets its name the next time it connects.
- Two computers with the same host name have the same name in the list. The ID and the times tell them apart.
- Whoever can read the home of the CLI can use the device, as with the local credential there.

## Verification

`TestAPairedDeviceIsListedByTheNameItGives` and `TestADeviceWasLastHereWhenItLeft` in `server`, `TestAPairingLinkServesMoreThanOneCommand` in `cmdutil`, and the scenario `DaemonSecurityVisual` for Settings. By hand, three linked daemons on one computer listed a laptop, a phone and each other by name, and a link in `KAJI_HOST` served a whole script until it was revoked from another daemon.
