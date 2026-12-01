#!/bin/sh
# Malwarebytes VPN for Linux installer.
#
# Install or upgrade (latest release):
#   curl -fsSL https://github.com/Malwarebytes/mbvpn-linux/releases/latest/download/install.sh | sudo sh
#
# Pin a version:
#   curl -fsSL <url> | sudo sh -s -- --version 0.2.1
#
# Uninstall. First disconnects and logs out the invoking user (failures only warn),
# then removes the files. Keeps /var/lib/mbvpn and the mbvpn group; add --purge to
# remove them. Other users should run `mbvpn logout` themselves beforehand.
#   curl -fsSL <url> | sudo sh -s -- --uninstall [--purge]
#
# Environment:
#   MBVPN_VERSION  version to install, without the leading "v" (same as --version)
#   MBVPN_USER     user to add to the mbvpn group (default: $SUDO_USER)
#   MBVPN_RELEASES_URL  releases base URL (default: the GitHub releases of this repo; used by tests)

set -eu

REPO="Malwarebytes/mbvpn-linux"
RELEASES_URL="${MBVPN_RELEASES_URL:-https://github.com/${REPO}/releases}"
PROJECT="mbvpn-linux"
GROUP="mbvpn"
SERVICE="mbvpnd.service"

CLIENT_DST="/usr/local/bin/mbvpn"
DAEMON_DST="/usr/libexec/mbvpn/mbvpnd"
UNIT_DST="/usr/lib/systemd/system/${SERVICE}"
STATE_DIR="/var/lib/mbvpn"

TMP_DIR=""

log()  { printf '==> %s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die()  { printf 'error: %s\n' "$*" >&2; exit 1; }

cleanup() {
    if [ -n "${TMP_DIR}" ] && [ -d "${TMP_DIR}" ]; then
        rm -rf "${TMP_DIR}"
    fi
}

have() { command -v "$1" >/dev/null 2>&1; }

# download <url> <output-file>
download() {
    if have curl; then
        curl -fsSL --retry 3 -o "$2" "$1"
    elif have wget; then
        wget -q -O "$2" "$1"
    else
        die "curl or wget is required"
    fi
}

# Print the version of the latest release by following the /releases/latest
# redirect. This avoids the rate-limited GitHub API.
latest_version() {
    if have curl; then
        url=$(curl -fsSL -o /dev/null -w '%{url_effective}' "${RELEASES_URL}/latest")
    elif have wget; then
        url=$(wget -q --max-redirect=5 -S --spider "${RELEASES_URL}/latest" 2>&1 \
            | sed -n 's/^ *[Ll]ocation: *//p' | tail -n 1 | tr -d '\r')
    else
        die "curl or wget is required"
    fi
    tag=${url##*/}
    case "${tag}" in
        v[0-9]*) printf '%s' "${tag#v}" ;;
        *) die "could not determine the latest release (got '${url}')" ;;
    esac
}

detect_arch() {
    case "$(uname -m)" in
        x86_64|amd64)        printf 'amd64' ;;
        aarch64|arm64)       printf 'arm64' ;;
        i386|i486|i586|i686) printf '386' ;;
        *) die "unsupported architecture: $(uname -m)" ;;
    esac
}

sha256_of() {
    if have sha256sum; then
        sha256sum "$1" | cut -d ' ' -f 1
    elif have shasum; then
        shasum -a 256 "$1" | cut -d ' ' -f 1
    else
        die "sha256sum or shasum is required to verify the download"
    fi
}

require_root() {
    [ "$(id -u)" -eq 0 ] || die "this installer must run as root (use: curl ... | sudo sh)"
}

require_systemd() {
    [ -d /run/systemd/system ] || die "systemd is required but does not appear to be running"
    have systemctl || die "systemctl not found"
}

target_user() {
    user="${MBVPN_USER:-${SUDO_USER:-}}"
    if [ -n "${user}" ] && [ "${user}" != "root" ] && id "${user}" >/dev/null 2>&1; then
        printf '%s' "${user}"
    fi
}

