# Kaji website design system

The language is adapted from the GitHub analysis in [awesome-design-md](https://github.com/VoltAgent/awesome-design-md) (analysis by getdesign.md, https://getdesign.md/license): a white sheet ruled with hairlines, large plain headlines and one colour for what can be pressed. It fits Kaji because the product is a dense, dark window, which stands out on a quiet page. Only the language is borrowed. The logo, colours, images and copy are Kaji's own.

## Colour

Tokens live in `src/styles.css` under `@theme`. Use the tokens, never raw hex values in components.

| Token               | Value                | Use                                                                        |
| ------------------- | -------------------- | -------------------------------------------------------------------------- |
| `blue`, `blue-deep` | `#2456d6`, `#1a43ad` | Primary buttons and their hover, links, step numbers, the closing band     |
| `sky`               | `#86aeff`            | The ground behind the first product image. Nothing else                    |
| `tray`              | `#dfe8fd`            | The ground behind the other product images, hovered parts                  |
| `mist`              | `#f4f6fa`            | Soft bands, commands, the current page in the navigation                   |
| `line`              | `#dce1ea`            | Hairlines                                                                  |
| `ink`, `ink-soft`   | `#14171d`, `#545c6a` | Text on light ground                                                       |
| `night`, `moon`     | `#12151b`, `#b3bbc9` | The board, Skyport's images and the footer, and the secondary text on them |

Kaji's mark is the wing of the apps, in its colors for a light ground and, in the footer, for a dark one. The blues sit beside the mark's own and keep text readable on them. The site has one appearance.

## Type

- Figtree, for headlines (600, tracking -0.03em) and text (450–600). It is self-hosted through Fontsource (SIL Open Font License).
- Code: the system monospace stack.
- Chinese and Japanese use the system fonts with normal tracking.

## Layout

- Twelve columns in a 78rem wrap. A headline takes seven, and what explains it takes five beside it, aligned to its last line. Below 64rem they stack.
- Everything starts at the left edge. Nothing is centred except an image in its tray.
- Hairlines separate items of a list. A line in `ink` starts a new step.
- The home page follows one task. Its steps are numbered because they happen in that order; do not number anything else for looks.

## Shape

- Buttons are 40–48px tall with 8px corners. Trays and panels have 12px corners.
- Only product images in a tray cast a shadow (`shadow-window`), and the language menu (`shadow-menu`).

## Product images

- Images are real captures from Kaji's UI scenarios with demo data. They show the desktop app without the skin of Kaji Studio; only the Skyport page, which is about Studio, shows Studio. Do not draw imitations of the interface.
- The text in an image has to be readable at the size it is shown. Crop to the part that the text beside it is about, and give an image whose crop is still too wide for a phone a `phone` version.
- Capture them again when the interface changes, run `scripts/shots.sh`.

## Motion

None, apart from colour changes on hover.
