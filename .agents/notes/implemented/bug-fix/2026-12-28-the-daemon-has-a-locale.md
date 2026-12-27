# Agent Note: The daemon has a UTF-8 locale

Status: implemented

## Problem

launchd, systemd and the Finder start programs without `LANG`, `LC_ALL` or `LC_CTYPE`, and everything a daemon starts inherits that. The shell of macOS then takes each byte of a Chinese character for a key of its own: `'汉字'` typed into a terminal of Kaji arrived as an empty string. Programs that agents and scripts run fall back to ASCII in the same way. A daemon started from a terminal was never affected, because terminals set `LANG`.

## Decision

- **The daemon sets `LANG` for itself when all three variables are unset or empty** (`localeenv.Complete`, called by `prepareDaemonEnv`, where it also completes its PATH). Terminals, their detached workers, sessions, scripts and the next daemon after a swap inherit it.
- **It is `en_US.UTF-8` on macOS and `C.UTF-8` elsewhere.** macOS always has the first. Linux systems often have no other than the second. Messages stay in English, as without a locale. Windows does not use these variables.
- **Anything the user has set stays**, also a locale that is not UTF-8. `LANG` is the weakest of the three, so a shell profile still wins.
- Kaji's own language does not depend on it. The app takes that from the system, in a process of its own.

## Alternatives considered

- **Set it only for terminals**: a smaller change. Sessions and scripts have the same fault, and there are over thirty places that start programs.
- **Write it into the service file**: services that are installed already would not get it, and a daemon that the app starts has no such file.
- **Take the language of the system**, such as `ja_JP.UTF-8`: command line tools would speak the user's language. Agents and parts of Kaji read their output and have only seen it in English.
- **Set only `LC_CTYPE`**: sorting, dates and numbers would stay as they are. Terminals set `LANG`, so a daemon started by a service would still differ from one started there.

## Consequences

- Terminals and session workers that were started before the update keep their environment until they end.
- Tools may sort names and write dates by the rules of the locale where they went by bytes before. That is what they do in a terminal.
- A Linux system without `C.UTF-8` treats it as no locale, as before, and some tools warn about it.
- ssh passes `LANG` on to other computers where its configuration says so.

## Verification

`locale_unix_test.go` in `daemoncmd` removes the three variables, prepares the environment as a daemon does and types `汉字` byte by byte into a real `/bin/sh`. On macOS it fails without the change. `localeenv_test.go` covers unset and empty variables and that each of the three is kept. `TestSlowWorkerAcceptsBurstInput` failed on a computer whose test service has no locale and now sets one the same way.
