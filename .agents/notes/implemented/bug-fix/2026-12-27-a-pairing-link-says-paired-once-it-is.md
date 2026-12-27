# Agent Note: A pairing link says "paired" once it is

Status: implemented

## Problem

Opening a pairing link said "Paired new host via link" as soon as the link could be read. A link works once, so a second phone, or the same link opened again, showed that message above a bar that asks to pair again.

## Decision

`AppState.OpenPairingLink` remembers the computer of the link, and the message comes with the first connection to it. A refused code forgets it, also when the phone goes on with the pairing it had. While the computer cannot be reached nothing is said beyond the usual "connecting" and "offline", and the message comes when it answers.

## Alternatives considered

- No message at all, as the page of the computer shows by itself that it is connected. On the desktop the window may show something else when the link arrives.

## Consequences

Pairing in the dialog is unchanged: it never had this message.

## Verification

`TestPairingLinkSaysPairedOnlyWhenItIs` opens one link on two phones.
