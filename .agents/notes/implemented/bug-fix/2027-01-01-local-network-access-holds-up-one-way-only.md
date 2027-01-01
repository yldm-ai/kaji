# Agent Note: Local Network access holds up only the way that needs it

Status: implemented

## Problem

A paired phone showed "Connecting" without end while its computer was online. iOS has no call that tells whether an app may use the local network. NSGo finds out with a Bonjour probe, and when nothing answers that, it says "unknown" after two minutes.

The app asked before it dialed a computer that had any address on the local network, and waited up to three minutes. Every pairing names such an address, next to those on Tailscale. So no way was dialed until the probe ended, no failure was shown and no other computer of the fleet was looked for. "Unknown" is not kept, so the next attempt waited again.

This was found in the code and reproduced with a question that nobody answers. It was not measured on the phone that reported it, and when iOS leaves the probe without an answer is not known.

## Decision

- **The wait belongs to the way over the local network** (`overLAN`), not to the computer. `client.Roads` starts the next way after 0.4 seconds, so Tailscale and other addresses are tried while the question is open.
- **The wait has an end**: 3 seconds for a way among others, 10 for a computer that has no other way. Then the way is dialed without an answer, and its failure is shown and tried again like any other.
- **All connections share one question** (`localNetworkAccess`). When access is given after a connection was tried without it, the app dials at once.
- A refusal leaves out the ways over the local network. A computer that has no other way says that access is missing, as before.

## Alternatives considered

- **A shorter wait before all ways**: one line. Every start away from home would still be slower by that wait, and a user who reads the prompt would run into it.
- **Keeping "unknown" for the run of the app**: only the first attempt would wait, but for minutes, and a phone that comes home would not ask again.
- **Not asking at all**: iOS fails the connection without a reason, and the app could not say that access is missing.

## Consequences

- A phone with a working way over Tailscale can connect before the user has answered the prompt.
- A computer with no other way shows a failed connection behind a prompt that stays open for longer than 10 seconds, and connects once the user allows access.

## Verification

`TestAnUnansweredLocalNetworkHoldsUpNoOtherWay` pairs and reconnects while the question stays open. `TestConnectionsShareOneQuestionAboutTheLocalNetwork` covers the shared question, a refusal and access that is given. iOS has to be tried on an iPhone, at home and on cellular.
