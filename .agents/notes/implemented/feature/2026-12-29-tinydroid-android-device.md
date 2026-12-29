# Agent Note: Tinydroid as an Android device option

Status: implemented

## Problem

Running an [Android emulator](2026-12-26-attached-devices-are-displays.md) on Linux requires the full Android SDK, an AVD image, and hardware virtualization (KVM). On Linux x86-64 hosts without KVM or Android Studio, users had no lightweight way to start and view an Android environment from Kaji's [remote desktop](2026-12-27-simulators-start-from-the-remote-desktop.md) or install and inspect debuggable builds from desktop, phone, or CLI. At the same time, Tinydroid (`sgelas/tinydroid`) only runs on Linux x86-64 and deliberately restricts execution to one instance per computer with debuggable-only automation to prevent phone-farm abuse.

## Decision

Kaji integrates Tinydroid as a single Android device option (`tinydroid:default`) alongside AVDs and iOS simulators, strictly respecting its host constraints and anti-farm design.

- **Linux x86-64 only, explicit macOS status**: The `tinydroid` maker is registered on every platform. On macOS (and any non-Linux or non-amd64 host), it reports `RemoteSimulatorUnsupported` with a clear reason (`"Tinydroid is not supported on macOS; it requires a Linux x86-64 host."` on Darwin). Both the Simulators menu in desktop/phone remote device views and Remote Desktop Settings show Tinydroid's status explicitly, and daemon/CLI/UI refuse start, stop, install, and logcat requests against unsupported entries.
- **One device per computer, no lock bypass**: Kaji exposes only `tinydroid:default`. Before starting, the daemon checks `/proc/self/mountinfo` to confirm `/dev/full` is on real `devtmpfs`, refuses a second launch if a Tinydroid instance is already present on `adb` or port `5555`, and surfaces Tinydroid exit code `3` as an anti-farm single-instance error. Foreign instances (not started by the current daemon) require explicit confirmation (`--foreign` or dialog) to stop.
- **Lifecycle, ADB 5555, and web UI**: On a suitable Linux x86-64 host where the `tinydroid` binary and `image/` (`image/system`) directory are installed (configurable via `KAJI_TINYDROID_PATH`, `KAJI_TINYDROID_SYS`, `KAJI_TINYDROID_DATA`, and `KAJI_TINYDROID_SERVE_PORT`), Kaji starts Tinydroid detached with `--serve <port> --net --adb 5555 --sys <image-dir>` (and optional `--data <dir>`), connects `adb` to `127.0.0.1:5555`, and exposes both `WebURL` and `ADBAddr` in the simulator listing and device menu. Stopping disconnects any TCP loopback Tinydroid transports and sends `SIGTERM` with a `SIGKILL` fallback only for Kaji-managed or explicitly confirmed instances.
- **Screen and input via `adb` only**: Once running, Tinydroid appears as a normal Android [device display](2026-12-26-attached-devices-are-displays.md) in both desktop and phone remote views with [device buttons](2026-12-29-home-back-power-and-shake-of-a-device.md) and rotation via `wm user-rotation`. Kaji never connects to `--serve`'s human WebSocket for screen capture or input, keeping Tinydroid's debuggable-only automation boundary intact and leaving the web UI free for direct browser access.
- **Debuggable-only APK install and logcat**: Two new daemon RPCs (`remote_device.install` and `remote_device.logcat`, gated by `reqDaemonManage` and `ServerFeatures.RemoteDeviceADB`) back the desktop/phone device menu, the responsive logcat viewer dialog, and `kaji simulator install` / `kaji simulator logcat`. Before calling `adb install` on Tinydroid, Kaji parses `AndroidManifest.xml` directly from the APK ZIP (binary AXML) and rejects any APK without `android:debuggable="true"`. Package-scoped `logcat` verifies `adb shell run-as <pkg> true` before filtering by `pidof <pkg>`, validates package names and filter specs, and caps output to 512 KiB.
- **Headless Linux Remote Desktop**: The Remote Desktop screen allows enabling the host switch when the daemon supports Remote Desktop even if the host has no X11/Wayland desktop display, so Linux x86-64 hosts can start and view Tinydroid remotely.

