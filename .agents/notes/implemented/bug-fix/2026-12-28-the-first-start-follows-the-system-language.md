# Agent Note: The first start follows the system's language

Status: implemented

## Problem

A phone and a tablet started in the language of the system, but a computer always started in Simplified Chinese. Now that the desktop apps are published for everyone, a person who does not read Chinese met a setup wizard in Chinese and had to find the language in its first step.

## Decision

`LanguagePref` starts empty on every device, which means the system's language. The app falls back to English when it has no texts in that language, as it already did on the phone. The wizard still begins with the language, now with "System" chosen, and Settings shows the same choice.

A company that is set up while the app follows the system saves no work language of its own, so its sessions write in the owner's language as before.

## Alternatives considered

- **Keep Simplified Chinese on computers and rely on the wizard**: the first page is then unreadable for most people who do not read Chinese.
- **Save the system's language as the choice at the first start**: the app would not follow when the system's language changes, and Settings would show a choice that nobody made.
- **Pin Simplified Chinese for installations that finished the setup without picking a language**: the storage does not tell "kept the default" from "chose the system", so a new person who keeps "System" would get Chinese at the second start.

## Consequences

- A person who kept the preselected Chinese without pressing it has no saved choice. Their app follows the system after the update, and one press in Settings brings Chinese back.
- A scenario that expects Chinese has to store the language, as those in `internal/uitest` do.
