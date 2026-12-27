# Agent Note: Rows of the history keep their labels in the side column

Status: implemented

## Problem

The new layout of Kaji Desktop opens the repository view in the side column, 400 pt wide in a window of 1280. The history beside the branches has 267 pt there. Its rows kept 112 pt for the date and 120 pt for the subject, so the labels got none: no row showed which commit a branch or tag is on, or what a bisect had marked. The banners of a stopped merge and of a bisect lost their text to their buttons in the same way.

## Decision

`nsgo-onegit` lays the rows out by the width of the list (nsgo-dev/nsgo-onegit#23), and Kaji moves to that version. Below 480 pt the date goes and shows with the author's name on hover. One label keeps a readable width, and "+2" counts the others. The banners wrap, so that their buttons move below the text (nsgo-dev/nsgo-onegit#24).

## Alternatives considered

- **Folding the list of branches away by itself**: gives the history 400 pt, but the list also holds the way to the current changes and the history.
- **A short relative date**: takes 30 to 40 pt of the 70 the labels need.

## Consequences

The date of a commit is one step away in a narrow column: on hover or in the details of the commit. The commit graph of the Git pane, a component of NSGo, showed only labels and subjects below 560 pt already.

## Verification

`TestNarrowHistoryKeepsRefsReadable` in `nsgo-onegit` checks the rows and `TestNarrowBannersKeepTheirText` the banners in a view of 400 pt. `TestKajiRepositoryViewVisualAcceptance` runs a bisect and a stopped merge in it.
