# Agent Note: A watched link tells about its file

Status: implemented

## Problem

An open file is kept up to date by a watch of the folder that it lies in. When the file is a link, a change of the file that it leads to happens in another folder, so nobody was told. On macOS nobody was told either when another file took the place of the link.

## Decision

A link is polled every five seconds, as a file whose folder cannot be watched is, in addition to the watch of its folder. A watched file that becomes a link is polled from then on until nobody watches it.

## Alternatives considered

- **Watch the folder of the file that the link leads to as well**: links can lead to links, and each step can change. The poll covers all of that.
- **Stop polling when the link becomes a file again**: on macOS the watch of the folder may still hold the link then, and tell nothing about the file.

## Consequences

- A change behind a link shows after up to five seconds.
- Nothing changes for files that are no links.

## Verification

`TestObserverFollowsLinks` changes the file behind a link, puts a link in the place of a file, and a file in the place of a link. It fails with the code before.
