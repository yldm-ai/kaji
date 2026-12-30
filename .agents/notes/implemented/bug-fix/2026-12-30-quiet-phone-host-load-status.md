# Agent Note: Quiet per-host load status on the phone

Status: implemented

## Problem

Three related UX defects made the phone's Hosts screen noisy and frustrating whenever a host ran hot:

- **Noisy high-load UI.** The Hosts tab placed a full `PhonePressure` card with heavy-process Stop rows above the computer list, added alert-triangle and alert-octagon icons beside meter labels, and lit an orange badge on the Hosts tab.
- **Tapping close popped the warning back up.** The `×` button opened a menu instead of dismissing, and its first option (`PressureHideUntilClear`) matched only a single episode's exact `Since` timestamp and `Kind`. As load fluctuated between CPU and memory or restarted an episode, the dismissed warning reappeared. Timed mutes (`For 1 hour`, `Until tomorrow`) also stored `Until` alongside `Since` and `Kind` and broke when the pressure kind changed. On Activity and Workspaces, `PhoneControl`'s touch-freeze logic also kept `Pressure = true` on screen while a tap was finishing.
- **Incomprehensible dropdown labels and scheduler jargon.** Menu items read `"Until it clears"`, `"For 1 hour"`, and `"Until tomorrow"` without saying what they did, and host cards surfaced internal terms such as `"taints"`, `"daemon"`, `"Draining"`, and `"Limits in use"`.

## Decision

- **Quiet status dot and single line per busy host.** Each `phone.LoadCard` on the Hosts tab renders an optional single-line `hostAlertBar` footer inside the card's Liquid Glass frame (`GlassCard`): a 7 pt status dot, one plain label (`High CPU`, `Low memory`, or `Low disk space`), an overflow `···` trigger, and a direct `×` close button. Meter labels replace warning triangles/octagons with a calm 6 pt dot, the Hosts tab drops the orange pressure badge, and the Hosts tab removes the top `PhonePressure` banner. Heavy-process Stop rows live on the host's own detail page (`hostHeavyTasks`), where the user already chose to inspect that computer.
- **One-tap close that stays dismissed.** `state.PressureHideDismiss` sets `Stay: true` on `PressureDismissal` and is persisted per host in `HostResources.HostDismissals` (`kaji.hostLoadDismissals`). `HostResources.Dismissal` (`kaji.hostPressureDismissal`) only serves a daemon that is not in the list of computers: it does not say which computer it was for, and while it was written and read for the active host too, hiding the warning of one computer hid it on every other that became active. Once dismissed, a host's load warning stays hidden across fluctuating `Since` timestamps, `Kind` switches, and app restarts until the user re-enables host load warnings (`SetHostPressureWarnings(true)` clears saved dismissals). Timed mutes (`PressureHideHour`, `PressureHideTomorrow`) ignore `Since` and `Kind` until `Until` expires. In `PhoneControl`, `next.Pressure` always clears immediately when `Notice()` becomes nil even while touch-freeze holds list order steady.
- **Single page-level Liquid Glass options sheet with plain action labels.** Tapping `···` opens one `phone.Sheet` mounted at `PhoneHosts` page root (`hostAlertSheet`, using `phone.SheetStyle`), presenting plain verb-led choices: `Open host details`, `Dismiss warning`, `Mute warnings for 1 hour`, and (for the active host) `Turn off load warnings`. The `PhonePressureLine` pill on Activity and Workspaces adopts the same quiet Liquid Glass single-line treatment with direct one-tap close.
- **Plain language on the phone host screen.** `phonePhaseWords` and `phonePlacementWords` translate scheduler states into everyday phrases (`Finishing tasks`, `Only selected tasks`, `Tasks paused`, `Restarting`, `At task limit`, `Needs update`, `Not linked`, `Capacity`) while omitting redundant resource-pressure placement lines on cards that already show live meters and status. Desktop `hostview.PlacementWords` stays unchanged for desktop callers and tests.

## Alternatives considered

- **Keep a compact top banner above the host list on Hosts.** A single banner can only speak for the active host and still shifts the whole host list vertically when load arrives or clears. Putting a single quiet line inside each busy host's own card scales to linked hosts as well and leaves the rest of the list still.
- **Have tapping `×` open the mute-duration menu.** That preserves one-click access to timed mutes without an extra button, but violates the universal expectation that `×` closes immediately and was directly reported as the popup-reappearing bug. Separating direct `×` dismissal from the `···` options sheet makes both behaviors predictable.
- **Dismiss only per episode (`Since` + `Kind`) with a longer cooldown.** That would resurface warnings automatically on a future overload without user action, but busy developer machines cross thresholds repeatedly throughout a session; a cooldown still feels like the warning refused to stay closed. Persisting `Stay: true` until warnings are toggled back on honors the dismissal.

## Consequences

- **Benefits:** The Hosts screen stays calm and scannable under load, every touch target stays at least 44×44 pt inside narrow 320 pt layouts, tapping `×` dismisses immediately and permanently across samples/restarts, and the options sheet states each action in plain words across English, Simplified Chinese, and Japanese.
- **Costs:** A user who dismisses a host's warning will not see load warnings for that host again until toggling host pressure warnings back on in Settings (which clears saved per-host dismissals). Heavy-process Stop controls now take one tap into the host detail page instead of appearing directly on the Hosts tab.

Related: supersedes the Hosts top-banner point in [small points on the phone](2026-12-28-small-points-on-the-phone.md), and follows the Liquid Glass surface rules in [the phone's bars are the system's glass](../architecture/2026-12-28-the-phones-bars-are-the-systems-glass.md).

## Verification

- State unit tests: `TestPressureDismissal`, `TestPerHostDismissalStaysDismissed`, `TestDismissalStaysWithItsComputer` (`apps/internal/state`).
- Phone UI tests: `TestHostsTabQuietLoadStatusDismissAndPlainMenu` (`apps/internal/ui/phone/pages`), `TestControlBellAndPressure` (`apps/internal/ui/phone/pages`), `apps/internal/uitest/phone/hosts_tab.go`.
- Web visual verification at 390×844 phone viewport: `TestPhoneHostsQuietRedesign` (`apps/companion`).
