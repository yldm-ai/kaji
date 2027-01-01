# Agent Note: The phone's bars are the system's glass where it has any

Status: implemented

## Problem

iOS 26 draws bars, controls and sheets in Liquid Glass. The phone's app drew its own headers, tab bar, composer and sheets on opaque surfaces, so beside the system's apps it looked like one of an earlier iOS. A material alone does not change that: how a bar joins the next page's while it is pushed, how content blurs under it and how the selection of a tab moves under a finger belong to `UINavigationBar` and `UITabBar`.

The same pages also run on earlier iOS, on Android, in the browser and without a window in tests, where none of this exists.

## Decision

`phone.SystemBars` is the one question: iOS 26 or later, on a phone or a tablet, not simulated on a desktop. Where it is true the bars are the system's. Elsewhere the app draws them as before, on a blur under a tint.

- **A page does not know who draws its bar.** It still builds `TabHeader` or `PushHeader`. `phone.UseSystemBar` gives a page of the stack the navigation bar, and the header puts its parts into it instead of drawing them. The last header that shows wins, because the four tabs share the bar of one page and a page can open another level in its own place. `phone.ProvideShown` tells a header whether its tab shows.
- **The way back is our key in the system's bar.** It closes what a page has open in its own place before it pops, counts the conversations that wait, and hides the list on a tablet.
- **A list scrolls on under the bar only when it is right below it.** `phone.UnderBar` says so at the list, and takes what may stand between, such as filters or the offline bar.
- **The tab bar is `mobile.TabBar`**, with the compose key beside it. Its badges are orange through a theme of their own, as the bar takes their color from the palette's danger.
- **Glass is for what floats.** `GlassStyle`, `GlassControl`, `Glass` and `SheetStyle` in `apps/internal/ui/phone/glass.go` are the only places that name a material. Rows, cards, bubbles and decision cards in a page must stay opaque: nothing may shine through what somebody approves there. Notices in the flow of a page and buttons in a row stay opaque too, as nothing passes under them.
- **The cards of Hosts are glass too** (`GlassCard`, through `LoadCard`, `GlassPanel` and `GlassRows`). They tell how a computer is and hold no command or request, so the reason for opaque cards does not reach them. The drawn material has no blur there: only the page's ground is behind a card, and a blur for each card of a list would cost and show nothing. A card that asks for an approval never uses them.
- **What the phone shares with the desktop takes the phone's material through `motion.Overlays`.** Menus, context menus, dialogs, the command palette, choices and the controls over a remote screen are built in packages that both apps link and that must not import `apps/internal/ui/phone`. The phone's root provides the surfaces (`phone.ProvideOverlays`); without them `motion` draws what NSGo does, so the desktop is unchanged. Phone code uses `motion.ContextMenu` and `motion.AlertDialog` instead of the ones of `ui`, whose sheets are opaque, and so does every package that the phone links (`go list -deps ./internal/ui/mobile/...`).
- **A field or button at a page's foot floats** (`phone.Foot`) where the system has glass: the list runs on under it to the screen's edge and gets what is covered as its bottom inset. The page is a `ListPage`, as a `PushPage` ends its content above the home indicator.
- **A floating notice is glass over an opaque surface.** Glass as small as a toast hardly blurs, so with a sheet's see-through color a line of the page stays sharp, if faint, under its text. Before NSGo's fix for glass in views that fade in (nsgo-dev/nsgo#7589) a toast had no glass at all, and the page showed through more strongly. Menus and sheets keep the sheet's color.
- **Increase Contrast** gets opaque surfaces with a border.
- **The composer floats over the transcript**, which reaches to the screen's edge. What covers the transcript is kept per conversation, as several can be on the stack and the shell's `ComposerHeight`, which notices use, belongs to the one on top.

## Alternatives considered

- **Glass on the drawn bars, everywhere**: one path instead of two, and tests would see what users see. The transitions between bars, the edge blur and the behavior of the tab bar would have to be imitated, and would still differ from the system's with each release.
- **The system's bars on every iOS version**: also one path on iOS. Before 26 they are flat and as wide as the screen, which would replace the floating bar the app has with an older look.
- **The system's back button**: brings its menu of earlier pages when it is held. It pops the page at once, so it could close neither a level within a page nor carry the count.
- **UIKit's own sheets**: float with a margin around them at half height. NSGo's sheet is attached to the edge and shares its close gesture, its keyboard handling and its tests with Android and the browser, so it keeps its behavior and takes the material.

- **Glass on every card**: one look for all pages. Decisions, commands and long text would lie on a material that takes its contrast from what is behind it.
- **UIKit's own menus and alerts (`base.MenuButton`, `core.Scope.ShowAlert`)**: the button's glass turns into the menu. They take plain titles, while the menus here have items that appear, are checked and change while open, and tests press them by ID. Only the material changes.

## Consequences

- The look and the transitions of the bars follow the system without work of ours.
- There are two paths. Tests run without UIKit: they can check what a header puts into the bar and which tab is chosen, not how it looks. A change to a header needs a look on a device with iOS 26 and on one before it.
- Holding the way back does not list earlier pages.
- The size of the system's tab bar is a constant in `tabbar.go`. If a release changes it, the compose key stands beside its middle until the constant follows.
- A list below filters, as in Control, starts under them and does not run under the bar.

Related: [the phone has its own shell](2026-12-26-the-phone-has-its-own-shell.md) and [small points on the phone](../bug-fix/2026-12-28-small-points-on-the-phone.md), whose computer under the title in two columns stays, as the list beside a page has a drawn header.
