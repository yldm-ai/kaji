# Agent Note: The phone app goes to the App Store

Status: implemented

## Problem

Kaji for iPhone and iPad had no listing, no answers to the App Store's questions and no way to be signed for it. On an iPad it started in Chinese whatever the language of the system, and its settings offered updates of their own, which App Review refuses.

## Decision

`mobile/store/` holds what App Store Connect shows and asks: the texts in English, Japanese and Simplified Chinese, price and territories, and age rating. `nsgo publish` reads it, so a change of the listing is a change of the repository.

- **Age rating.** The browser of a session has an address bar that opens any page, so `unrestricted_web_access` is true.
- **Encryption.** The app has published standard algorithms beside those of iOS and none of its own making. The owner answered on 28 December 2026 that this is no non-exempt encryption, for every build, so `ITSAppUsesNonExemptEncryption` is false in `mobile/nsgo.yaml` and App Store Connect asks no more. A declaration beside it would contradict that, and Apple takes none.
- **France** is left out of the territories until its encryption declaration is filed.
- **No updates in the app.** The App Store brings them, so Settings has that section on the desktop only.
- **Language.** An iPad starts in the language of the system, as a phone does.
- **Version.** Apple allows three numbers in a version. The App Store gets the first three of the desktop's release and its BUILD as the build number, so 0.2.2.104 is version 0.2.2, build 104. A small release therefore raises only the build number and a bigger one the version, by [the desktop's rules](2026-12-27-versions-rise-by-themselves.md). `.github/scripts/phone-version.sh` gives both, `make build-phone-store` builds with them, and the app shows "0.2.2 (104)".

## Alternatives considered

- Texts kept in App Store Connect only: nobody sees there who changed what, and three languages drift apart.
- The answer given by hand for each build: every upload waited for it.
- The number of commits as the build number: it always rises, but says nothing about which release of the desktop a phone's build belongs to.

## Consequences

Apple closes a version once it is in the App Store and takes no more builds of it. A release that raises only the build number therefore reaches TestFlight, and the App Store gets it with the next version. A version that already has a build numbered by commits takes no lower number, so the first upload with these numbers needs a version that has none.

Cryptography of the app's own needs a new answer of the owner before it ships. A new use of encryption, of web content or of data on the phone changes the declarations and the privacy page along with the code.

## Verification

`.github/scripts/phone-version_test.sh` covers the numbers. `TestFirstLanguage` and the settings check in `hosts_test.go`. The distribution build passed Apple's validation, and the same configuration was started fresh in simulators of an iPhone and an iPad, in English and Chinese, and paired with the released daemon 0.2.1.100.
