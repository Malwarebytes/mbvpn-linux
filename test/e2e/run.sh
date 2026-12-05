#!/bin/bash
# Runs only in the disposable E2E container, not on the host.
set -euo pipefail

: "${MBVPN_HOLOCRON_URL:?MBVPN_HOLOCRON_URL is required}"
: "${MBVPN_TEST_LICENSE_KEY:?MBVPN_TEST_LICENSE_KEY is required}"
# Never reuse a host socket or write build products to the mounted repository.
unset MBVPN_SOCKET
mkdir -p /tmp/mbvpn-e2e
export GOCACHE=/tmp/mbvpn-e2e/root-cache
go build -o /tmp/mbvpn-e2e/mbvpn ./cmd/mbvpn
go build -o /tmp/mbvpn-e2e/mbvpnd ./cmd/mbvpnd

# The real daemon runs as root; the test and CLI run as the normal dev user.
# It must receive the backend URL itself, not just the CLI's environment.
env -u MBVPN_TEST_LICENSE_KEY -u MBVPN_TEST_SERVER /tmp/mbvpn-e2e/mbvpnd >/tmp/mbvpn-e2e/daemon.log 2>&1 &
daemon_pid=$!
cleanup() {
    status=$?
    kill "${daemon_pid}" 2>/dev/null || true
    wait "${daemon_pid}" 2>/dev/null || true
    if [ "${status}" -ne 0 ]; then
        echo "E2E daemon diagnostics:" >&2
        grep -E 'msg="(VPN network check (unavailable|discarded after connection changed)|Backend device deactivation failed; the license seat may remain in use)"' /tmp/mbvpn-e2e/daemon.log >&2 || true
    fi
}
trap cleanup EXIT

for _ in $(seq 50); do
    [ -S /run/mbvpn/mbvpnd.sock ] && break
    if ! kill -0 "${daemon_pid}" 2>/dev/null; then
        echo "E2E daemon failed to start" >&2
        exit 1
    fi
    sleep 0.1
done
if [ ! -S /run/mbvpn/mbvpnd.sock ]; then
    echo "E2E daemon socket did not appear" >&2
    exit 1
fi

runuser -u dev -- env HOME=/home/dev USER=dev GOCACHE=/home/dev/.cache/go-build MBVPN_E2E_CONTAINER=1 MBVPN_TEST_BINARY=/tmp/mbvpn-e2e/mbvpn \
    go test -count=1 -timeout=5m -tags=e2e -v ./test/e2e/...
