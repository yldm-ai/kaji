# Agent Note: A routed session hears nothing before its hello

Status: implemented

## Problem

A daemon without a password takes a connection from its own computer [for its owner's](../architecture/2026-12-26-who-a-daemon-takes-for-its-owner.md) until the hello says otherwise, and broadcasts the updates of every session to it at once. A computer that [passes a device on](../architecture/2026-12-27-every-computer-opens-the-fleet.md) connects that way, for example through SSH. It limited what the device sent first, but passed on everything that came back, so a device that never sent its hello went on hearing what only the owner may.

It showed as `TestARoutedSessionKeepsToTheRightsOfTheDevice` failing once on a busy Mac with "a binary message was taken first": the message had been refused, and what the test read was such a broadcast.

## Decision

The computer that passes a session on drops what the host sends until the host answers the hello. That answer, or its refusal, is the only `status` envelope a daemon sends. The owner's own routes pass everything on as before.

## Alternatives considered

- **The host tells a connection nothing before its hello.** Clients that send no hello and listen as the owner would stop hearing anything, and a host with an older version would still tell a device too much.
- **Pass nothing on until the hello was written to the host.** Broadcasts that are already on their way would still arrive after it.

## Consequences

- The fix works as soon as the computer that the device connects to is updated, whatever version the others have.
- A broadcast that looked at the connection's rights just before the host limited them can still follow the answer. That is one message, and a device cannot prolong it.

## Verification

`TestARoutedSessionHearsNothingBeforeItsHello` fails without the change: the first message is the update of a session.
