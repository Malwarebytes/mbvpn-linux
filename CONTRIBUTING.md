# Contributing

## Prerequisites

- Go 1.27 or later (see `go.mod`).
- [Task](https://taskfile.dev/) to run the commands below.
- Docker and Docker Compose for the development container and container tests.
- GoReleaser v2 for snapshot releases and installation tests.

Run the commands below from the repository root. Task loads an optional `.env`
file; it is ignored by version control. If `MBVPN_HOLOCRON_URL` is set, the
build tasks bake that backend URL into the binaries.

## Build and develop

```bash
task build-debug    # Build mbvpn and mbvpnd with debug symbols
task build-release  # Build optimized binaries
task shell          # Open a Linux development shell in Docker
```

The Docker development shell uses a privileged container with access to
`/dev/net/tun` and the host cgroup tree. On Linux, `task install:debug` or
`task install:release` builds and installs the binaries and daemon locally;
these tasks use `sudo` and modify the host's system configuration.

## Checks and tests

```bash
task go-check          # Check formatting, vet, go fix, and module tidiness
task go-fix            # Apply go fix and formatting
task test-unit         # Run tests with normal and debug build tags
task test-integration  # Build release binaries and run integration tests
task test              # Run unit and integration tests
task hooks:install     # Install the repository's pre-commit hook
```

The pre-commit hook runs `task go-check` when staged Go or module files change.

### Live end-to-end tests

`task test-e2e` runs live tests in an isolated Docker container with
`NET_ADMIN` and `/dev/net/tun` access. Set `MBVPN_HOLOCRON_URL` to an explicit
HTTP(S) backend URL and `MBVPN_TEST_LICENSE_KEY` to a test license before
running it. `MBVPN_TEST_SERVER` is an optional server selector. The tests
activate a license seat and attempt to release it on cleanup; if cleanup fails,
manually deactivate the test device. Do not commit credentials.

### Release and installation tests

```bash
task release-snapshot   # Build a local release without publishing
task test-installation  # Build a snapshot and test the installer in Docker
```

The installation test uses a privileged systemd container and requires access
to the host cgroup tree. The snapshot build cleans and replaces `dist/`.