## Alternatives considered

- **Driving Kaji's remote view over Tinydroid's `--serve` WebSocket**: Strongest argument — `--serve` already streams Tinydroid's screen and accepts pointer/keyboard events directly over HTTP/WS without invoking `adb`. Rejected because `--serve` is Tinydroid's single-slot human browser UI; automating it from Kaji would hijack the user's browser session and circumvent Tinydroid's debuggable-only automation policy. Using `adb` reuses Kaji's existing Android display pipeline and preserves the anti-farm boundary.
- **Hiding Tinydroid on macOS**: Strongest argument — keeping macOS menus free of non-actionable rows reduces visual clutter. Rejected because users evaluating or switching between macOS and Linux hosts need to see clearly in the UI and settings why Tinydroid is unavailable on macOS rather than assuming it is missing or misconfigured.
- **Skipping local APK/package debuggable checks**: Strongest argument — letting `adb install` and `adb logcat` pass through avoids writing a binary AXML parser in `packages/daemon/devices`. Rejected because a release APK would either fail late with an opaque daemon/ADB error or install silently when Kaji's contract is explicitly debuggable apps only; pure-Go AXML inspection plus `run-as` verification makes the boundary explicit, fast, and testable without external tools.
- **Running multiple Tinydroid instances in separate mount namespaces or on alternate ADB ports**: Strongest argument — power users could run parallel Android environments on one Linux server. Rejected because Tinydroid's `/dev/full` `devtmpfs` lock and single-device-per-computer model are deliberate anti-farm protections that Kaji must respect without bypass.

## Consequences

- **Benefits**: Linux x86-64 hosts (including headless servers without KVM) gain a one-click Android device in desktop, phone, and CLI with web UI access, debuggable APK installation, and logcat inspection; macOS users get an unambiguous explanation in both the Simulators menu and Remote Desktop Settings.
- **Costs**: Kaji maintains a pure-Go Android Binary XML (`apk.go`) parser for checking `android:debuggable="true"` on Tinydroid installs, and ADB-based screencap/input has higher latency than a direct framebuffer stream. Users must install the `tinydroid` binary and `image/system` image on the Linux host separately; Kaji does not bundle or auto-download Tinydroid binaries.
- **Constraints**: Only one Tinydroid device can run per Linux computer, ADB is fixed to port `5555`, and non-debuggable APKs are refused on Tinydroid.

## Verification

- `packages/protocol` and `packages/client`: wire encoding/decoding for unsupported simulator states, `WebURL`/`ADBAddr`, `RemoteDisplay.ADB`, `ServerFeatures.RemoteDeviceADB`, and `InstallRemoteDeviceAPK` / `RemoteDeviceLogcat`.
- `packages/daemon/devices`: unit tests for AXML `android:debuggable` parsing (`apk_test.go`), Tinydroid host/platform/mountinfo checks, start/stop/foreign/exit-code-3 handling (`tinydroid_test.go`), and Android Tinydroid detection, rotation, install gating, and `run-as`-verified logcat (`android_test.go`).
- `packages/daemon/remotedesktop`: service tests for `InstallDeviceAPK` (path and inline bytes) and `DeviceLogcat` (`devices_test.go`).
- `packages/daemon/server`: RPC, permission (`reqDaemonManage`), and Remote Desktop toggle tests (`remote_simulators_test.go`).
- `apps/cli`: `TestSimulatorCommands` covering `simulator ls` detail output, unsupported refusal, `simulator install`, and `simulator logcat`.
- `apps/kaji/internal/uitest/hosts/simulators.go`: asserts the macOS unsupported Tinydroid row and reason caption in the simulator list.
