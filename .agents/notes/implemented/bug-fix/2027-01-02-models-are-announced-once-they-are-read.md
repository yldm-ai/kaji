# Agent Note: Models are announced once they are read

Status: implemented

## Problem

Saving any setting of an agent replaces the registry of providers, and the new one reads the models of each agent again in the background. `providers.settings.changed` goes out at the replacement, so the app read the list while it had no models yet, and nothing told it afterwards that they had arrived. In Settings > Providers all models of Kaji's own agent vanished after one tick of a checkbox and stayed away until something else read the list. What was typed in the form of a model's context and price went with its row.

## Decision

- `Registry.OnModels` calls back once providers that were listed without their own models have an answer, also when that answer is an error. The daemon sends `providers.settings.changed` again. Answers within 200 ms make one event.
- Only the first answer of a registry counts. Later refreshes start because somebody reads the list, so an event for each of them would have every app read the list again and again.
- While `catalogPending` is set, the settings of a provider keep the rows they had. Models that were listed by hand are the exception: they need no answer of the service, so one that is added or removed meanwhile appears or goes at once. The fields of the form live beside the list and not in the row, so they also outlive an answer that is an error.
- The form closes after a save only while it still says what was saved.

## Alternatives considered

- To hand the models of the old registry to the new one. The save may have changed the address, the key or the program they came from, and comparing that for each kind of provider is more than the gap is worth.
- To have the app ask again while something is pending. Each client would need the same timer, and a provider that never answers would keep it going.

## Consequences

- An app reads the settings and the list of agents once or twice more after a start of the daemon and after each save.
- Apps from before this change profit from the event too. With an older daemon the settings keep their rows, but the pickers of models stay empty until something reads the list again.

## Verification

- `TestModelsComeBackAfterASave` in `packages/daemon/server/providers_catalog_test.go`.
- `TestModelFactsOfTheNextModelStayTyped`, `TestModelFactsChangedWhileTheyAreSavedStay` and `TestModelsByHandShowWhileTheHostReads` in `apps/internal/ui/screens/late_answers_test.go`.
