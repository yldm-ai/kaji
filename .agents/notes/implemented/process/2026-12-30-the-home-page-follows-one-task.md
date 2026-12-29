# Agent Note: The home page follows one task

Status: implemented

## Problem

The home page of the website listed nine features at the same weight under a night sky with a compass. The first screen would have suited any product, a visitor could not tell what to do first, and the product images were whole windows whose text could not be read on a phone.

## Decision

- The home page tells one task, "Limit the public API", from the request to the merge: ask, let agents help each other, approve, review. The images of the steps come from one run of `TestKajiSiteShots`, so they show the same task.
- Each step names a command that does the same from a terminal. The examples follow the rule of `apps/site/src/data/cli.ts`: only flags that exist.
- What goes beyond one task (the board, other computers, Skyport) comes after it and is shorter.
- An image is cropped to the part its text is about. `ShotSource.phone` holds the part for a phone, and `scripts/shots.sh` makes both from the same capture.
- The look is described in `apps/site/DESIGN.md`. The home page still has no image of Kaji Studio.
- Addresses, languages, page metadata, the choice of downloads and the text of the privacy page stay as they were.

## Alternatives considered

- Keeping the structure and changing only the look: cheaper, and the copy was already good. The list of equal features would have stayed the main problem.
- An interactive demo in the page: it shows more than any image. It would be an imitation of the interface that has to follow every change of the app, which the design description rules out.
- A video of the task: it cannot be read at the visitor's own pace, needs three languages and is the heaviest part of the page.

## Consequences

- A change of the scripted task in `apps/internal/uitest/site` changes the story, so the copy of the steps has to be checked with it.
- The crops are given in pixels of the capture. A change of the app's layout can move the content out of them, so the images need a look after each new capture.

## Verification

`make site-check site-test site-build`, and pictures of every page in the three languages at 1440, 768 and 390 pixels without sideways scrolling.
