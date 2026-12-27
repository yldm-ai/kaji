# Agent Note: A privacy page for Kaji on iPhone and iPad

Status: implemented

## Problem

The App Store asks for the address of a privacy policy, and the listing names `https://kaji.yldm.ai/privacy`, which did not exist.

## Decision

`/privacy` on the site covers Kaji for iPhone and iPad only, in the three languages of the site, linked from the footer. It says what the code does: no reports of crashes (errtrack is empty on iOS), data goes to the paired computers, a relay sees only encrypted frames of an offer with a key (packages/relay), and which data the app keeps on the device. Speech recognition is Apple's and does not insist on staying on the device, and Tailscale's own client uploads its logs, so the page names both.

A change that sends data somewhere new, such as push notifications or crash reports from the phone, changes this page and the privacy answers of the App Store together.

## Alternatives considered

- One policy for the desktop app too. The desktop app can send crash reports to Sentry once the user turned them on, and has more services, so it needs a text of its own.

## Consequences

The page names a date, which moves with each change of its text.

## Verification

`vp build`, `vp check` and `vp test run` in apps/site, and the built page looked at in English, Japanese and Chinese and at phone width.
