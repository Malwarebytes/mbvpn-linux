# Malwarebytes VPN for Linux

[![Version](https://img.shields.io/github/v/release/malwarebytes/mbvpn-linux?style=flat-square)](https://github.com/malwarebytes/mbvpn-linux/releases)
[![Go Report Card](https://goreportcard.com/badge/github.com/malwarebytes/mbvpn-linux)](https://goreportcard.com/report/github.com/malwarebytes/mbvpn-linux)
[![License](https://img.shields.io/github/license/malwarebytes/mbvpn-linux?style=flat-square)](LICENSE)

## IMPORTANT

The client is in experimental mode, so it is important to know which parts of the Linux system are affected:

- The root-owned daemon stores per-user credentials, keys, and connection state
  under `/var/lib/mbvpn`.
- The daemon socket is `/run/mbvpn/mbvpnd.sock` and is accessible only to members
  of the `mbvpn` Unix group.
- `logout` removes the calling user's daemon-owned session state.

## Installation

### systemd Linux

Requires systemd and WireGuard kernel support (Linux 5.6 or later, or the
`wireguard` module). Run the installer as root:

```bash
curl -fsSL https://github.com/Malwarebytes/mbvpn-linux/releases/latest/download/install.sh | sudo sh
```

The installer downloads the release it belongs to (here, the latest one) for
your architecture, verifies its SHA-256 checksum, and then:

- installs `mbvpn` to `/usr/local/bin` and the daemon `mbvpnd` to the root-owned
  `/usr/libexec/mbvpn/mbvpnd`;
- installs and starts the `mbvpnd.service` systemd unit;
- creates the `mbvpn` group and adds the user who ran `sudo` to it.

Log out and back in so the new group membership applies, then continue with
[Usage](#usage). To read the script before running it, download it first with
`curl -fsSLO <url>` and run `sudo sh install.sh`.

To upgrade, run the same command again. To install a specific version, use the
`install.sh` attached to that release. This installation method is supported
starting with version 0.3.0.

```bash
curl -fsSL https://github.com/Malwarebytes/mbvpn-linux/releases/download/v0.3.0/install.sh | sudo sh
```

To uninstall:

```bash
# Disconnects and logs out the invoking user first (failures only warn).
# Keeps /var/lib/mbvpn and the mbvpn group; add --purge to remove them.
# Other users should run `mbvpn logout` themselves beforehand.
curl -fsSL https://github.com/Malwarebytes/mbvpn-linux/releases/latest/download/install.sh | sudo sh -s -- --uninstall
```

Do not grant file capabilities to `mbvpn`; the daemon holds the narrowly scoped
network privilege.

## Usage

> You can access help information using `mbvpn --help` or `mbvpn <command> --help` if you want to read details about specific commands.

First, authenticate yourself using the `login` command with MB-code:

`mbvpn login --code MB-XXXXXX`

### Managing Servers

View available servers and locations:

- List all countries: `mbvpn countries`
- List cities within countries: `mbvpn cities`
- List all servers: `mbvpn servers`

### Connection Management

Connect to a server:
`mbvpn connect <server>` 

Only one mbvpn connection can be active on the machine at a time. Disconnect it
before connecting to another server; if another user owns it, ask them to disconnect.

Disconnect from VPN:
`mbvpn disconnect` 

Check connection status:
`mbvpn status`

Status shows the calling user's local login session and checks recorded VPN
interfaces before reporting them as up. It also reports kernel WireGuard
interfaces that have no connection record but whose public key matches the
calling user's key; these are left untouched. For an active interface it also
reports whether the network check detects VPN traffic, along with the observed
IP and location. If the check fails, connectivity is unknown; an interface being
up alone does not guarantee that traffic is protected. The network check
describes the observed request and does not prove which interface carried it.

End your session and free up the license seat:
`mbvpn logout`

## Troubleshooting

### Login, logout and license issues

The `mbvpn logout` command attempts to deactivate your device and removes local
session data. If backend deactivation cannot be confirmed, the CLI warns that the
license seat may remain in use. Check the device in your Malwarebytes account or
contact support; daemon logs are available with `journalctl -u mbvpnd.service`.

Session data is owned by the daemon under `/var/lib/mbvpn/users/<uid>/`, not in
the user's home directory. Use `mbvpn logout` rather than deleting it manually.

### Daemon unavailable

Check `systemctl status mbvpnd.service` and the daemon logs. If access is denied,
check that your user belongs to the `mbvpn` group and log out and back in after
being added to it.

### Cannot disconnect, lost internet access

Use `mbvpn disconnect` without specifying a server. It disconnects only the
calling user's recorded mbvpn connection and never enumerates unrelated
WireGuard interfaces.

---

For development and testing instructions, see the [contributor guide](https://github.com/Malwarebytes/mbvpn-linux/blob/trunk/CONTRIBUTING.md).

This repository is provided as-is and isn't bound to Malwarebytes' SLA.
