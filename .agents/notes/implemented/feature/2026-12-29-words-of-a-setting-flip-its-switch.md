# Agent Note: The words of a setting flip its switch

Status: implemented

## Problem

In the settings, on the desktop and on the phone, only the switch itself took a press. The words beside it, which are the larger target, did nothing. About thirty switches of the desktop also had no name for assistive technology, so a screen reader said "switch, on" without the setting.

## Decision

The words are a label of the switch in NSGo's sense (`core.View.LabelFor`), like a label of a form on the web.

- `motion.FormRow` does this by itself for a row that ends in one lone `motion.Switch`: a press on its title, its detail or the space between them flips the switch. The switch is named by the title unless it has a name of its own.
- On a phone the same row becomes a `SettingsLine`, which passes the label on.
- Rows that are built by hand, such as the kinds of notifications or the picker of issues, name their switch themselves.
- A switch that is off limits makes the whole row off limits, because a label follows the state of its control.

The row does not become a button. It has no place of its own in the tab order and is not announced as a second control.

## Alternatives considered

- **A press handler on the row**: the row would be a second control for the keyboard and for a screen reader, and it would need its own disabled state.
- **All rows that hold a switch**: hooks, rules, skills, tool servers and labels name a thing that has several buttons. A press on their name does not say which one is meant, so they stay as they are.
- **Rows with something below the words**: text, fields or buttons under the words would flip the switch too, so only the switch gets its name there.

## Consequences

- A press on a detail text no longer does nothing, so a stray press can change a setting. It is as easily flipped back.
- A new row with one lone switch gets this without a further line of code. A row that is built by hand has to set `LabelFor`.

## Verification

`TestSettingWordsFlipTheirSwitch` covers the desktop row with its exceptions, `TestPhoneSettingWordsFlipTheirSwitch` the phone settings and `TestNotifyState` the hand-built rows.
