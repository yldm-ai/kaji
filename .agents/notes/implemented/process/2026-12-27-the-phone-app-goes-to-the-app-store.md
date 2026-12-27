# Agent Note: The phone app goes to the App Store

Status: implemented

## Problem

Kaji for iPhone and iPad had no listing, no answers to the App Store's questions and no way to be signed for it. On an iPad it started in Chinese whatever the language of the system, and its settings offered updates of their own, which App Review refuses.

## Decision

`mobile/store/` holds what App Store Connect shows and asks: the texts in English, Japanese and Simplified Chinese, price and territories, age rating and encryption. `nsgo publish` reads it, so a change of the listing is a change of the repository.

- **Age rating.** The browser of a session has an address bar that opens any page, so `unrestricted_web_access` is true.
- **Encryption.** The app has published standard algorithms beside those of iOS and none of its own making. `ITSAppUsesNonExemptEncryption` is left out of the app, because neither of its values says that; the answers are given for each build.
- **France** is left out of the territories until its encryption declaration is filed.
- **No updates in the app.** The App Store brings them, so Settings has that section on the desktop only.
- **Language.** An iPad starts in the language of the system, as a phone does.
- **Version.** The App Store gets the first three numbers of the release, and the number of commits as the build.

## Alternatives considered

- Texts kept in App Store Connect only: nobody sees there who changed what, and three languages drift apart.
- `ITSAppUsesNonExemptEncryption: false`, which ends the questions for each build: it claims an exemption, which is for the owner to clear.

## Consequences

A new use of encryption, of web content or of data on the phone changes the declarations and the privacy page along with the code.

## Verification

`TestFirstLanguage` and the settings check in `hosts_test.go`. The distribution build passed Apple's validation, and the same configuration was started fresh in simulators of an iPhone and an iPad, in English and Chinese, and paired with the released daemon 0.2.1.100.
