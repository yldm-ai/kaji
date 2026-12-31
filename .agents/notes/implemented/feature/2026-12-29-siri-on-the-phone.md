# Agent Note: Siri starts a task and says what waits

Status: implemented

## Problem

A task that comes to mind on the way needs the phone unlocked, Kaji found, a new conversation opened and the text typed. Whether something waits for an answer takes the same steps. Siri, the Shortcuts app and the Action button do both for the apps that declare App Intents. The idea is that of alma's intents (yetone/alma, MIT); no code of it is in Kaji.

## Decision

- **Two intents, in `apps/companion/nsgo.yaml`**, both App Shortcuts, so they are there without one the user makes: "Start a task in Kaji" and "What is waiting for me in Kaji".
- **A task opens as a draft.** The intent takes the words, which Siri asks for, and opens `kaji://new?prompt=…`. A prompt link opens a new conversation with the text and never sends it, so the user still sees the computer, the project and the agent before anything runs.
- **What waits is read from the computers at that moment**, as the look in the background does (`BackgroundRefreshState.ask`): how many conversations, the three most urgent by title and state, and the names of the computers that did not answer. That nothing waits is only said when a computer said so.
- **It needs the unlocked phone** (`unlocked: true`), as titles say what somebody works on.
- **No intent answers a request.** Neither approves a command, denies one or sends a message. A sentence that Siri misheard must not run anything.
- **It works while iOS keeps Kaji in memory.** An app that iOS started anew for the question has no window, and with it neither the addresses of the computers nor their credentials. It then says to open Kaji once.

## Alternatives considered

- **Send the task at once.** It saves one tap and sends whatever was understood to an agent with access to files, on a computer nobody chose.
- **Keep the last known list for an app without a window.** It would answer with a state of unknown age. The widget shows that already, with its time.
- **An intent for each conversation**, to continue it by voice. Titles are long and change, so Siri rarely understands which one is meant.

## Consequences

- An intent's `id` and its parameters' names stay as they are: the shortcuts that users made name them.
- The phrases are matched in the languages of the catalogs, English, Japanese and Chinese.

## Verification

- `TestSpokenAnswer`: the order, the names, silent computers.
- `TestSiriAsksWhatWaits`: a phone and a daemon, before and after a turn, without a window and for an unknown intent.
- `TestIntentsReachTheApp` reads `nsgo.yaml`: the link opens a draft with the words, and `state` knows the intent without one. `TestKajiMobileSpokenTask` opens that link on a phone, where the words wait in the composer and no session starts.
- NSGo's own tests compile the generated Swift and check the metadata and the phrases.
- Not tried: Siri, the Shortcuts app and the Action button in a simulator or on a device. That belongs to the acceptance of the next build for TestFlight.
