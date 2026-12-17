# go-openconnect-gui

A small desktop app for connecting to a **Cisco AnyConnect VPN** with
[`openconnect`](https://www.infradead.org/openconnect/) on **Linux**,
without using a terminal.

- Type your server, username and password once. The password is saved in the
  system keyring (Secret Service: GNOME Keyring or KWallet).
- After that, connecting is one click, or zero clicks with *Auto-connect*.
- Several VPNs (profiles), split tunneling, and a live log.

It is a Go rewrite of
[rust-openconnect-gui](https://github.com/Coder-Mehedi/rust-openconnect-gui)
with a tighter security model. See [What changed](#what-changed-from-rust-openconnect-gui).

---

## Install

### Quick install (Linux x86_64)

```sh
curl -fsSL https://raw.githubusercontent.com/Battosuai/go-openconnect-gui/main/install.sh | sh
```

The [install script](install.sh):

1. installs `openconnect` if it's missing (pacman, apt, dnf or zypper),
2. installs the app into your app menu and the small root-owned helper `/usr/local/libexec/openconnect-gui-helper`,
3. asks before adding the [sudo rule](#let-the-app-start-the-vpn).

Run the same line again to **update**. To remove everything, add
`-s -- --uninstall` after `sh`.

> Saving your password needs a keyring service. GNOME and KDE have
> one; on a minimal desktop, install `gnome-keyring`.

### Arch Linux

```sh
cd aur && makepkg -si
```

The package puts the helper at `/usr/lib/go-openconnect-gui/openconnect-gui-helper`.
The app shows the matching sudo rule in its **Setup** card.

### From source

Needs Go, a C compiler and the OpenGL/X11/Wayland headers
(Debian/Ubuntu: `sudo apt install gcc pkg-config libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev`).

```sh
git clone https://github.com/Battosuai/go-openconnect-gui
cd go-openconnect-gui
go build -o dist/ ./cmd/...
sudo install -m 755 dist/go-openconnect-gui /usr/local/bin/
sudo install -d -o root -m 755 /usr/local/libexec
sudo install -o root -m 755 dist/openconnect-gui-helper /usr/local/libexec/
```

### Let the app start the VPN

Starting a VPN needs root. The app runs as your normal user and asks sudo to
run **only the helper**. The helper accepts just `connect` and `disconnect`,
checks every argument, and builds the openconnect command itself. Add the rule
once (the quick install offers to do it):

```sh
echo "$USER ALL=(root) NOPASSWD: /usr/local/libexec/openconnect-gui-helper" \
  | sudo tee /etc/sudoers.d/openconnect-gui.new >/dev/null \
  && sudo chmod 440 /etc/sudoers.d/openconnect-gui.new \
  && sudo visudo -cf /etc/sudoers.d/openconnect-gui.new \
  && sudo mv /etc/sudoers.d/openconnect-gui.new /etc/sudoers.d/openconnect-gui
```

`visudo` should print **`parsed OK`**; the rule is only moved into place
after it passes, so a typo can't break sudo. Until the rule works, the app
shows a **Setup** card with this command and a copy button.

## Connect

1. Open **OpenConnect GUI** from your app menu (or run `go-openconnect-gui`).
2. Fill in **Server**, **Username** and **Password**. Tick **Save password in
   keyring** and, if you like, **Connect automatically at launch**.
3. Click **Connect**.

**First connection:** if the server's certificate isn't trusted by your system,
the app shows its fingerprint and asks. Only click **Trust and pin** if it
matches what your VPN administrator gave you. After that the fingerprint is
pinned, and you won't be asked again. If the server later presents a
**different** certificate, the app warns you and shows the old and new
fingerprints before you decide.

If your VPN asks a second question (such as a 2FA code), type it in the
**Answer** box below the Connect button.

Closing the window doesn't disconnect. Reopen the app and it reattaches to
the running VPN.

### Profiles

Use **+ New** next to the profile picker to add another VPN. Each profile has
its own server, username, saved password, pinned certificate and split-tunnel
list. Every change is saved as you type. You can't edit or switch profiles
while connected.

### Split tunnel

Tick **Split tunnel** and list what should use the VPN: IP addresses,
networks (`10.0.0.0/8`), hostnames or URLs. Everything else, including DNS,
uses your normal connection.

- Hostnames are looked up with your normal DNS when you click Connect. If an
  address changes, reconnect.
- Needs `vpnc-script` (Arch: `vpnc`; Debian/Ubuntu: `vpnc-scripts`).

## Troubleshooting

Run `go-openconnect-gui --check` or press **Preflight** in the app. It checks
that the helper is installed and root-owned, the sudo rule, the keyring, your
profile, split-tunnel entries and the config folder.

Files:

- Settings: `~/.config/go-openconnect-gui/config.toml`
- openconnect log: `~/.local/state/go-openconnect-gui/openconnect.log`

The **Copy** button above the log in the app copies it to the clipboard.

The log is rotated to `openconnect.log.1` once it passes 5 MiB.

## What changed from rust-openconnect-gui

- **sudo only runs a checked helper.** The old rule allowed
  `openconnect *` as root, and since openconnect's `--script` runs any command,
  that was equivalent to full root.
- **No silent certificate trust.** Unknown and changed certificates are
  shown to you before anything is pinned.
- **Only its own VPN.** The app tracks the openconnect it started by PID. It
  no longer adopts or kills other openconnect processes.
- **Edits are saved immediately**, not only when you connect.
- **New profiles start with an empty split-tunnel list.**
- **The log is rotated, not deleted.**

## Development

```sh
go vet ./... && go test ./...
go run ./cmd/go-openconnect-gui          # the app
go run ./cmd/go-openconnect-gui --check  # preflight in the terminal
```

The UI runs without the helper, but **Connect** needs the helper installed
and the sudo rule in place (see [From source](#from-source) and
[Let the app start the VPN](#let-the-app-start-the-vpn)). `go run` picks up UI
changes. After changing `internal/helper` or `cmd/openconnect-gui-helper`,
rebuild and reinstall the helper:

```sh
go build -o dist/ ./cmd/... && sudo install -o root -m 755 dist/openconnect-gui-helper /usr/local/libexec/
```

`internal/helper` is the root trust boundary: its tests try option
injection, shell metacharacters and malformed networks. Run them after any
change there.

## License

MIT
