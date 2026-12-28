# Agent Note: The Linux package brings a font for Chinese and Japanese

Status: implemented

## Problem

On a bare Ubuntu 24.04 the published `.deb` works, but the language names 日本語 and 简体中文 are boxes. The system has no font with these characters, and Kaji ships none.

## Decision

- **`fonts-noto-cjk` is a recommended package** in `linux.recommends` of `apps/kaji/nsgo.yaml`, beside Git and the GStreamer plugins. `apt` installs recommended packages by default.

## Alternatives considered

- **Depend on it**: the app starts and works without it, and a person with another font for these languages would have to install this one as well.
- **Ship a font with the app**: every platform would carry it, although all but a bare Linux have one.

## Consequences

- `apt` downloads about 60 MB more where this package is missing, also on a system with another font for these languages.
- The app's own update goes through `dpkg`, which does not look at recommended packages. Somebody who has Kaji already gets the font with `apt install fonts-noto-cjk`. The same holds for `--no-install-recommends` and the AppImage.

## Verification

The package name is in Ubuntu 24.04's archive, and NSGo writes `linux.recommends.deb` into the package as it does for the names already there. The new package itself was not built and installed for this change.
