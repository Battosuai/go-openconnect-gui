#!/bin/sh
# go-openconnect-gui installer for Linux (x86_64).
#
#   curl -fsSL https://raw.githubusercontent.com/Battosuai/go-openconnect-gui/main/install.sh | sh
#
# What it does:
#   1. installs openconnect if it is missing (pacman, apt, dnf or zypper)
#   2. downloads the latest release and installs the app (/usr/local/bin +
#      app-menu entry) and the root-owned helper
#      /usr/local/libexec/openconnect-gui-helper
#   3. asks whether to add the sudo rule that lets the app run that helper
#      (and nothing else) without a password prompt
#
# Run it again to update. Remove everything with:
#   curl -fsSL https://raw.githubusercontent.com/Battosuai/go-openconnect-gui/main/install.sh | sh -s -- --uninstall

set -eu

REPO="Battosuai/go-openconnect-gui"
APP="go-openconnect-gui"
BIN_DIR="/usr/local/bin"
HELPER_DIR="/usr/local/libexec"
HELPER="$HELPER_DIR/openconnect-gui-helper"
SUDOERS_FILE="/etc/sudoers.d/openconnect-gui"
DESKTOP_FILE="/usr/share/applications/$APP.desktop"
ICON_FILE="/usr/share/icons/hicolor/scalable/apps/$APP.svg"
RELEASE_BASE="${RELEASE_BASE:-https://github.com/$REPO/releases/latest/download}"

say()  { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33mwarning:\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

# `curl | sh` uses stdin for the script itself, so questions go to the terminal.
ask_yes() {
    if (: < /dev/tty > /dev/tty) 2>/dev/null; then
        printf '%s [Y/n] ' "$1" > /dev/tty
        read -r reply < /dev/tty || reply=n
        case "$reply" in [nN]*) return 1 ;; *) return 0 ;; esac
    fi
    return 1   # no terminal: don't change system settings unasked
}

detect_platform() {
    os=$(uname -s)
    arch=$(uname -m)
    case "$os/$arch" in
        Linux/x86_64) ASSET="$APP-linux-amd64.tar.gz"; group=root ;;
        *)            die "no prebuilt download for $os/$arch — build from source: https://github.com/$REPO#from-source" ;;
    esac
}

have_openconnect() {
    # Same places the helper looks (internal/helper).
    for p in /usr/bin/openconnect /usr/sbin/openconnect \
             /usr/local/bin/openconnect /usr/local/sbin/openconnect; do
        [ -x "$p" ] && { say "openconnect found: $p"; return 0; }
    done
    return 1
}

install_openconnect() {
    have_openconnect && return
    say "openconnect is not installed — installing it"
    if command -v pacman  >/dev/null 2>&1; then sudo pacman -S --needed --noconfirm openconnect
    elif command -v apt-get >/dev/null 2>&1; then sudo apt-get update && sudo apt-get install -y openconnect
    elif command -v dnf     >/dev/null 2>&1; then sudo dnf install -y openconnect
    elif command -v zypper  >/dev/null 2>&1; then sudo zypper --non-interactive install openconnect
    else die "install openconnect with your package manager, then run this again"
    fi
    have_openconnect || die "openconnect was installed but not found in a standard location"
}

install_app() {
    tmp=$(mktemp -d)
    trap 'rm -rf "$tmp"' EXIT
    say "downloading $ASSET (latest release)"
    # Download to a file first: in `curl | tar` a failed download can still
    # leave tar exiting 0 on empty input.
    curl -fsSL -o "$tmp/$ASSET" "$RELEASE_BASE/$ASSET" || die "download failed: $RELEASE_BASE/$ASSET"
    tar xzf "$tmp/$ASSET" -C "$tmp" || die "could not unpack $ASSET"
    [ -f "$tmp/openconnect-gui-helper" ] || die "$ASSET does not contain openconnect-gui-helper"

    # The helper runs as root via sudo: it and every directory above it must
    # be root-owned and not writable by anyone else.
    say "installing $HELPER (root-owned)"
    sudo install -d -o root -g "$group" -m 755 "$HELPER_DIR"
    sudo chown root:"$group" "$HELPER_DIR"
    sudo chmod 755 "$HELPER_DIR"
    sudo install -o root -g "$group" -m 755 "$tmp/openconnect-gui-helper" "$HELPER"

    [ -f "$tmp/$APP" ] || die "$ASSET does not contain $APP"
    say "installing $BIN_DIR/$APP"
    sudo mkdir -p "$BIN_DIR"
    sudo install -m 755 "$tmp/$APP" "$BIN_DIR/$APP"
    sudo mkdir -p "$(dirname "$DESKTOP_FILE")" "$(dirname "$ICON_FILE")"
    sudo install -m 644 "$tmp/$APP.desktop" "$DESKTOP_FILE"
    sudo install -m 644 "$tmp/$APP.svg" "$ICON_FILE"
    command -v kbuildsycoca6 >/dev/null 2>&1 && kbuildsycoca6 >/dev/null 2>&1 || true
    command -v update-desktop-database >/dev/null 2>&1 \
        && sudo update-desktop-database -q "$(dirname "$DESKTOP_FILE")" 2>/dev/null || true
}

setup_sudoers() {
    user=$(id -un)
    line="$user ALL=(root) NOPASSWD: $HELPER"
    # -k: ignore sudo's cached password from the steps above, so this only
    # succeeds when the NOPASSWD rule itself is in place.
    if sudo -k -n "$HELPER" --version >/dev/null 2>&1; then
        say "sudo rule already in place"
        return
    fi
    echo
    echo "The app starts the VPN through $HELPER, which only accepts"
    echo "connect and disconnect with checked arguments. To run it without a"
    echo "password prompt, this line goes into $SUDOERS_FILE:"
    echo
    echo "    $line"
    echo
    if [ -e "$SUDOERS_FILE" ]; then
        echo "That file exists and will be replaced."
        echo
    fi
    if ! ask_yes "Add it now?"; then
        warn "skipped — the app will show a Setup card with the same command"
        return
    fi
    rule=$(mktemp)
    printf '%s\n' "$line" > "$rule"
    # Validate before installing: a broken sudoers file can lock you out of sudo.
    sudo visudo -cf "$rule" >/dev/null || { rm -f "$rule"; die "sudo rule failed validation; nothing was changed"; }
    sudo mkdir -p "$(dirname "$SUDOERS_FILE")"
    sudo install -m 440 -o root -g "$group" "$rule" "$SUDOERS_FILE"
    rm -f "$rule"
    say "sudo rule added"
}

uninstall() {
    say "removing $APP"
    sudo rm -f "$BIN_DIR/$APP" "$HELPER" "$DESKTOP_FILE" "$ICON_FILE" "$SUDOERS_FILE"
    say "done. Your settings and saved passwords are left in place; click"
    say "'Forget password' in the app first if you want a password removed."
}

main() {
    [ "$(id -u)" -ne 0 ] || die "run this as your normal user, not root (it uses sudo when needed)"
    command -v curl >/dev/null 2>&1 || die "curl is required"
    command -v sudo >/dev/null 2>&1 || die "sudo is required"

    if [ "${1:-}" = "--uninstall" ]; then
        uninstall
        return
    fi

    detect_platform
    install_openconnect
    install_app
    setup_sudoers

    echo
    say "installed! Open 'OpenConnect GUI' from your app menu or run: $APP"
    say "to check everything is set up, run: $APP --check"
}

main "$@"
