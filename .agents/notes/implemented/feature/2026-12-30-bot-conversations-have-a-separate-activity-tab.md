# Agent Note: Bot conversations have a separate activity tab

Status: implemented

## Problem

Bot pages placed user and assistant messages beside tool calls in one Home timeline. The work rows made the conversation hard to scan, and desktop and phone users had no clear place to inspect what a bot did.

## Decision

- `BotRows` remains the complete timeline source. Shared `BotMessageRows` removes `TimelineToolCall` rows for the conversation, and `BotActivityRows` keeps those rows for the activity view.
- The bot state starts on `BotTabMessages`. Desktop and phone expose Messages, Activity, Items, Memory and Access as the visible tabs, with localized labels and an empty activity state.
- Desktop renders compact tool activity rows with a live running state and stop action. The phone keeps its existing grouped work presentation in the Activity tab and lists active workers there.
- `BotTabHome` remains a legacy state value for existing callers and deep links. It is not part of the visible tab strip, and its old mixed timeline is retained only for compatibility with those callers.
- New bot navigation from continue, team, phone compose and new chat enters Messages.

## Alternatives considered

- **Keep the mixed Home timeline and only rename the tab.** This leaves tool activity in the conversation, so it does not solve the reported problem.
- **Create separate activity data at each client.** The timeline already carries the authoritative row types; duplicating the split in desktop and phone would make the clients disagree over what belongs in Activity.
- **Keep an invisible old work node in Messages for compatibility.** Existing tests could continue to find the old hook, but the Messages tree would still contain activity and future checks could mistake it for rendered work. The old behavior test now selects Activity explicitly instead.

## Consequences

- Messages are easier to scan, while tool details remain available in Activity.
- Existing state values using `BotTabHome` continue to render, but new navigation and the visible controls use Messages.
- Activity has a dedicated empty state and live stop control; the mobile view keeps grouped work-line wording while desktop uses compact tool labels.
- The locale catalog gains Messages, Activity and No activity yet strings in English, Japanese and Simplified Chinese.

## Verification

- `go test ./apps/companion/internal/mobile/pages -run TestBotPageLooksLikeAConversation -count=1`
- `go test ./apps/internal/ui/screens ./apps/internal/ui/desktop/screens ./apps/companion/internal/mobile/pages ./apps/internal/state ./apps/studio/internal/shell`
- The mobile conversation test confirms Messages has no work node and Activity contains the work summary.
