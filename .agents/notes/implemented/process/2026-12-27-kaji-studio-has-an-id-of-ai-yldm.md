# Agent Note: Kaji Studio has an ID under ai.yldm

Status: implemented

## Problem

The products of yldm are to have IDs under `ai.yldm`, the domain they are published at. Kaji and Kaji Studio had `dev.yldm.kaji` and `dev.yldm.kaji.studio`. The rule that keeps sessions away from Kaji's own windows, and the CLI that finds the running app, each compared the ID with a text of their own.

## Decision

- Kaji Studio is `ai.yldm.kaji.studio`. It was never released, so no installed copy has another ID.
- Kaji for macOS and Linux keeps `dev.yldm.kaji`. An installed copy refuses a signed update that names another app, and macOS ties the permissions a user gave to the ID.
- `protocol.IsKajiApp` alone says which IDs are of Kaji's family, the old and the new ones with everything below them. `packages/daemon/screen/remotedesktop` and `apps/cli/internal/uicmd` use it.

## Alternatives considered

- **Rename Kaji too, with one last release that installs the new app beside the old one**: every user would give the permissions of macOS again, and it would gain nothing they see.
- **Add the new ID to each comparison**: the next ID could be left out of the one that protects the windows, and nobody would notice.

## Consequences

A development build of Kaji Studio from before this change is another app for macOS: its settings and permissions do not move over.

## Verification

`TestIsKajiApp` covers the IDs, `TestSessionsStayOutOfKaji` the protection and `TestStudioProject` the project of Kaji Studio.
