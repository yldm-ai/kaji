# Agent Note: Known color schemes, one for light and one for dark

Status: implemented

## Problem

Kaji had five tints of its dark look and one light look. The choice was a single row that mixed the mode with the tint: picking a tint switched to dark, and picking light forgot the tint. Somebody whose editor and terminal are in Solarized or Catppuccin had nothing that matches, least of all in the light.

## Decision

- Nine dark schemes and eight light ones come with Kaji, beside its own colors and the five tints: Catppuccin Mocha, Dracula, GitHub Dark, Gruvbox Dark, Nord, One Dark, Rosé Pine, Solarized Dark and Tokyo Night; Alucard, Catppuccin Latte, GitHub Light, Gruvbox Light, One Light, Rosé Pine Dawn, Solarized Light and Tokyo Night Light.
- Settings > Appearance asks three things: light, dark or as the system; the colors for light; the colors for dark. The two are kept apart, so a change of the mode, also the system's at sunset, brings the scheme chosen for it.
- The cards are the only place for it. The row "Appearance" above them chose the same light, dark or system once more and is gone; the search finds the cards by those words and by the names of the schemes.
- Picking a scheme shows it at once. Who follows the system keeps doing so and sees it when its turn comes.
- `theme.cycle` goes from light to dark to the system's choice and leaves the schemes alone. The welcome dialog asks for the mode only.
- The phone takes the same schemes for its own surfaces.
- A terminal without a color theme of its own takes the Ghostty theme of the same scheme, which the terminal library already ships. Tokyo Night Light has its nearest one, TokyoNight Day, and Alucard none, so that terminals stay in Kaji's colors there.
- The authors choose colors for code on one surface. Text in the app is smaller and stands on more of them. `palette` therefore moves quiet text, accent and red toward the scheme's own text color, in steps, until they reach 4.5:1 on the ground, the sidebar and a selected row, and faint text until it reaches 3.5:1. The rest stays as published.

## Where the colors come from

All are under the MIT license, checked on 2026-12-28 in the repositories themselves: `dracula/dracula-theme` (Dracula, Alucard), `catppuccin/palette`, `primer/primitives` (GitHub), `morhetz/gruvbox` (its README names MIT/X11), `nordtheme/nord`, `atom/atom` (One), `rose-pine/palette`, `altercation/solarized` and `tokyo-night/tokyo-night-vscode-theme`. Only color values and names are used, no files.

## Alternatives considered

- **An editor for one's own scheme**: plugins can already bring a theme, and an editor would have to keep people from colors they cannot read.
- **One scheme with a light and a dark side**: Nord and One come from different hands on the other side or have none, and many people want a quiet light look with a strong dark one.
- **The colors exactly as published**: comments in Solarized and Rosé Pine lie near 3:1, which the app's small text would not survive.

## Consequences

- A theme from a plugin still wins over both choices.
- A color theme picked for terminals stays. A plugin's theme brings no terminal colors, so terminals are in Kaji's own beside it.
- Colors in code and diffs do not change with the scheme.
- Shortcuts and automations that used `theme.cycle` to reach a tint now reach it by the mode.
- A new scheme is one line in `schemes.go`. The contrast test covers it without a change.

## Verification

`internal/ui/theme` checks the contrast of every scheme and tint on every surface, `internal/ui/shellkit` and `apps/companion/internal/mobile/pages` the picker on the desktop and the phone, `TestTerminalFollowsTheScheme` the terminals, and `TestKajiReadableColors` starts the app in each of them.
