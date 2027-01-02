# Agent Note: The phone takes its interface from the computer

Status: implemented

## Problem

A merge reaches every daemon within minutes through `kaji rollout`, but a change of the phone's interface waited for an acceptance, an upload, Apple's processing and the user's update in TestFlight. The owner asked for the phone to follow the daemon without TestFlight.

The phone's app is Go, compiled ahead of time, that drives native UIKit controls through NSGo. iOS runs no native code that was not signed with the app, so nothing of that binary can be replaced on the device.

## Decision

The same source, `apps/companion`, also builds for the web, and that build is content. The daemon hands it out, and the installed app shows it in a web view in place of its own interface.

- **The computer publishes.** `make phone-ui` builds and `kaji daemon phone-ui publish` puts the build into `phone-ui` in the Kaji home, with files named by their hash. The daemon watches the record and pushes `phone_ui.changed`, so neither it nor the phone restarts. The files of the build before stay for a phone in the middle of its download.
- **The phone downloads over the connection it has** (`phone_ui.get`, `phone_ui.read`), so it works over Tailscale, AnyTLS, SSH and another host, and for every device that may read the daemon. It checks each SHA-256 and changes over only when all files are there. Files that did not change are not downloaded again. What it has starts without the computer.
- **The app is the shell around the page.** `apps/internal/system/computerui` serves the files on a loopback port and passes the page's sockets on to the computer. It puts the credential of the phone into their hello, so the page never has one. A secret for each run keeps other programs of the device out, and the page is held to the loopback address.
- **The app keeps its own connection and interface under the page.** Notifications, the widget, the Live Activity, Siri, background refresh and links are native and go on. What a notification or a link opens is in the app's own interface, which stays in front until the app is opened again.
- **A broken build cannot lock the user out.** The page says when its root is there, and until then the app's own interface stays in front and in use. A page that does not within 90 seconds, or whose process ends before that, is loaded once more. After the second failure it gives way to the app's own interface, and that revision is not tried again until the app restarts.
- **A page comes back with the app.** iOS closes the port of an app in the background and may end the processes of its web view. On 2027-01-02 that left an iPhone with the app's own interface: the page was to load again from the address that the web view already had, which does nothing, and the reload of the web view itself goes to an address without the key. Each load now has an address of its own, failures while the app is out of sight do not count, and the cookie with the key outlives the network process. The page's connection goes through the app's client, whose way to the computer can be dialed any number of times, also after the app replaced its own connection.
- **The user says when to load a new one.** Loading takes some seconds and the place the user is at, so a toast offers it. It also loads at the next start, and when the app returns after five minutes.
- **The computer says whether its phones show it** (`kaji daemon phone-ui on` and `off`, `PhoneUI.On`). While it is on, a phone offers the interface by itself and the user accepts it once for each computer. Off takes it from all phones at once, and those that had it get it back when it is on again. Whoever goes back to the app's own interface is not asked again. A phone that may only look on at a computer is not asked at all. Without either, the user turns it on in the phone's settings, and the switch shows only when the computer hands out an interface. The page has the same switch to go back.
- **One computer publishes for the fleet.** A host that has nothing published passes the phone's requests on to the control computer, and its news to the phone. When the control computer does not answer, the host says so instead of "none", so the phone keeps what it has. The phone then asks again, after 5 seconds and at longer intervals up to 5 minutes: a host that was just updated answers its phones before it has reached the control computer. Connected phones hear what they get now, not what the host has: when the host withdraws its own, it asks the control computer first, and `off` at a host that only passes things on reaches its phones too.
- **`kaji rollout` publishes the interface of each release** on the computer where it runs while that is on there, after the release and before the clients for computers. It compares the files of the phone's app (`.github/scripts/phone-ui-files.sh`) with those of the last one, because every change is a full download. One that does not build keeps nothing back and comes with the next release.
- **Each computer is a choice of its own.** A page may use the phone's microphone and camera, which a paired computer otherwise cannot reach, so turning it on for one's own computer must not take the page of a colleague's. The choice is kept for the saved entry together with the server ID, and is forgotten when the entry leads to another computer.
- **Each computer has a web view and a data store of its own.** All pages have the same loopback address, so in one store the page of one computer could read what another's kept, or leave a service worker there. Where web views cannot have separate stores, on Android and before iOS 17, the switch does not show.
- **`PhoneUIContract` is what the page expects of the app around it.** A change that an installed app cannot serve raises it, and an older app then keeps what it has and says that it needs an update.

