# Agent Note: Kaji Studio takes over what Kaji kept of the 3D world

Status: implemented

## Problem

The 3D world left Kaji for an app of its own. NSGo keeps the storage of an app under its ID, so Kaji Studio started empty: the floor plans, the visited places, the stars found and the look a user had chosen stayed in the storage of Kaji.

## Decision

- **The first start copies Kaji's storage** (`apps/kaji/studio/import_darwin.go`), before the app opens its own. It reads `storage.json` and the changes in `storage.log` beside it, as NSGo writes them, and changes nothing in Kaji's folder. Kaji may run meanwhile.
- **Only an app without a storage imports**, so a later start never replaces what the user did in Studio.
- **Entries that belong to one app stay behind**: NSGo's own, those of the daemon, the window's place, unsent drafts, and paired computers. The credentials of a paired computer are in the keychain under Kaji's ID, and a computer without them would only fail to connect.
- **A failure is logged and Studio starts empty**, as it did.

## Alternatives considered

- **Share one storage folder between the two apps**: both would write the same window place, navigation and update state.
- **Send the entries with `kaji-studio://open`**: another app can open that address too, and Studio may be started without Kaji.
- **Ask NSGo for an import of another app's storage**: the right place if a second app needs it. The format is read in one function here and tested.

## Consequences

- Computers paired in Kaji are paired again in Studio. This computer needs no pairing.
- Kaji Studio for Linux imports nothing, because no Kaji with the 3D world was released there.
- A change of NSGo's storage format before the last user has moved would need a change here.

## Verification

`TestImportStorage` covers a computer without Kaji, the changes in the log with a last line cut short, the entries left behind and a second start.
