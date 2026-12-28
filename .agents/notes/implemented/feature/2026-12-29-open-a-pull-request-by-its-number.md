# Agent Note: Open a pull request by its number

Status: implemented

## Problem

The pull request page lists the newest 30 open ones of every repository. An older one, a merged one or a closed one could not be read in Kaji, even with its number or its address at hand: the search only filtered the list.

## Decision

- The search understands a number (`123`, `#123`) and the address of a pull or merge request. For each repository of the host that could own it and whose list does not have it, a row "Open #123 in repo" stands below the cards. An address names one repository, a number all of them.
- Enter opens it when the search shows no card and names only one.
- The request is read with the same call that reads one for its details, so every state works. It joins the list where its date belongs, with a tag when it is merged or closed, and is selected. A new reading of the list keeps it; it is not counted among the open ones and is gone with the next start or another host.
- An address of a repository that is no project of the host says so instead of "nothing matches".
- The search finds a card of the list by its address too.

## Alternatives considered

- Reading more than 30: more requests to the forge at every look, and still no merged ones.
- Asking all repositories as soon as a number is typed: each is a request to the forge, and most answers are of no use.
- A field of its own for the number: the search is where one types it anyway.

## Consequences

- With many repositories a number shows as many rows; the repository filter narrows them.
- A number that a repository does not have shows the forge's own error.

## Verification

`TestPullTargets` and `TestAnOpenedPullStaysAndIsNotCounted` in `internal/state`; `TestKajiDesktopPullRequests` opens a merged one by its number and finds others by their address.
