# Agent Note: Team projects show their own icons

Status: implemented

## Problem

Team project lists on phone and desktop did not display each project's own icon: phone cards always showed a colored initial tile, and desktop cards showed a generic folder crest. On the daemon side, `files.FindIcon` also missed common repository avatars, brand marks, Next.js `apple-icon` files, WebP/JPEG icons, and custom-named icons declared in `index.html`, web manifests, or `nsgo.yaml`, and scaled raster icons down to 64 px, which looked soft on 3x phone tiles.

## Decision

- `packages/daemon/workspace/files/icon.go` expands `iconTiers` to recognize repository avatars (`avatar.*`, `repo-avatar.*`), app icons (`appicon.*`, `app-icon.*`, `apple-icon.*`, `apple-touch-icon.*`, sized icons), favicons, and logos/brand marks across SVG, PNG, WebP, JPEG, and ICO formats.
- When no standard-named icon file matches, `findDeclaredIcons` checks `nsgo.yaml`, `manifest.json`/`site.webmanifest`, and `index.html` for strictly local relative icon paths inside the project root (rejecting remote URLs, data URIs, skipped directories, and parent-directory escapes).
- `findIcons` returns the full ranked candidate list so `ProjectIcon` falls through to the next candidate if a raster icon fails to decode (for example a Git LFS pointer), while still failing immediately on `store.OwnFile` or `place` access refusals so [read-only symlink protection](../bug-fix/2026-12-28-a-viewer-reads-the-file-that-was-checked.md) holds unchanged.
- `IconSide` increases from 64 to 128 px so raster icons remain crisp on 44 pt 3x phone tiles and Retina desktop cards while staying small over the wire.
- `apps/internal/state/project_icons.go` tracks `ConnStatus` in `ProjectIcon` so reconnects fetch icons automatically, and `RefreshAll` clears only missing/failed lookups so newly added icons appear on refresh without flickering cached ones.
- `apps/internal/ui/shellkit/project_icon.go` adds `ProjectTile`, used by desktop Team (`apps/internal/ui/desktop/screens/bots.go`) to show each project's SVG or PNG icon and fall back to its initial letter on its identity color.
- Phone Team (`apps/internal/ui/phone/pages/team.go`) shows each project's icon on both the project list cards (44 pt) and the pushed project detail header (38 pt), falling back to the initial tile when no icon exists.
- `apps/internal/system/demohost` advertises `ProjectIcons` and serves built-in SVG icons for its demo projects so demo mode exercises the same path.

## Alternatives considered

- Fetching GitHub owner or organization avatars from `RemoteURL`: rejected because GitHub avatars belong to the owner/org rather than the individual repository, causing every project in an organization to show the same image instead of the project's own icon, and adding external network dependencies.
- Using a generic folder icon as fallback on desktop Team: rejected in favor of a consistent initial-letter tile across phone and desktop Team lists so projects without icons remain visually distinct.

## Consequences

- Raster project icons transfer up to 128x128 PNGs instead of 64x64, modestly increasing per-project one-time fetch size while keeping icons sharp on high-DPI phones.
- Both phone and desktop Team lists reuse the existing `project.icon.request` protocol with zero wire breaking changes or new third-party modules.

## Verification

- `packages/daemon/workspace/files/icon_test.go` covers repo avatars, Next.js `apple-icon`, WebP logos, custom-named icons in `index.html`, web manifests, and `nsgo.yaml`, remote/parent-path rejection, and fallback past corrupt raster files.
- `packages/daemon/server/read_paths_test.go` verifies read-only symlink refusal remains enforced.
- `apps/internal/ui/phone/pages/team_test.go` and `apps/internal/ui/desktop/screens/team_test.go` verify SVG, PNG, and initial-letter fallback rendering.
- `TestTeamShowsEachProjectsOwnIcon` (`apps/ade`), `TestPhoneTeamShowsEachProjectsOwnIcon` (`apps/companion`), and `TestTeamProjectIconsOnDemo` (`apps/companion`) verify end-to-end rendering with screenshots across real project files.
