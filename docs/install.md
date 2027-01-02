# Install and update

How to install Kaji on macOS, Linux and servers, and how it updates itself.

## Downloads

macOS and Linux have the desktop app, the daemon and the CLI. An iPhone or iPad connects to a computer that runs Kaji, see [Pair a phone](getting-started.md#pair-a-phone); there is no public release of that app yet.

The desktop app includes the CLI and manages a local daemon for you. Choose the standalone CLI only if you want to run Kaji from a terminal without installing the app.

| Platform | Desktop app | Standalone CLI ([latest release](https://github.com/yldm-ai/kaji/releases/latest)) |
| --- | --- | --- |
| macOS · Apple silicon | [DMG](https://kaji.yldm.ai/download) | [kaji-cli](https://github.com/yldm-ai/kaji/releases/latest/download/kaji-cli-darwin-arm64) |
| macOS · Intel | None | [kaji-cli](https://github.com/yldm-ai/kaji/releases/latest/download/kaji-cli-darwin-amd64) |
| Linux · x64 | [Install script, .deb or AppImage](#linux) | [kaji-cli](https://github.com/yldm-ai/kaji/releases/latest/download/kaji-cli-linux-amd64) |
| Linux · arm64 | [Install script, .deb or AppImage](#linux) | [kaji-cli](https://github.com/yldm-ai/kaji/releases/latest/download/kaji-cli-linux-arm64) |

On macOS, open the signed and notarized DMG and drag Kaji to Applications.

To check a standalone CLI download, run `chmod +x kaji-cli && ./kaji-cli version --json` on macOS or Linux.

## Linux

```sh
curl -fsSL https://github.com/yldm-ai/kaji/releases/latest/download/install.sh | sh
```

On a computer with a desktop the script installs the app: the `.deb` on Debian and Ubuntu, elsewhere the AppImage, in `~/Applications` and in the menu. Both are also in the [latest release](https://github.com/yldm-ai/kaji/releases/latest). The app needs GTK 4.14 or newer, as in Ubuntu 24.04, Debian 13, Fedora and Arch, and it updates itself.

On a server the script puts only `kaji-cli` into `~/.local/bin`. Run `~/.local/bin/kaji-cli daemon service install` to start the daemon, which runs your sessions, and `~/.local/bin/kaji-cli pair` for a QR code and a link that connect a phone or another computer. Whoever opens that link gets full control of this computer and of those connected to it; `--preset operator` or `--preset viewer` gives less. You can also install it [over SSH](#another-computer-over-ssh) from Kaji on your computer. `KAJI_INSTALL=app` or `KAJI_INSTALL=cli` before `sh` chooses for the script.

The daemon updates itself, see [Updates](#standalone-daemons).

Where other programs need the memory too, limit what the agents and their builds may take together. With systemd they run in `kaji-agents.slice`, apart from the daemon: `systemctl --user set-property kaji-agents.slice MemoryHigh=12G MemoryMax=16G`. When the user, the service or the container has a limit already, Kaji places work by that limit instead of the memory of the computer, and with systemd the agents get seven eighths of it, so that the daemon goes on when a build takes too much. A value that you set for `kaji-agents.slice` stays. The memory of the computer counts as such a limit too. For a daemon that runs as a system service of root, leave out `--user` in these commands.

When programs that Kaji did not start use up the memory, a computer with Linux does not answer for minutes. To stay online, the daemon reserves an eighth of the memory for itself, at most 1 GB. Above the systemd of its user only root can do that, so `kaji daemon service install` prints the command for it, as the log of the daemon does while the reserve is missing: `for u in user.slice user-1000.slice user@1000.service; do sudo systemctl set-property $u MemoryMin=1024M; done`, with the number of your user. Nodes that Kaji creates in a cloud have it from the start. A `MemoryMin` that you set yourself stays.

WSL also stops a distribution 15 seconds after the last `wsl.exe` has ended, with the daemon in it. To keep it running, put `instanceIdleTimeout=-1` under `[general]` and `vmIdleTimeout=-1` under `[wsl2]` in `%UserProfile%\.wslconfig`, run `wsl --shutdown` once, and let the Task Scheduler of Windows run `wsl.exe -- true` at startup and every few minutes, which starts it again after a crash.

The daemon keeps one core free of the agents (a quarter of the CPU on a computer with fewer than four cores), so that it answers while they build. With a systemd that may control the CPU for the user, as on Ubuntu 24.04, that is a `CPUQuota` of `kaji-agents.slice` and a low `CPUWeight` of `kaji.slice`, and a value that you set yourself stays: `systemctl --user set-property kaji-agents.slice CPUQuota=600%`. On other Linux systems the agents stay off one core of a computer that has four or more.

Run the daemon as a normal user. As root, a session with `full-access` runs any command as root without asking, and sessions start in that mode unless you choose another. Some WSL2 distributions have root as their only user, so check with `whoami` there. To be asked, set `default_mode_id: default` for the provider in `config.yaml`. Claude Code refuses to skip approvals as root by itself, so Kaji answers its requests instead.

## Another computer over SSH

`kaji-cli host install user@server` installs Kaji on a macOS or Linux computer you can reach with SSH and starts its daemon, which only that computer itself can reach; other computers use the SSH connection. An update leaves the address as it is, so a daemon that you made listen on every address keeps doing so. One that listens on a single other address moves to `127.0.0.1` when you install over SSH, because the SSH connection ends there. In the app, add an SSH host and choose **Install / start Kaji**. Kaji shows the key of a computer it does not know and connects once you trust it. If the computer takes no key of yours, sign in once with its SSH password: that installs your public key there, and the password is not saved. When you connect to a computer set up this way and its Kaji is older than yours, the app updates it. Sessions and terminals keep running meanwhile, and other work, such as a running script, finishes first. When that computer has a different system or processor, Kaji downloads the official release of the same version, checks its signature and copies it over, so the other computer needs no internet access. A version you built yourself has no official release, so it installs only on computers of the same system and processor. If the other computer already has a newer Kaji, update yours first; `kaji-cli host install --downgrade user@server` replaces it with your older version instead.

## Another computer through an AnyTLS server

If your home network already has an [AnyTLS](https://github.com/anytls/anytls-go) server, such as sing-box, Kaji reaches the computers behind it by itself, without a system VPN or another app on the phone. The daemon has to listen on an address that the server can reach (`kaji-cli onboard --listen 192.168.1.10:6767`). Every client that is not on the daemon's own computer has to be paired or use the daemon's password.

On that computer, `kaji-cli pair --anytls -` reads the link of your server from standard input, `anytls://password@home.example.com:8443/?daemon=192.168.1.10:6767`, and prints a QR code. Scan it with the phone and the computer stays connected wherever you are. The code holds the AnyTLS password and gives full control of the computer unless you add `--preset operator` or `--preset viewer`, so show it only to your own devices. You can also choose **AnyTLS** when you add a computer in the app and fill in the server, its password and the computer's address.

A server with a self-signed certificate needs the certificate's SHA-256 fingerprint, as `&pinSHA256=` in the link or in the form; `openssl x509 -in cert.pem -noout -fingerprint -sha256` prints it. The app and the command line keep Kaji's own pairing: the AnyTLS password only opens the way to the daemon. The stretch from the AnyTLS server to the daemon is plain WebSocket on your network, as with a direct address.

If you have no such server yet, [the join kit](../deploy/anytls/README.md) writes the configuration of one for the computer that joins. It opens one port, which leads to the Kaji daemon there and to nothing else.

## Kaji in the browser of a computer without the app

A server that has only the command can also serve the app itself, for the browser. The releases have no build of it for that, so make one, which needs the app's private modules, and give the daemon its folder:

```sh
go tool nsgo build -target web -installers=false -output /tmp/web apps/ade
kaji daemon run --web-ui-dir /tmp/web/Kaji-<version>-web
```

The [Docker image](../deploy/docker/Dockerfile) builds the app and has it in its command. `kaji daemon web-ui` says what the daemon serves. Serving the app changes neither the address the daemon listens on nor who may connect: by default only the computer itself can open `http://127.0.0.1:6767/`. From another computer, forward the port with `ssh -L 6767:127.0.0.1:6767 <server>`. If you open the daemon to a network with `listen_addr`, set a password with `kaji daemon set-password` first; `kaji daemon set-password --remove` removes it.

## Updates

In the desktop app, open **Settings → General → Software updates** and choose **Check for updates**. With **Automatic** enabled, Kaji can also download a compatible CLI from the same release, verify its signed manifest and restart the local daemon once nothing would be interrupted. On macOS and Linux, running session turns and terminals live in processes of their own: they go on during the restart, and the next turn runs on the new version. The desktop window stays open during a backend update. Remote hosts update themselves, as described below. CLI binaries selected through `KAJI_CLI_PATH` are managed separately.

The app itself looks for a new version every ten minutes and downloads it in the background. On a Mac it restarts into it once nobody has used the computer for five minutes and nothing is open that a restart would lose, such as a call or an unsaved file. Agents, sessions and terminals go on meanwhile, also when the daemon is set to stop with the app. To do it at once, choose **Restart now** under the bell at the bottom of the sidebar. When the new version does not start, the Mac puts the old one back, says so there, and waits for the next version. On Linux the app installs the update when you quit it. With **Automatic** off, nothing is installed until you ask for it.

`kaji daemon swap <binary>` and `kaji daemon upgrade --from <repo>` select a local daemon build for a home. The app keeps using it until the CLI it ships with is newer. `kaji daemon swap --bundled` returns to the daemon of the running app right away (macOS). A daemon that was started with `--web-ui` or `--web-ui-dir` goes on serving the web app after a swap and after an update over SSH. A daemon that runs as a service goes on under launchd or systemd with the new build; after a crash or a restart of the computer, the service starts the build it was installed with. If the daemon or the new build is too old for that, the new one starts outside the service, and the command says so.

The daemon copies its database into the `backups` folder of its home once a day while it changes, and before every upgrade. `kaji daemon backup list` shows the copies, `create` makes one now, and `restore <name>` puts one back while the daemon is stopped.

### Standalone daemons

A daemon that runs without the desktop app on macOS or Linux, as a service, over SSH or with `kaji daemon start`, installs new releases by itself. It looks for one every 15 minutes, checks its signature and tries it out in an empty home. Then the daemon replaces itself:

1. The new version proves on a copy of your database that it can work with it. Until then, nothing changes.
2. The daemon waits until it runs no work that only it can finish, saves everything and becomes the new version. It stays the same process at the same address, so there is never a second one.

Nothing has to stop for that:

- Running session turns and terminals live in worker processes of their own, which the new version connects to. Each session's next turn runs on the new version.
- Running scripts go on, and none of their output is lost.
- Connections that arrive during the change wait for it, and open ones reconnect.
- Work that only the daemon itself can finish, such as a session move, a Kiln job or a turn without a worker, is not cut short. The update waits for it, and the daemon takes new work as usual until then.
- A version that does not start, hangs while it starts or stops answering at once gives way to the previous one by itself. One that crashes within ten minutes does too, as soon as the service manager starts the daemon again. That release is then skipped.

The service manager (launchd or systemd) starts a daemon again that crashed, and running session turns and terminals go on. A daemon that you started by hand stays down until you start it again.

The `kaji` command follows the daemon. On macOS and Linux, a daemon that runs as a service, or for the default home, links an existing `~/.local/bin/kaji` to its own build each time it starts, so `kaji --version` names the version of the daemon after every update. It leaves a program that is not Kaji alone. `kaji daemon link-cli` does it at once and also creates the command. An installed file elsewhere is not replaced. When that file is an older release than the build the daemon updated itself to, it hands every command to that build, so both have one version and `kaji daemon status` shows one. After a rollback it goes back with the daemon. To run the installed file itself, set `KAJI_NO_FORWARD=1`. A build of your own runs itself when you call it by its path. Command lines from before this existed cannot do it: install a current release over them once.

Every daemon also serves a web page with the live state of itself and all hosts it is connected to: version, state, sessions, workers, uptime, about how many more sessions fit now, what limits it and what to do about it, charts of CPU, memory and running sessions over the last half hour, and the last change to another version. Select a total to filter the list or an alert to open the affected host. The alert list covers the whole fleet even while you look at one host. Select **24h history** to see when each host could accept automatic work. Filter by host or reason, compare the last 1, 6 or 24 hours and export matching incidents as CSV. The daemon records up to 128 spans per host in memory, including while the page is closed. A restart clears them. Gaps count toward neither healthy nor affected time. Select **Since opening** to review up to 50 alert changes seen since the page opened. Select an entry or the pulse icon beside an active alert to compare the readings and limits at that observation with current readings. The charts show up to five minutes leading up to the event. Compare current, average and peak readings over 5, 15 or 30 minutes and download the samples as CSV. Select a peak to compare hosts at that moment, or cycle through the metrics every 15 seconds. Expand a host to see its limits, uptime and last version change, or to open its work in Control. Both pages let you pause updates and share your language and appearance settings. Open `http://127.0.0.1:6767/status` on its computer, or from elsewhere after `ssh -L 6767:127.0.0.1:6767 <host>`. It asks for the daemon's password if there is one. The same data is at `/status.json`. To open it on a phone, see [the control page](control-center.md#control-page-on-a-phone). In the app, **Settings → Hosts** shows it.

**Settings → Daemon → Version** in the app shows which version the connected computer runs and its last change. It also updates and rolls back. On a server without the app, or for another host with `--host`, use the CLI:

```sh
kaji daemon status      # the version, the last change and the updater
kaji daemon update      # look for a newer release now and install it
kaji daemon rollback    # go back to the previous version; auto-update skips the current one
```

Workers start and end by themselves, so they have no list. The ⋯ menu of a session's chat shows the worker of that session live: version, state, current turn, process and the daemon it is attached to. `kaji inspect <session>` prints the same.

A rollback asks first unless you pass `--yes`. It keeps the database as the newer version left it, and is refused when the previous version cannot read it.

`kaji daemon logs` has the details. To turn automatic updates off or change the interval (at least 5 minutes):

```sh
kaji daemon config set auto_update.enabled false
kaji daemon config set auto_update.interval_minutes 60
```

Only official releases update themselves: not a build of your own, the Docker image or a daemon pinned with `kaji daemon swap`. Public tunnel addresses of scripts close when the daemon changes.

Versions that still have `kaji cluster update` run a load balancer in front of the daemon, which cannot start a newer version. To move such a computer, run `kaji daemon service install` of the current release there once. Sessions and terminals go on; scripts stop. To keep running the daemon by hand, use `daemon stop` and `daemon start` instead, which also ends terminals.

## Crash reports

Kaji collects no usage statistics. Crash reports are off until you turn on **Settings → General → Privacy → Send crash reports** in the desktop app. While it is on, release builds of the desktop app report to [Sentry](https://sentry.io) (Functional Software, Inc.):

- crashes that happened since you turned it on, sent the next time Kaji starts
- a local daemon that did not start for no known reason

A report holds the kind of error, the functions, source file names and lines of the stack, the app version, the system and the processor type. It never holds your code, prompts, terminal output, commands, environment values, file paths, project or host names, user name or the text of an error. As with any server, Sentry sees the IP address a report comes from. One run sends at most 20 reports and each kind once.

Turning the setting off stops reports at once, including those waiting to be sent. `KAJI_CRASH_REPORTS=off` in the app's environment also turns them off, whatever the setting says. The daemon, the `kaji` command, the phone apps and builds made from source send none. The app keeps its crash logs on the computer either way, in `~/Library/Logs/dev.yldm.kaji/crashes`, and removes one after reporting it.
