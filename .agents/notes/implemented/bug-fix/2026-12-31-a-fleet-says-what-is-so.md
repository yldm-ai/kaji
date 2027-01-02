# Agent Note: A fleet says what is so

Status: implemented

## Problem

Three linked daemons were operated as a user does it, and several answers about the fleet were wrong or said nothing:

- `kaji control status` right after the control center was turned on, or had taken over, called every other computer offline for up to a minute.
- A computer that was added without a label called itself `ws://…` in its own pairing links, and one that was renamed on the control computer kept its first name everywhere else.
- `kaji host add` said "Added" for an address where nothing listens. The list then gave the reason in the words of the libraries: `failed to WebSocket dial: failed to send handshake request: Get "http://…": dial tcp …`.
- `kaji host rm` and `update` took the ID only, while every `--on` takes the label.
- Work that waited for a computer repeated "Queued for up to…" every few seconds, as the measured load is never the same twice.
- A computer that was closed for automatic work and also had a taint only told of the taint.

## Decision

- **A request to the control center takes up its role first** (`takeUpRole`), which so far only its tick did. Watching and the exchange between hosts are left out: they come many times and work without it.
- **The name that the control computer gives a computer counts, and else the first one stays.** The user renames computers in the list of the control computer, so that is where a second name comes from on purpose. Two other daemons that call a computer differently would otherwise take turns. An address is no name in the fleet, neither when it is told nor when it was stored by an earlier version. Renaming wakes the exchange.
- **A computer goes by its name in the fleet in its own lists too** (`Daemon.ownName`): `kaji control`, `kaji cluster load`, `kaji tasks` and the webhook of the control center. The control computer stood there under the name of its system, while every other list, and the computer itself in its pairing links, had the name of the fleet. The name of the system stays where there is no fleet.
- **`kaji host add` and `update` wait up to five seconds for the link** and print its state, with the reason when it is away. The computer is saved in every case, because one that is asleep can be added too.
- **`offlineReason` words the four usual causes**: nothing listens there, nothing answers, the name is unknown, the other side ended the connection and says why. Everything else stays as the library says it. An attempt ends by the deadline of the link, so its error has no address and looks the same whether the computer is off or only silent: `lost` tries the address once more and says which it is. Over ssh the words of ssh stay, as it may be a computer on the way that does not answer.
- **The list of `kaji cluster` has a computer as soon as it is linked** (`Placer.Status`). It was up to three seconds old, so `kaji cluster taint` right after `kaji host add` said that no host has the name that the line before had just printed. The status compares the hosts with those of the last round and asks again when they differ. New work still chooses from the last round: it waits and looks again by itself.
- **The caller of queued work hears again when the state of a computer changes, or after a minute**, and not when only a number did.
- **`placement.disabled` comes before taints**, as opening the computer is the first thing to do.

## Alternatives considered

- **Tick the control center more often**: requests would still come between two ticks, and every computer pays for it.
- **The latest name wins, by a time of change** as for the entry addresses: correct without a rule about the control computer. It needs one more field in the exchange that earlier versions do not send, and they would keep winning or losing at random.
- **Refuse to add a computer that does not answer**: catches a wrong address at once. It also refuses a laptop that is closed, and `host update --url` could not prepare a move.

## Consequences

- `kaji cluster drain` and its siblings take the name that the list shows, so the name of the system no longer names the control computer there once the fleet has another.
- A rename on a computer that is not the control computer stays in the list of that one, as before.
- A command that adds a computer which is asleep takes five seconds longer.

## Verification

`TestTheControlCenterFollowsTheFleetAtOnce`, `TestARenamedComputerSaysItsNewName`, `TestTheControlComputerListsItsNameInTheFleet`, `TestWaitingWorkDoesNotRepeatItself`, `TestAnAwayHostSaysWhyInPlainWords`, `TestAHostThatLetsTheTimeRunOutSaysWhyInPlainWords`, `TestAClosedHostSaysSoBeforeItsTaint`, `TestASavedHostIsFoundByItsLabel`, `TestAnAddedHostSaysWhetherItAnswers` and `TestStatusHasAHostThatWasJustAdded`. By hand, two fleets of three daemons each on one computer, with names in Japanese and German and one host whose load a file gave.