ensure_group() {
    if getent group "${GROUP}" >/dev/null 2>&1; then
        return
    fi
    log "Creating system group '${GROUP}'"
    if have groupadd; then
        groupadd --system "${GROUP}"
    elif have addgroup; then
        addgroup -S "${GROUP}"
    else
        die "cannot create group '${GROUP}': groupadd not found"
    fi
}

add_user_to_group() {
    user=$(target_user)
    if [ -z "${user}" ]; then
        warn "no non-root user detected; add yourself manually: sudo usermod -aG ${GROUP} \$USER"
        return
    fi
    if id -nG "${user}" | tr ' ' '\n' | grep -qx "${GROUP}"; then
        return
    fi
    log "Adding '${user}' to group '${GROUP}'"
    if have usermod; then
        usermod -aG "${GROUP}" "${user}"
    elif have adduser; then
        adduser "${user}" "${GROUP}"
    else
        warn "usermod not found; add '${user}' to '${GROUP}' manually"
        return
    fi
    GROUP_CHANGED="${user}"
}

check_wireguard() {
    if [ -d /sys/module/wireguard ] || modprobe -n wireguard >/dev/null 2>&1; then
        return
    fi
    warn "WireGuard kernel support was not found; install it or use kernel 5.6 or later before connecting"
}

# run_client_as <user> <args...>: run the installed mbvpn client as <user>.
# The client acts on the calling user's session, so it must not run as root.
run_client_as() {
    _user=$1
    shift
    _home=$(getent passwd "${_user}" | cut -d: -f6)
    [ -n "${_home}" ] || return 1
    if have timeout; then
        set -- timeout 30 "${CLIENT_DST}" "$@"
    else
        set -- "${CLIENT_DST}" "$@"
    fi
    if have runuser; then
        runuser -u "${_user}" -- env HOME="${_home}" "$@"
    elif have sudo; then
        sudo -n -u "${_user}" env HOME="${_home}" "$@"
    else
        return 1
    fi
}

# Disconnect and log out the invoking user while the daemon is still running.
# Every failure is reported as a warning and the uninstall carries on.
disconnect_and_logout() {
    if [ ! -x "${CLIENT_DST}" ]; then
        warn "${CLIENT_DST} not found; skipping disconnect and logout"
        return
    fi
    user=$(target_user)
    if [ -z "${user}" ]; then
        warn "no non-root user detected; skipping disconnect and logout (run 'mbvpn logout' yourself to free the license seat)"
        return
    fi
    log "Disconnecting and logging out '${user}'"
    run_client_as "${user}" disconnect \
        || warn "could not disconnect '${user}'; continuing"
    run_client_as "${user}" logout \
        || warn "could not log out '${user}'; its license seat may still be in use"
}

