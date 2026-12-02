#!/bin/bash
# Boots systemd as PID 1 so mbvpnd can run as a real systemd service.
#
# Without arguments (docker compose up) it only boots systemd.
# With a command (docker compose run --rm mbvpn bash) systemd also runs that
# command as user "dev" on the container's terminal, with the container's
# environment and working directory, and the container stops when it exits.
set -euo pipefail

UNIT=/etc/systemd/system/dev-command.service
WANTS=/etc/systemd/system/multi-user.target.wants/dev-command.service
RUN_SCRIPT=/etc/dev-command/run

rm -f "${UNIT}" "${WANTS}" "${RUN_SCRIPT}"

if [ $# -eq 0 ]; then
    exec /sbin/init
fi

if [ ! -t 0 ] || [ ! -t 1 ]; then
    echo "entrypoint: running a command needs a terminal (do not pass -T)" >&2
    exit 2
fi

# systemd services do not inherit the container's environment, so save it
# (PATH, GOFLAGS, variables from .env, ...) along with the working directory
# and the command. HOME, USER and friends come from the "dev" account instead.
mkdir -p "$(dirname "${RUN_SCRIPT}")"
{
    while IFS= read -r name; do
        case ${name} in
            HOME | USER | LOGNAME | SHELL | PWD | OLDPWD | SHLVL | _ | container) continue ;;
        esac
        printf 'export %s=%q\n' "${name}" "${!name}"
    done < <(compgen -e)
    printf 'cd %q\n' "${PWD}"
    printf 'exec'
    printf ' %q' "$@"
    printf '\n'
} >"${RUN_SCRIPT}"
chown dev:dev "${RUN_SCRIPT}"
chmod 0600 "${RUN_SCRIPT}"

cat >"${UNIT}" <<'EOF'
[Unit]
Description=Command passed to docker compose run

[Service]
# Start after the boot jobs, so their output does not mix with the command's.
Type=idle
User=dev
ExecStart=/bin/bash /etc/dev-command/run
# Stop the container with the command's exit code ("+" runs this as root).
ExecStopPost=+/bin/sh -c 'case "$${EXIT_STATUS:-1}" in *[!0-9]*) s=1 ;; *) s=$${EXIT_STATUS:-1} ;; esac; exec systemctl exit "$$s"'
StandardInput=tty
StandardOutput=tty
StandardError=tty
TTYPath=/dev/console
TTYReset=no
TTYVHangup=no
EOF
ln -s "${UNIT}" "${WANTS}"

exec /sbin/init
