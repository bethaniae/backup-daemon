# Backup Manager

A cross-platform, tray-first backup manager that wraps the
[restic](https://restic.net/) CLI. It runs scheduled backups, shows native
notifications, browses snapshots, and restores them — with a native desktop UI
and no .NET runtime.

**Platforms:** Windows (x64) and Linux (x64).

The application is written in Go with [MyGo](https://github.com/egoist/mygo)
1.0 native UI, whose retained, signal-driven views last as long as the window
and update only what reads a changed signal. It replaces the previous
C#/Avalonia app; the C# source has been removed, and earlier releases remain
available for rollback (see [Migrating from the C# app](#migrating-from-the-c-app)).

## Features

- **Tray-first operation** — tray icon with Open Dashboard, Sync now,
  Pause/Resume schedule, and Quit. Closing the window returns to the tray, and
  the tooltip shows the running job. The sidebar also offers Pause/Resume when
  no tray is available, and the pause state is saved across restarts.
- **Scheduled backups** — each enabled job runs once per day at its configured
  time, with per-job excludes and tags. The schedule survives restarts; a job
  whose time has passed runs on the next 60-second tick.
- **Manual sync** — run the first idle enabled job from the tray or dashboard,
  or a specific job from the Jobs page.
- **Sources and jobs** — add, edit, test, initialize, and delete restic
  repositories on the Sources page; configure schedules, excludes, and tags on
  the Jobs page.
- **Snapshot browsing and restore** — list snapshots, inspect their contents,
  restore one into a folder, or save individual files from the Explorer page.
- **Recent runs** — success/failure, duration, and bytes added in the dashboard;
  history is saved across restarts and removed when a job is deleted.
- **Notifications** — completion and failure notifications for manual and
  scheduled runs; clicking one focuses the window. (MyGo's notification API has
  no severity field, so failures are identified by their title/body text.)
- **Credential-store integration** — repository and rest-server passwords go
  into the OS keychain (Keychain, Credential Manager, Secret Service) when one
  is available, with a plaintext `config.json` fallback and a visible warning.
- **Existing data** — imports the previous C# app's `config.json` in place,
  preserves repository IDs, and never modifies restic repositories.
- **Start at login and start hidden** — using MyGo's login and single-instance
  APIs; only one scheduler runs.
- **Ducky** — the optional animated duck mascot, rendered from the original
  spritesheet.

## Requirements

- Go **1.27.3+** to build. `GOTOOLCHAIN=auto` downloads it when needed.
- The `restic` binary on `PATH`, or a custom path in **Settings**.
- Linux packages: GTK 3, `libayatana-appindicator3` (tray), and `libsecret`
  (credential store). The app falls back to the window when no tray is
  available.

## Run and build

```sh
# Run from source
go run .

# Unit tests and the race detector
go test ./...
go test -race ./...

# Go checks, and the native UI's retained-view checks
go vet ./...
go tool mygo vet .

# Build Linux and Windows release artifacts
go tool mygo build -platform linux/amd64,windows/amd64
```

The MyGo CLI is pinned in `go.mod` as a Go tool, so `go tool mygo` runs exactly
the version the app uses.

Release artifacts land in `build/<os>-<arch>/`:

- Linux: binary, `.desktop`, icons, `.deb`, `.rpm`, tarball with `install.sh`,
  and `PKGBUILD`.
- Windows: `Backup Manager.exe` and, when NSIS is available, a per-user setup
  executable.

### Development data directory

Use a throwaway directory to rehearse migration without touching real data:

```sh
go run . --data-dir /tmp/backup-manager-test
# or
BM_DATA_DIR=/tmp/backup-manager-test go run .
```

### Integration tests

The integration tests use the real `restic` binary and a temporary local
repository:

```sh
go test -tags=integration ./internal/restic -run TestIntegrationLocalRepository -v
```

To test the `rest:` backend, start a rest-server and point the tests at it:

```sh
docker compose -f deploy/rest-server/compose.yaml up -d
BM_REST_URL=http://127.0.0.1:8000 \
  go test -tags=integration ./internal/restic -run TestIntegrationRESTRepository -v
```

## Configuration and data

The Go app deliberately keeps the previous app's data paths:

| OS | Directory |
|---|---|
| Windows | `%LOCALAPPDATA%\BackupManager` |
| Linux | `${XDG_DATA_HOME:-~/.local/share}/BackupManager` |

| File | Purpose |
|---|---|
| `config.json` | Repositories, jobs, settings |
| `config.pre-go.json` | Original config from the first Go launch (may contain plaintext passwords until deleted from Settings) |
| `app.log` | Diagnostic log (rotates to `app.log.1` at 5 MiB) |
| `crash.log` | Panics from the main or background goroutines, with stack traces |
| `restic-cache/` | restic cache directory |

The first launch migrates plaintext passwords into the credential store when
possible and rewrites `rest:` URLs without embedded credentials. If the store
is unavailable, values stay in `config.json` and the Settings page says so.
`config.pre-go.json` is kept with mode `0600` for rollback; because it is the
pre-migration copy it may still contain plaintext passwords. The app warns
about it in Settings, where **Delete old config backup** removes it after you
have verified that sources, jobs, and backups work.

Repository backends are inferred from `Location`:

| Prefix | Backend | Credentials |
|---|---|---|
| `rest:` | rest-server | `RESTIC_REST_USERNAME` / `RESTIC_REST_PASSWORD`, optional `--cacert` |
| `sftp:` | SSH | the user's `~/.ssh` keys; host keys ignored (see below) |
| `s3:` | S3-compatible | environment pass-through |
| `rclone:` | rclone | rclone config/environment |
| a path | local | none |

Passwords are never put in `argv`; they go through the process environment.

For `sftp:` locations the app passes its own options to the `ssh` restic runs
(`-o sftp.args=...`), tuned for two personal machines with a roaming address:

- `BatchMode=yes` — never prompt for a password, passphrase or confirmation.
- `StrictHostKeyChecking=no`, `UserKnownHostsFile=/dev/null`,
  `GlobalKnownHostsFile=/dev/null` — accept any host key without consulting or
  writing `known_hosts`, so new connections are accepted by default and an IP
  change can never fail the run. (Windows builds use `NUL`.)
- `LogLevel=ERROR` — no "Permanently added ..." noise on stderr.
- `ConnectTimeout=10`, `ConnectionAttempts=1` — an unreachable host fails the
  run within seconds instead of stalling.
- `ServerAliveInterval=30`, `ServerAliveCountMax=3` — a dead connection is
  detected within ~90 seconds instead of hanging mid-transfer.

Authentication still comes from the user's own `~/.ssh` (keys or agent), and a
custom `RESTIC_SFTP_COMMAND` is left untouched: restic rejects `sftp.args`
together with `sftp.command`, so the options above only apply to the default
`ssh` command.

This host-key behavior is a deliberate tradeoff for headless scheduled runs on
personal machines, not a recommendation for untrusted networks. For stricter
verification, enable **Verify SSH host keys for sftp: sources** in Settings: it
keeps `BatchMode=yes` and the timeouts, but uses `StrictHostKeyChecking=yes`
and the normal `known_hosts` files, so an unknown host fails the run instead of
prompting.

## Remote backend

The recommended setup is rest-server behind a Cloudflare Tunnel, which needs no
SSH keys or host-key prompts. See
[deploy/rest-server/README.md](deploy/rest-server/README.md).

## Architecture

```text
backup-daemon/
  main.go                 entry point, logging, crash log
  mygo.json               MyGo app metadata and Linux dependencies
  resources/              icon, tray icon, ducky spritesheet
  internal/
    app/                  shell, page controllers, lifecycle, tray, native views
    app/styles/           the single native-UI style cheatsheet
    config/               config.json schema, migration, data paths
    restic/               restic subprocess wrapper and JSON streaming
    scheduler/            60-second ticker, per-job locks, run history
    notify/               desktop notifications
    secrets/              OS credential store with fallback
    version/              build/packaged version
```

The UI is MyGo 1.0's retained native UI: `app.App` is the composition root that
wires services, owns the window/tray and routes navigation through a signal.
Each screen owns its page state in signals and a page controller
(`SourcesPage`, `BackupsPage`, `SettingsPage`); its view functions run once and
bind to those signals, remounting only the structure that changes. Long work
runs in goroutines and posts updates through `Window.Update`; the scheduler owns
exactly one in-flight run per job.

All native-UI look and layout bundles live in `internal/app/styles`: pages and
components write `.Style(styles.Page)`, `.Style(styles.SelectTrigger)` and so on
instead of spelling attributes out. A one-off override stays at the call site
and wins over the bundle, as later attributes do: `.Style(styles.Page, s.Gap(18))`.

### Rendering on Linux

The app uses MyGo's CPU renderer on Linux by default. It keeps idle RSS around
50 MB for this small window; MyGo's OpenGL path loads Mesa/LLVM shared libraries
that add ~50 MB of mappings. Set `MYGO_GPU=1` to use OpenGL instead. The ducky
animation pauses when the window is not focused.

## Releases

Push a tag such as `v1.6.0` to publish a release. The tag must start with `v`
followed by a version; the workflow writes that version into `mygo.json` for
the build.

- [`.github/workflows/release.yml`](.github/workflows/release.yml) stamps the
  version from the tag, re-runs vet, the unit tests, and the race detector,
  builds Linux and Windows artifacts with MyGo, verifies that the Linux binary
  reports the tag version and that the NSIS installer exists, writes
  `SHA256SUMS`, and publishes the GitHub release.
- [`.github/workflows/ci.yml`](.github/workflows/ci.yml) runs vet and the unit
  tests on Linux and Windows, the race detector on Linux, cross-compiles the
  Windows and Linux arm64 targets, builds and verifies the Linux packages and
  the Windows installer, and runs the restic/rest-server integration tests.

Release assets are the Linux `.deb`, `.rpm`, `.tar.gz` with `install.sh`,
`PKGBUILD`, the Windows executable and per-user setup executable, and
`SHA256SUMS`.

## Migrating from the C# app

The Go app replaced the C# app, but existing installations migrate in place.
Do not run the old C# app and the Go app at the same time: both schedulers could
start the same job.

1. Back up the app-data directory.
2. Quit and uninstall the C# app.
3. Install the Go app.
4. Start it once against the real config and verify: sources and jobs are
   present, **Test connection** succeeds, a manual backup completes, snapshots
   list, a restore works, and the tray/notifications behave.
5. Keep the previous C# release for rollback.

Rollback: quit the Go app, reinstall the C# release, restore
`config.pre-go.json` if necessary, and re-enter any passwords the Go app moved
into the credential store. The restic repository itself is never changed by the
migration.

Manual desktop checks that cannot run in CI are listed in
[`docs/platform-qa.md`](docs/platform-qa.md). The `restic check` wrapper is
available in the service layer but no integrity-check action is exposed in the
UI; Settings has no REST-only connection test because repository connectivity
and auth are tested per source on **Sources**.

## Notifications

Desktop notifications use MyGo's native notification API. The API exposes
title, subtitle, body, silent/group/image/sender options but no severity or
urgency field, so error notifications are distinguished by their wording and
not by a platform severity style.

## Security notes

- Restic provides at-rest encryption; the config holds only the passphrase used
  to unlock it.
- With a credential store, the passphrase leaves `config.json`. Without one,
  `config.json` remains plaintext and is created with mode `0600`.
- rest-server basic auth is the gate for the tunnel. Use a long random password
  and keep `.htpasswd` backed up with the repository.
- `config.pre-go.json` preserves the original C# config (including any
  plaintext passwords it had) at mode `0600` for rollback; delete it from
  Settings once migration is confirmed.
- `sftp:` host keys are accepted without verification by default for headless
  runs; enable strict `known_hosts` verification in Settings when you can
  manage that file.
