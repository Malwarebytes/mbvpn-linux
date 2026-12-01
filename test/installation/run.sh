#!/bin/sh
# Tests install.sh inside a systemd container, using the archives that
# `task release-snapshot` puts in dist/ and the installer it stamps with the
# snapshot version in build/install.sh. Run it with: task test-installation
set -eu

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
IMAGE=mbvpn-install-test
CT=mbvpn-install-test
FAILS=0

# Find the snapshot version from the archive names in dist/.
archive=$(ls "${ROOT}"/dist/mbvpn-linux_*_linux_*.tar.gz | head -n 1)
VERSION=$(basename "${archive}" | sed 's/^mbvpn-linux_//; s/_linux_.*//')
URL=file:///releases

cleanup() { docker rm -f "${CT}" >/dev/null 2>&1 || true; }
trap cleanup EXIT

# Run a command in the container as root.
c() { docker exec "${CT}" "$@"; }

# Run install.sh as the unprivileged user "tester", through sudo.
installer() { docker exec -u tester "${CT}" sudo MBVPN_RELEASES_URL="${URL}" sh /install.sh "$@"; }

# check "description" command...: print PASS or FAIL and count failures.
check() {
    desc=$1
    shift
    if "$@" >/dev/null 2>&1; then
        printf 'PASS  %s\n' "${desc}"
    else
        printf 'FAIL  %s\n' "${desc}"
        FAILS=$((FAILS + 1))
    fi
}

step() { printf '\n== %s\n' "$*"; }

installed()    { c sh -c 'test -x /usr/local/bin/mbvpn && test -x /usr/libexec/mbvpn/mbvpnd && test -f /usr/lib/systemd/system/mbvpnd.service'; }
not_installed() { c sh -c '! test -e /usr/local/bin/mbvpn && ! test -e /usr/libexec/mbvpn && ! test -e /usr/lib/systemd/system/mbvpnd.service'; }
service_active() { c systemctl is-active --quiet mbvpnd.service; }
service_enabled() { c systemctl is-enabled --quiet mbvpnd.service; }
user_in_group() { c sh -c 'id -nG tester | tr " " "\n" | grep -qx mbvpn'; }
group_exists() { c getent group mbvpn; }
state_dir_exists() { c test -d /var/lib/mbvpn; }
version_matches() { c sh -c "mbvpn version | grep -qF '${VERSION}'"; }

step "Starting systemd container"
docker build -q -t "${IMAGE}" "${ROOT}/test/installation" >/dev/null
cleanup
docker run -d --name "${CT}" --privileged --cgroupns=host \
    -v /sys/fs/cgroup:/sys/fs/cgroup:rw \
    -v "${ROOT}/build/install.sh:/install.sh:ro" \
    -v "${ROOT}/install.sh:/install-unstamped.sh:ro" \
    -v "${ROOT}/dist:/releases/download/v${VERSION}:ro" \
    "${IMAGE}" >/dev/null
for _ in $(seq 30); do
    c systemctl is-system-running 2>/dev/null | grep -qE 'running|degraded' && break
    sleep 1
done

step "Install with an installer that has no release version"
rc=0
out=$(c sh /install-unstamped.sh 2>&1) || rc=$?
check "installer exits with an error" test "${rc}" -ne 0
check "error reports the missing release version" sh -c 'echo "$1" | grep -q "no release version"' _ "${out}"
check "nothing is installed" not_installed

step "Install ${VERSION}"
installer
check "files are installed" installed
check "group mbvpn exists" group_exists
check "tester is in group mbvpn" user_in_group
check "service is enabled" service_enabled
check "service is running" service_active
check "mbvpn version prints ${VERSION}" version_matches

step "Install again (upgrade)"
installer
check "service is still running" service_active

step "Install with a wrong checksum"
# Keep the real file names in checksums.txt but replace every digest with zeros.
c sh -c "mkdir -p /tmp/bad/download/v${VERSION} \
    && ln -sf /releases/download/v${VERSION}/*.tar.gz /tmp/bad/download/v${VERSION}/ \
    && sed 's/^[0-9a-f]*/0000000000000000000000000000000000000000000000000000000000000000/' \
        /releases/download/v${VERSION}/checksums.txt > /tmp/bad/download/v${VERSION}/checksums.txt"
rc=0
out=$(c env MBVPN_RELEASES_URL=file:///tmp/bad sh /install.sh 2>&1) || rc=$?
check "installer exits with an error" test "${rc}" -ne 0
check "error reports a checksum mismatch" sh -c 'echo "$1" | grep -q "checksum mismatch"' _ "${out}"

step "Uninstall"
installer --uninstall
check "files are removed" not_installed
check "service is stopped" sh -c "! docker exec ${CT} systemctl is-active --quiet mbvpnd.service"
check "state dir is kept" state_dir_exists
check "group is kept" group_exists

step "Install and uninstall with --purge"
installer
installer --uninstall --purge
check "files are removed" not_installed
check "state dir is removed" sh -c "! docker exec ${CT} test -d /var/lib/mbvpn"
check "group is removed" sh -c "! docker exec ${CT} getent group mbvpn"

printf '\n'
if [ "${FAILS}" -ne 0 ]; then
    printf '%s check(s) failed\n' "${FAILS}"
    exit 1
fi
printf 'All checks passed\n'
