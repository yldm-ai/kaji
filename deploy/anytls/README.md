# Joining a computer through an AnyTLS server

This adds a computer, such as a server at home behind a router, to the connected hosts of Kaji through an AnyTLS server on that computer itself. It is for control computers that reach it neither over SSH nor over Tailscale. If they do, `kaji-cli host add --ssh <user>@<computer> --bootstrap --service` is enough and nothing here is needed.

```
control computer ──AnyTLS, one open port──▶ sing-box ──▶ Kaji daemon, <LAN address>:6767
```

Three things guard the way: the certificate's fingerprint in the link, the AnyTLS password, and Kaji's own pairing. sing-box passes connections to the daemon's address and port only. [The decision note](../../.agents/notes/implemented/feature/2026-12-27-a-computer-joins-through-its-own-anytls-server.md) says why.

`192.168.1.10` and `home.example.com:8443` stand for the LAN address of the computer and the address at which the control computer reaches it. This repository is public: keep the real ones, and everything `render.sh` writes, out of it.

## Before you start

- Decide where the daemon runs. Agents run commands of their own, and a Proxmox host holds the disks of all its guests, so a Debian VM on it is the safer place. "The computer" below then means that VM. The steps are the same on the host itself.
- Create a normal user for Kaji there, not root and without `sudo`.
- Give the computer a fixed LAN address. Forward one TCP port to it if the control computer is outside the LAN.
- Port 8443 must be free. The Proxmox web interface uses 8006.

## Join

1. **On the computer, as the Kaji user**, install Kaji and run it on the LAN address:

   ```sh
   curl -fsSL https://github.com/yldm-ai/kaji/releases/latest/download/install.sh | KAJI_INSTALL=cli sh
   kaji-cli daemon service install --listen 192.168.1.10:6767
   ```

   As root, `loginctl enable-linger <kaji user>` keeps it running after a logout.

2. **On a trusted computer with this repository**, write the configuration. It needs `openssl` and `jq`:

   ```sh
   deploy/anytls/render.sh --server home.example.com:8443 --daemon 192.168.1.10:6767 --out ~/kaji-join
   ```

   Add `--listen-port` if the router forwards another port than the one sing-box listens on. Copy `config.json`, `cert.pem` and `key.pem` to the computer with `scp`. `link.txt` holds the AnyTLS password and is needed in steps 4 and 5.

3. **On the computer, as root**, install sing-box 1.14.11, the version this was tested with, from its [release page](https://github.com/SagerNet/sing-box/releases/tag/v1.14.11). Its package brings a sample `config.json`, a Shadowsocks server whose password everybody can read, so replace that file before the service starts for the first time:

   ```sh
   echo "804509e76b4c4b5fe75cf17c016a2f9849233f0482811e86a99097be678653e6  sing-box_1.14.11_linux_amd64.deb" | sha256sum -c &&
     dpkg -i sing-box_1.14.11_linux_amd64.deb
   install -m 600 config.json cert.pem key.pem /etc/sing-box/
   sing-box check -C /etc/sing-box && systemctl enable --now sing-box
   ```

   The service reads every `.json` file in `/etc/sing-box`, so no other may be there. Allow TCP 8443 in the Proxmox firewall if it is on. Port 6767 needs no rule from outside.

4. **On the control computer**, run the smoke test below up to step 2 of it.

5. **On the computer, as the Kaji user**, make a pairing link, which works once and gives full control of the computer (`--preset operator` gives less). Paste the line of `link.txt` when the command waits for it:

   ```sh
   kaji-cli daemon pair --anytls -
   ```

6. **On the control computer**, add the computer under a name of your choice, here `home`. `read` keeps the link out of the shell history:

   ```sh
   read -rs link && kaji-cli host add "$link" --label home; unset link
   ```

7. Delete the `kaji-join` folder and the copies, or keep `link.txt` in a password manager.

Only the computer on which you add it lists it. Kaji does not share AnyTLS addresses with the rest of the fleet, because they hold a password. Repeat steps 5 and 6 for each other computer that needs it.

## Smoke test

Run it from a network that takes the same way as the control computer, not on the computer that joins.

| # | Do | Expect |
| --- | --- | --- |
| 1 | `systemctl is-active sing-box` and `kaji-cli daemon status` on the computer | `active`, and an endpoint on the LAN address, not `127.0.0.1` |
| 2 | `deploy/anytls/smoke.sh < link.txt` | Six lines with `ok` and exit status 0 |
| 3 | After joining: `kaji-cli host probe` | `home` is `online` with a latency |
| 4 | `kaji-cli cluster load` | `home` shows its cores, memory and load |
| 5 | `kaji-cli --on home run --provider <one signed in there> "Print the host name"` | The answer names the computer |
| 6 | Restart the computer, wait, then `kaji-cli host probe` | `online` again without pairing |

`smoke.sh` checks that the daemon asks strangers to pair, that a wrong password and another certificate are refused, and that SSH, the Proxmox web interface and the loopback interface of the computer are closed. It changes nothing. Stop at the first failure: if it says that the daemon let it in, run `systemctl stop sing-box` before you look for the cause.

## Back out

`kaji-cli host rm <id>` on the control computer, then `systemctl disable --now sing-box` on the computer. `kaji-cli daemon devices` there lists the pairing to revoke. If the link leaked, run `render.sh` into a new folder and repeat from step 2: the old password and certificate then lead nowhere.
