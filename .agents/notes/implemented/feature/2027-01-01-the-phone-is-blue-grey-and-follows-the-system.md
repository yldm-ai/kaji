# Agent Note: The phone is blue-grey, and every client follows the system's look

Status: implemented

## Problem

The phone had a brown-black ground, beige ink and dusty tiles, and every client started dark whatever the system showed. The owner of the product found the colours ugly and oppressive.

## Decision

- The neutrals of the phone lean to blue: slate in the dark, a cool near-white in the light (`apps/internal/ui/phone/palette/theme.go`). They never lean to brown or beige.
- What is yours has the blue of the Kaji mark: your bubbles, the primary button and compose. As text it is a token of its own, `link`, lighter in the dark and darker in the light. The system's tab bar takes that one for the selected tab.
- Orange, rose, green and sky still only say how something stands.
- The ten identity colours that tell projects, people and labels apart are clearer. All clients share them (`theme.IdentityFill`), so a project keeps its colour from the phone to the computer. Red and pink stay softer than the others, because a bright red tile reads as an error. Amber under white letters is a brown, so things get it only when somebody picks it (`theme.DeriveIdentityName`).
- The remote desktop takes its ground, surfaces, text and accent from the client it runs in (`remoteTheme`). It had greys of its own beside every other page.
- The appearance is the system's until the user picks one, on every client. What somebody picked before stays.
- A project's card on the Team page shows only the counts that are not zero, and the projects with sessions come first. A real computer has more projects than sample work, and a card with four zeros took a third of the screen.
- The Team page and the settings name the computer that their projects and rows belong to, when the phone knows several. Opening a session of another computer makes that one the active one, and the lists changed without a word.

## Alternatives considered

- **Only a lighter brown**: the hue was the complaint, not only the brightness.
- **Light for everybody by default**: a phone that turns dark at night would have one bright app.
- **Tiles without colour**: the colour is how a list tells projects apart at a glance.

## Consequences

- Somebody who never picked a look and has a light system sees Kaji in the light after the update, on the computer too.
- The launch screen of the phone has both grounds (`launch_screen` in `apps/companion/nsgo.yaml`), which have to change together with the palette.

## Verification

`TestAccentTextIsReadable`, `TestStatusTextIsReadable` and `TestPhoneKitContrast` cover the palette, `TestADerivedColorIsNoBrown` the derived colours, `TestTeamProjectsShowOnlyWhatTheyHave` the cards, `TestTheSelectedTabIsReadable` the tab bar and `TestTheLookIsTheSystemsUntilOneIsPicked` the default. The pages were looked at in both looks in the iOS simulator, connected to a computer in daily use instead of the demo host.