install_release() {
    version="${MBVPN_VERSION:-}"
    if [ -z "${version}" ]; then
        log "Looking up the latest release"
        version=$(latest_version)
    fi
    version=${version#v}

    arch=$(detect_arch)
    archive="${PROJECT}_${version}_linux_${arch}.tar.gz"
    base="${RELEASES_URL}/download/v${version}"

    TMP_DIR=$(mktemp -d)

    log "Downloading mbvpn ${version} (linux/${arch})"
    download "${base}/${archive}" "${TMP_DIR}/${archive}" \
        || die "could not download ${base}/${archive}"
    download "${base}/checksums.txt" "${TMP_DIR}/checksums.txt" \
        || die "could not download ${base}/checksums.txt"

    log "Verifying checksum"
    expected=$(awk -v f="${archive}" '$2 == f { print $1 }' "${TMP_DIR}/checksums.txt")
    [ -n "${expected}" ] || die "no checksum listed for ${archive}"
    actual=$(sha256_of "${TMP_DIR}/${archive}")
    [ "${expected}" = "${actual}" ] || die "checksum mismatch for ${archive} (expected ${expected}, got ${actual})"

    mkdir "${TMP_DIR}/extract"
    tar -xzf "${TMP_DIR}/${archive}" -C "${TMP_DIR}/extract"
    for f in mbvpn mbvpnd "${SERVICE}"; do
        [ -f "${TMP_DIR}/extract/${f}" ] || die "archive is missing '${f}'"
    done

    ensure_group

    log "Installing files"
    install -D -m 0755 -o root -g root "${TMP_DIR}/extract/mbvpn"  "${CLIENT_DST}"
    install -D -m 0755 -o root -g root "${TMP_DIR}/extract/mbvpnd" "${DAEMON_DST}"
    install -D -m 0644 -o root -g root "${TMP_DIR}/extract/${SERVICE}" "${UNIT_DST}"

    add_user_to_group
    check_wireguard

    log "Starting ${SERVICE}"
    systemctl daemon-reload
    systemctl enable "${SERVICE}" >/dev/null 2>&1
    systemctl restart "${SERVICE}"

    sleep 1
    if ! systemctl is-active --quiet "${SERVICE}"; then
        warn "${SERVICE} is not running; see: journalctl -u ${SERVICE} -e"
    fi

    printf '\nmbvpn %s installed.\n\n' "${version}"
    if [ -n "${GROUP_CHANGED}" ]; then
        printf 'Added %s to the "%s" group. Log out and back in (or run "newgrp %s")\n' \
            "${GROUP_CHANGED}" "${GROUP}" "${GROUP}"
        printf 'so the change takes effect, then run:\n\n'
    else
        printf 'Next, run:\n\n'
    fi
    printf '  mbvpn login --code MB-XXXXXX\n\n'
}

uninstall() {
    disconnect_and_logout

    log "Stopping ${SERVICE}"
    if have systemctl && [ -d /run/systemd/system ]; then
        systemctl disable --now "${SERVICE}" >/dev/null 2>&1 || true
    fi

    log "Removing files"
    rm -f "${CLIENT_DST}" "${DAEMON_DST}" "${UNIT_DST}"
    rmdir "$(dirname "${DAEMON_DST}")" 2>/dev/null || true
    if have systemctl && [ -d /run/systemd/system ]; then
        systemctl daemon-reload || true
    fi

    if [ "${PURGE}" -eq 1 ]; then
        log "Removing ${STATE_DIR} and group '${GROUP}'"
        rm -rf "${STATE_DIR}"
        if getent group "${GROUP}" >/dev/null 2>&1; then
            if have groupdel; then
                groupdel "${GROUP}" || warn "could not remove group '${GROUP}'"
            elif have delgroup; then
                delgroup "${GROUP}" || warn "could not remove group '${GROUP}'"
            fi
        fi
    else
        printf '\nKept %s and the "%s" group. Re-run with --purge to remove them.\n' "${STATE_DIR}" "${GROUP}"
    fi
    printf '\nmbvpn uninstalled.\n'
}

usage() {
    cat <<EOF
Usage: install.sh [--version X.Y.Z] [--uninstall [--purge]] [--help]

  --version X.Y.Z   install a specific release instead of the latest
  --uninstall       disconnect and log out the invoking user, stop the service and remove the installed files
  --purge           with --uninstall, also remove ${STATE_DIR} and the ${GROUP} group
  --help            show this help
EOF
}

main() {
    ACTION="install"
    PURGE=0
    GROUP_CHANGED=""

    while [ $# -gt 0 ]; do
        case "$1" in
            --version)
                [ $# -ge 2 ] || die "--version requires a value"
                MBVPN_VERSION="$2"
                shift 2
                ;;
            --version=*)
                MBVPN_VERSION="${1#--version=}"
                shift
                ;;
            --uninstall) ACTION="uninstall"; shift ;;
            --purge)     PURGE=1; shift ;;
            -h|--help)   usage; exit 0 ;;
            *) usage >&2; die "unknown option: $1" ;;
        esac
    done

    [ "$(uname -s)" = "Linux" ] || die "mbvpn only supports Linux"
    require_root

    trap cleanup EXIT INT TERM

    case "${ACTION}" in
        install)
            require_systemd
            install_release
            ;;
        uninstall)
            uninstall
            ;;
    esac
}

# Run only after the whole script has been read, so a truncated download
# cannot execute a partial script.
main "$@"