App Review Guideline 2.5.2 forbids downloaded code that changes features, and the exception for code that WebKit runs, with 4.7 and section 3.3.1(B) of the developer agreement, holds as long as the page does not change the app's primary purpose, opens no store and leaves the system's security alone. The page is the same app from the user's own computer. Native parts, permissions, entitlements, widgets and the shell itself still need a build for the App Store.

This does not bring back the web app of [the releases](../simplification/2026-12-28-releases-without-the-web-app.md), nor the page for a phone's browser that [the phone's project](2026-12-26-the-phone-is-a-project-of-its-own.md) dropped: no release carries it, no browser is sent to it, and there is no second product to finish. The gate for [store builds](../process/2026-12-30-the-phone-app-is-accepted-in-the-simulator.md) is unchanged.

## Alternatives considered

- **An interpreter in the app for a bundle in JavaScript**, as React Native updates work: small updates, and widely accepted by App Review. The interface is some hundred files of Go, so it would have to be written again in another language and kept beside the first.
- **The daemon describes pages as data and native controls draw them**: a few kilobytes for each change, native look, and no code at all. Every page has to be rewritten for a vocabulary that the installed app knows, and whatever the vocabulary lacks waits for the App Store again. It fits single pages, not the whole app.
- **Draw NSGo's operations from a program on the daemon**: the thinnest client, and native. The boundary is internal to NSGo, every touch would wait for the network, and without a connection there would be no app.
- **The page straight from the daemon's port**, as `--web-ui-dir` serves the desktop's: no store and no proxy. It needs an address the web view can reach, which Tailscale, AnyTLS and SSH do not give, and the credential in the page.
- **Enterprise or ad hoc distribution**: real native updates without review. Apple allows the first only for a company's own employees, the second only for registered devices, and each update is installed by hand.
- **One switch for all computers**, as the first version had: less to turn on. It downloads and runs the page of every computer the user opens later.
- **On for everybody**: nobody would have to look for the switch. Neither the memory nor the start on a real phone is measured yet.
- **The computer turns it on without a word of the user**: no press at all. The page may use the phone's microphone and camera as soon as the app may, so a colleague's computer could listen in through a phone that is paired with it.
- **Each host publishes its own**: the rollout would copy 67 MB to every host for each change, and a switch on each would have to be kept the same.

## Consequences

- One build with this shell still has to go through TestFlight or the App Store. After it, changes of the interface do not.
- The WebAssembly is about 304 MB, and 67 MB compressed, which is the download for each change, since Go's linker moves everything. In the simulator the page's process held between 290 and 935 MB. An iPhone with little memory may end the page, and then the app shows its own.
- While the page shows, the app holds two interfaces and two connections.
- The page knows the computer that handed it out and the hosts which that one is connected to. Computers that only the phone is paired with are in the app's own interface.
- The page keeps its settings, such as the appearance, apart from the app's. It has no haptics and no Liquid Glass.
- The offer needs an app that knows `PhoneUI.On`. Older ones need the switch in their settings once, and follow off and each new one as well.
- The page comes some minutes after its release, and its tests are those of the release. Nobody accepts it in a simulator first, unlike a build for TestFlight.
- A computer that the phone is paired with decides what the app shows. It already runs the user's agents and sees every message.

## Verification

`packages/daemon/release/phoneui` covers publishing, downloads across a change and the watch. `apps/internal/system/computerui` covers damaged and hostile downloads, other programs, other origins and the credential. `TestPhoneShowsTheInterfaceOfItsComputer` pairs with a real daemon and goes through turning it on, an update, a page that breaks, leaving it and withdrawing it. `TestTheComputerOffersItsInterface` turns it on and off at the computer, `TestPhonesGetTheInterfaceOfTheControlComputer` reads it through another host, `TestPhonesOfAHostHearWhatTheyGetNow` switches that host while a phone is connected, and `TestPhonesGetTheInterfaceOfEachRelease` covers the rollout. `TestEachComputerHasItsOwnChoice` and `TestEachComputerHasItsOwnWebView` do so with two daemons.

In the iOS 27 simulator an installed app showed a changed title after `kaji daemon phone-ui publish` alone, with the same install and binary before and after. It also started from what it had with the daemon stopped, took text from a Pinyin keyboard in the page, and went back to its own interface through the page's switch. With two daemons the second one's switch was off, and a page found in `localStorage` only what the same computer's page had put there. No real iPhone was tried.
