# Backup Manager → Go + MyGo migration plan

Status: implemented and cut over — the Go app now lives at the repository root; platform QA remains
Target: replace the C#/Avalonia desktop app with a Go app using **MyGo native UI**
Protocol target: restic **REST** backend (`rest:`) through the existing Cloudflare Tunnel

## Implementation status

The Go app, packaging, and CI are in place. The C#/Avalonia source and the old
.NET release workflow were removed after cutover; the Go app moved from
`desktop/` to the repository root, and CI now runs from the root. References to
`desktop/` below are preserved as the migration plan's original layout.

- Config migration (including `config.pre-go.json`, keyring migration, URL
  credential extraction), path compatibility, atomic saves, and plaintext
  fallback are implemented.
- `internal/restic` wraps version, init, snapshots, backup JSON streaming,
  restore, check, and `ls`; passwords are passed only through the environment.
- The scheduler, notifications, single instance, tray, close-to-tray, start
  hidden, start at login, dashboard, Sources, Backups, Settings, and the ducky
  are implemented.
- Linux and Windows packages build with `go tool mygo build`.
- The unused, non-compiling `ResticService.IsDataUncommited` was removed before
  the C# source was retired.
- Tests cover config/`DayTime`/paths, restic env and JSON handling, scheduler
  semantics, credential fallback, UI rendering, action flows, and real
  restic/rest-server integration (opt-in).

Known implementation notes and deviations:

- MyGo is pinned to **v1.0.0-beta.7**, whose native UI is retained and
  signal-based: a view runs once, state lives in signals, and only properties
  bound to a changed signal update (or a small `ui.Dynamic` remounts the part
  whose structure changed). The pre-1.0 sketches in this plan were migrated with
  `go tool mygo migrate-ui` and then adjusted by hand; `go tool mygo vet` guards
  the model in CI.
- Native views live in `internal/app` rather than `internal/ui`. Each screen
  owns its editor and list state in signals on a page controller
  (`SourcesPage`, `JobsPage`, `BackupsPage`, `ExplorerPage`, `SettingsPage`);
  `App` is the composition root and keeps the window, tray, navigation signal,
  runtime status and config revision. Long work runs in goroutines and posts its
  updates through `Window.Update`.
- Style bundles live in `internal/app/styles`, the single cheatsheet for layout,
  text, controls, rows and panels. Pages and components apply them with
  `.Style(styles.Page)`, `.Style(styles.SelectTrigger)` and so on; a one-off
  tweak stays at the call site and composes after the bundle.
- On Linux the app sets `MYGO_GPU=0` by default to keep idle RSS near 50 MB
  (OpenGL loads ~50 MB of Mesa/LLVM shared mappings). `MYGO_GPU=1` opts back in.
  The ducky pauses when the window is not focused.
- Windows notification-area balloons use MyGo's notification API; verifying
  whether Action Center toasts are required remains a platform QA task.
- Measured on Linux x64 with the default CPU renderer (Hyprland, no GPU
  acceleration): idle RSS ~55 MB, idle CPU 0.0%, startup to first window
  ~0.3 s, Linux binary 10.6 MB, Windows executable 11.6 MB. With
  `MYGO_GPU=1`, Mesa/LLVM mappings raise RSS to ~105 MB. The ducky costs about
  4% CPU while the window is focused on this software renderer and nothing
  when the window is hidden or unfocused.
- Decisions taken for the open questions: SFTP stays as a pass-through with no
  host-key prompt by default (REST is the supported path) with an optional
  strict-`known_hosts` Settings toggle; Windows uses MyGo's per-user installer;
  no code-signing configuration is committed yet; macOS remains out of scope;
  only this installation is in the migration scope.
- Optional parity gaps are intentionally out of scope for this pass:
  `restic.Service.Check` has no UI integrity-check action, and Settings has no
  REST-only connection test (Sources' Test connection validates repository
  auth/connectivity). Notifications use MyGo's API, which has no
  severity/urgency field, so errors remain distinguishable by title/body text.
- Manual desktop/VM checks (Windows tray/notifications/installer/start-at-login,
  Linux X11/Wayland tray fallback, clean-VM `.deb` install, Action Center toast
  decision) are tracked in `docs/platform-qa.md`.

Still to verify before cutover (requires real desktops/VMs):

- Windows 10/11 tray, notifications, start-at-login, and installer behavior.
- GNOME/KDE on X11 and Wayland (including the AppIndicator extension and the
  no-tray fallback).
- Clean-VM `.deb` install and the per-user Windows installer.
- Code signing policy and the final C#/Go dual-run cutover.

---

## 1. Decision summary

The current app is small enough to port cleanly:

- ~3,260 lines of C#/XAML.
- All backup work is already delegated to the `restic` CLI.
- The only Avalonia-specific complexity is the views, tray lifecycle, and the duck animation.
- The only SSH-specific complexity is `SshHostKeyService` and the host-key dialog.

The target is:

- One Go binary, no .NET runtime.
- MyGo **native UI** (`github.com/egoist/mygo/ui`), not the webview mode.
- Tray-first on Windows and Linux.
- `rest:` as the primary backend; SSH host-key management removed.
- Idle memory in the tens of MB, idle CPU near zero.
- Same `config.json` data and the same restic repositories.

Nominal effort for one experienced Go developer: **4 weeks**.
With platform polish, Windows notification verification, and rollout: **4–6 weeks**.

This is a rewrite of the presentation and service layers, not a line-by-line translation. The architecture maps well, but the UI is new code.

---

## 2. Goals and non-goals

### Goals

1. Feature parity with the current app:
   - Tray-first operation, close-to-tray, start hidden, start at login.
   - Dashboard with current status and progress.
   - Repository/source management, init, test.
   - Backup jobs with excludes, tags, schedule time, enable/disable.
   - Manual sync.
   - Snapshot list, snapshot contents, restore/copy.
   - Run history.
   - Notifications.
   - Ducky mascot.
2. Lower background resource use:
   - Idle RSS target: under 80 MB (expected 35–50 MB).
   - Idle CPU target: under 0.5% (expected ~0.01%).
   - Startup target: under 1 second.
3. Simpler remote setup:
   - `rest:` through Cloudflare Tunnel.
   - No SSH keys, `known_hosts`, `ssh-keyscan`, or host-key prompt.
   - Existing restic repository served in place.
4. Preserve user data:
   - Existing `config.json` imports without manual editing.
   - Existing repositories and snapshots remain usable.
5. Reproducible packaging:
   - Windows installer and Linux package/tarball from CI.
   - No .NET SDK in the release pipeline.

### Non-goals

- macOS support (still a stretch goal).
- Replacing restic with a native Go backup engine.
- Adding `forget`/`prune` or retention policies.
- A web UI or a webview-based UI.
- Multi-user/server mode.
- Changing the backup data format.

---

## 3. Current state

### Components

| Area | Current code | Notes |
|---|---|---|
| Entry point | `Program.cs` | Crash log, trace log, Avalonia backend selection |
| App lifecycle | `App.axaml.cs` | DI, tray icon, window close-to-tray, scheduler start |
| Restore/backup transport | `Services/ResticService.cs` | `restic` subprocess, env vars, JSON streaming |
| SSH trust | `Services/SshHostKeyService.cs` | `ssh-keyscan`, `known_hosts`, fingerprint prompt |
| Scheduling | `Services/SchedulerService.cs` | 60-second timer, one run per job per day |
| Config | `Services/JsonConfigStore.cs` | `config.json` under app data |
| Notifications | `Services/NotificationService.cs` | WCT toasts on Windows, `notify-send` on Linux |
| View models | `ViewModels/*` | MVVM with CommunityToolkit |
| Views | `Views/*.axaml` | Main window, 4 pages, host-key dialog, mascot |
| Packaging | `BackupManager.csproj`, `packaging/installer.nsi`, `.github/workflows/release.yml` | Self-contained .NET, NSIS, tar.gz |

### Known baseline issues

1. **The current HEAD does not compile.** `ResticService.IsDataUncommited` at
   `Services/ResticService.cs:314` has no return value (CS0161). The method is
   unused. Delete it or finish it before branching.
2. The SSH path has concrete brittleness:
   - Ports are stripped when writing `known_hosts`.
   - `ssh-keyscan` is called without `-p`.
   - Host checks are host-level, not key-level.
   - On Windows, `ssh-keyscan` is often not installed.
3. Repository passwords are stored in plaintext in `config.json`.
4. There is no single-instance guard; two copies could run two schedulers.

The Go migration removes 1 (by dropping the method), 2 (by removing SSH
management), and 4. It can fix 3 with `mygo.Secrets`.

---

## 4. Target architecture

### Repository layout

Keep the C# app at the repository root during migration. Add the Go app under
`desktop/` so both can be built and compared. After cutover, either keep
`desktop/` as the permanent app directory or move it to the root in a separate
commit.

```text
desktop/
  go.mod
  go.sum
  mygo.json
  main.go
  resources/
    icon.png
    icon-dev.png
    tray.png
    ducky_3_spritesheet.png
  internal/
    app/
      app.go            # application state, wiring
      lifecycle.go      # window/tray/quit behavior
      tray.go           # tray icon and menu
    config/
      config.go         # schema, load/save
      paths.go          # current app-data paths
      migrate.go        # v1 -> v2 config and secret migration
      daytime.go        # "08:30:00" JSON type
    restic/
      service.go        # commands
      env.go            # backend environment
      types.go          # JSON event/snapshot types
      exec_unix.go      # process-group cancellation
      exec_windows.go   # hidden console windows
    scheduler/
      scheduler.go      # timer, run queue, events
    notify/
      notify.go         # MyGo notification wrapper
    secrets/
      secrets.go        # keyring with plaintext fallback
    ui/
      root.go           # main window, sidebar
      dashboard.go
      sources.go
      backups.go
      settings.go
      mascot.go
      widgets.go        # shared rows, form fields, status text
    version/
      version.go        # build-time version
```

### State and event flow

Do **not** port the MVVM framework. Replace it with:

- One `app.App` struct holding:
  - config store
  - restic service
  - scheduler
  - notification service
  - current view selection
  - current backup progress
  - recent runs
  - UI window reference
- A mutex protecting fields read by view functions.
- Service callbacks that update state and then call `win.Update(...)` to redraw.
- UI actions that start goroutines for long work.

MyGo view functions run on the main thread. Background work must never touch UI
state without synchronization, and must marshal redraws through `win.Update`.

### Threading rules

| Work | Runs on | UI update |
|---|---|---|
| View functions | MyGo main thread | Read state under lock |
| Button/menu handlers | Main thread | Start a goroutine for slow work |
| Restic subprocess | Goroutine | `win.Update` from callback |
| Scheduler tick | Goroutine | `win.Update` |
| Notifications | Any goroutine | MyGo handles marshalling |

---

## 5. Toolchain and scaffold

### Versions

- Go **1.27.3+** (MyGo requirement).
- MyGo pinned to **v1.0.0-beta.7**. Do not use a floating `latest` in `go.mod`.
- `restic` remains an external dependency, as today.

### Scaffold

```sh
cd desktop
mygo init -template native .
# or copy the structure from the MyGo counter-native/gallery examples
go get github.com/egoist/mygo@v1.0.0-beta.7
```

Confirm the generated `go.mod` includes the `mygo` tool directive so
`go tool mygo build` works.

### `mygo.json`

Start from something like:

```json
{
  "name": "Backup Manager",
  "slug": "backup-manager",
  "identifier": "dev.olyxz.backupmanager",
  "version": "0.0.0-dev",
  "icon": "resources/icon.png",
  "linux": {
    "webview": false,
    "maintainer": "Your Name <you@example.com>",
    "comment": "Tray-first restic backup manager",
    "categories": ["Utility"],
    "depends": {
      "deb": ["libayatana-appindicator3-1", "libsecret-1-0"],
      "rpm": ["libayatana-appindicator-gtk3", "libsecret"],
      "arch": ["libayatana-appindicator", "libsecret"]
    },
    "formats": ["deb", "rpm", "pkgbuild"]
  },
  "windows": {
    "displayName": "Backup Manager"
  }
}
```

Notes:

- `linux.webview: false` keeps WebKitGTK out of the packages. The app uses only
  native UI.
- `libayatana-appindicator3` is required for the Linux tray.
- `libsecret` is required for `mygo.Secrets`; the app must still work when the
  secret service is unavailable.
- `resources/icon.png` should be 1024×1024.
- A 32×32 `resources/tray.png` is needed for the tray icon.
- `icon-dev.png` is optional but useful for telling development builds apart.

### Assets to migrate

| Current asset | Target |
|---|---|
| `Assets/logo.png` | `resources/icon.png` (upscale/re-export at 1024×1024) |
| `Assets/logo.ico` | Not needed by MyGo; keep for reference |
| `Assets/ducky_3_spritesheet.png` | `resources/ducky_3_spritesheet.png` |
| Tray icon | New 32×32 `resources/tray.png` from the logo |

---

## 6. Phases

### Phase 0 — Spike (3–5 days)

Goal: prove the risky parts before committing to the full port.

Tasks:

1. Scaffold the native MyGo app under `desktop/`.
2. Create a tray icon with menu items:
   - Open Dashboard
   - Sync now
   - Pause/resume schedule
   - Quit
3. Create a hidden main window and implement close-to-tray.
4. Build a minimal dashboard with a status line and a Sync button.
5. Run `restic version` and one real `restic backup` against the rest-server.
6. Show one notification on completion.
7. Measure idle RSS/CPU on Linux and Windows.
8. Verify Linux tray behavior on GNOME/KDE, X11/Wayland.

Exit criteria:

- Tray, hidden window, backup, and notification all work.
- Windows notification behavior is acceptable (see risk R2).
- Linux tray dependency is understood and packageable.
- Idle memory is clearly better than the Avalonia app.

If the spike fails on notifications or Linux tray, stop and reassess before
porting the full UI.

### Phase 1 — Foundation (2–3 days)

Tasks:

1. Implement `internal/config`:
   - Load/save the current JSON schema.
   - Preserve app-data paths.
   - Add `RestUsername`, `CACertPath`, `SchemaVersion`.
   - Custom `DayTime` type for `"08:30:00"`.
   - Backup the old config on first load.
2. Implement `internal/secrets`:
   - `mygo.Secrets` for repo passwords and REST passwords.
   - Plaintext fallback if the keyring is unavailable.
   - Migration from `RepositoryConfig.Password`.
3. Implement logging:
   - `log/slog` to `crash.log`/`app.log`.
   - Panic recovery in `main`.
4. Implement `internal/restic/exec_*`:
   - Hide console windows on Windows.
   - Process-group cancellation on Unix.
5. Add a `--data-dir` or `BM_DATA_DIR` test hook so migration can be rehearsed
   without touching real data.

Exit criteria:

- A fixture copy of the current `config.json` loads, migrates, and saves.
- Passwords move to the keyring when available.
- A test data directory can be used end-to-end.

### Phase 2 — Services (3–4 days)

Tasks:

1. Port `ResticService` to `internal/restic`:
   - `version`, `snapshots`, `init`, `backup`, `restore`, `check`, `ls`.
   - Environment variables, not command-line secrets.
   - REST credentials and optional `--cacert`.
   - JSON progress decoding.
   - Fix restore include handling: repeat `--include` per path.
   - Drop `IsDataUncommited`.
2. Port `SchedulerService`:
   - 60-second ticker with immediate first tick.
   - One run per job per day.
   - Per-job running guard.
   - Manual runs bypass the schedule but not the lock.
   - Persist `LastRunUtc`/`LastSuccessUtc`.
   - Completion/progress callbacks.
3. Port notification messages:
   - Manual vs scheduled.
   - Success vs failure.
   - Click focuses the window.
4. Port autostart:
   - `mygo.App.SetOpenAtLogin`.
   - `mygo.App.WasOpenedAtLogin`.
   - Remove the registry/XDG desktop-entry code.

Exit criteria:

- A scheduled and a manual backup work against rest-server.
- Snapshots and restore work.
- Run history is produced.
- Notifications fire.
- Autostart toggles correctly on Windows and Linux.

### Phase 3 — UI (5–8 days)

Tasks:

1. Main window:
   - 900×600 default, 720×480 minimum.
   - Left sidebar with Dashboard, Sources, Backups, Settings.
   - Content area.
   - Version label.
2. Dashboard:
   - Status text.
   - Restic-missing warning.
   - Current backup progress bar and detail.
   - Recent runs table.
   - Sync now button.
3. Sources:
   - Repository list and editor:
     - Name, local folder, location, password, notes.
     - Browse for local folder.
     - Test, Init, Save, Delete.
   - Job list and editor:
     - Name, repository selector.
     - Excludes (multiline), tags (comma-separated).
     - Schedule time (`ui.TimeInput` or text field).
     - Enabled toggle.
     - Save, Delete, Run now.
4. Backups:
   - Repository selector.
   - Snapshot table (time, short ID, host, tags, size).
   - Contents list.
   - Restore/copy button with folder picker.
5. Settings:
   - Restic binary path + detected version.
   - REST URL, username, CA certificate path.
   - Download folder.
   - Start hidden, notifications, start at login.
   - Ducky toggle.
   - Save + test.
6. Ducky:
   - Draw the spritesheet with `ui.Painter.ImageRegion`.
   - 20 fps via `p.AnimationFrameRate(20)` to keep CPU low.
   - Idle/walk state machine from `AnimatedMascot.axaml.cs`.
   - Respect `ReduceMotion`.
7. Remove the host-key dialog entirely.

Exit criteria:

- All four pages usable.
- No Avalonia/MVVM concepts left.
- Ducky does not measurably raise idle CPU.

### Phase 4 — Tray and lifecycle (2–3 days)

Tasks:

1. Tray menu:
   - Open Dashboard.
   - Sync new data now.
   - Pause/resume schedule.
   - Quit.
2. Tray tooltip:
   - “Backup Manager” at idle.
   - “Backing up: <job>” while running.
3. Close-to-tray:
   - `win.OnClose` prevents close and hides.
   - Quit flag set in `OnBeforeQuit`.
   - `OnWindowAllClosed` keeps the app alive for the tray.
4. Single instance:
   - `App.RequestSingleInstanceLock`.
   - `OnSecondInstance` shows/focuses the window.
5. Start hidden:
   - `Hidden: cfg.Settings.StartHidden || App.WasOpenedAtLogin()`.
6. Linux fallback:
   - If `NewTray` fails, show the window and keep it as the primary surface.
7. Window activation:
   - Tray click shows/restores/focuses.
   - Notification click shows/restores/focuses.

Exit criteria:

- Closing the window never quits when a tray exists.
- Quit from the tray exits cleanly.
- Starting a second instance focuses the first.
- Start-at-login starts hidden.

### Phase 5 — Packaging and CI (2–3 days)

Tasks:

1. Finalize `mygo.json` and resources.
2. Build locally:
   ```sh
   cd desktop
   go tool mygo build -platform linux/amd64,windows/amd64
   ```
3. Windows:
   - Use MyGo's per-user installer.
   - Verify Start menu/uninstall entries.
   - Decide whether to keep the old NSIS admin installer for migration or
     uninstall the old app first.
4. Linux:
   - Produce `.deb`, `.rpm`, tarball, and `install.sh`.
   - Verify dependencies:
     - GTK 3
     - `libayatana-appindicator3`
     - `libsecret-1-0`
5. CI:
   - Add a Go/MyGo workflow.
   - Setup Go 1.27.
   - Install `nsis` and `jq` on Ubuntu.
   - Set `mygo.json` version from the git tag.
   - Build both platforms.
   - Upload installer, `.deb`, `.rpm`, tarball, and checksums.
6. Keep the old .NET release workflow until cutover.

Exit criteria:

- A tagged build produces installable artifacts.
- A clean Windows VM installs, starts hidden, and shows the tray icon.
- A clean Linux desktop installs from `.deb` and starts from the app menu.

### Phase 6 — QA and cutover (3–5 days)

Tasks:

1. Rehearse config migration with a copy of the real `config.json`.
2. Run the full integration suite against a local rest-server.
3. Manual test matrix (below).
4. Measure idle RSS/CPU on both platforms.
5. Tag the C# app as `csharp-final`.
6. Stop the C# app, install the Go app, verify the migrated config.
7. Keep the C# release available for rollback.
8. Remove the old app after a stable period.

Exit criteria:

- Feature parity checklist complete.
- No data loss.
- Rollback path documented and tested.
- Old app uninstalled or clearly superseded.

---

## 7. Detailed port notes

### 7.1 Configuration

Current schema (PascalCase, `System.Text.Json` defaults):

```json
{
  "Repositories": [
    {
      "Id": "…",
      "Name": "My Source",
      "LocalPath": "/home/me/files",
      "Location": "rest:https://restic.example.com/myrepo/",
      "Password": "…",
      "Notes": null
    }
  ],
  "Jobs": [
    {
      "Id": "…",
      "Name": "Daily Backup",
      "RepositoryId": "…",
      "Excludes": [],
      "Tags": [],
      "Enabled": true,
      "ScheduleTime": "08:30:00",
      "LastRunUtc": null,
      "LastSuccessUtc": null,
      "LastScheduledDate": ""
    }
  ],
  "Settings": {
    "ResticPath": "restic",
    "StartWithOs": false,
    "StartHidden": false,
    "ActivateDucky": false,
    "NotificationsEnabled": true,
    "AutoAcceptNewHosts": false,
    "DownloadFolder": null
  },
  "LastVersionCheckUtc": null
}
```

Go requirements:

- Preserve field names with struct tags.
- Parse `TimeSpan` as `"08:30:00"` and tolerate `"08:30"`.
- Parse `DateTime` as RFC3339/ISO 8601.
- Keep unknown fields ignored.
- Write indented JSON for manual editing.

Add a `SchemaVersion` field for future migrations. Old C# builds will ignore it.

#### App-data paths

Match the current app, not MyGo's defaults:

| OS | Current path |
|---|---|
| Windows | `%LOCALAPPDATA%\BackupManager` |
| Linux | `${XDG_DATA_HOME:-~/.local/share}/BackupManager` |

Use the same path for:

- `config.json`
- `crash.log`
- `restic-cache/`

MyGo's `App.Path(PathUserData)` is different (`%AppData%` on Windows,
`~/.config` on Linux). Do not rely on it for existing data. Implement
`internal/config/paths.go`.

#### Secret migration

Keys:

```text
backup-manager/repo/<repository-id>/password
backup-manager/repo/<repository-id>/rest-password
```

Flow:

1. Copy `config.json` to `config.pre-go.json`.
2. Load the old config.
3. For each repository:
   - Write `Password` to the keyring.
   - If `Location` is `rest:` and contains `user:pass@`, extract them, store the
     REST password in the keyring, and rewrite `Location` without credentials.
   - Blank the plaintext password in the new config.
4. If the keyring is unavailable:
   - Keep the plaintext value.
   - Log a warning.
   - Do not fail startup.
5. Save atomically (write temp + rename).

Rollback note: if the old C# app is restored after the password is blanked, the
user must re-enter the password. Keep `config.pre-go.json` for reference, but do
not leave plaintext passwords in the active config longer than necessary.
The pre-Go copy is created with mode `0600`, never overwritten, and the app
warns while it still contains plaintext secrets. Settings offers a confirmed
delete action once migration has been verified.

#### Backend fields

Keep `Location` as the source of truth. Infer the backend from its prefix:

| Prefix | Backend | Credentials |
|---|---|---|
| `rest:` | rest-server | `RESTIC_REST_USERNAME`, `RESTIC_REST_PASSWORD`, optional `--cacert` |
| `sftp:` | SSH | User's `~/.ssh`; host keys ignored, no in-app host-key management |
| `s3:` | S3-compatible | `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, region |
| `rclone:` | rclone | rclone config/env |

Add only these fields for now:

- `RestUsername`
- `CACertPath`

The REST password lives in the keyring. An S3 credentials UI can come later;
environment pass-through is enough for v1.

For legacy `sftp:` locations, pass `-o sftp.args=...` with `BatchMode=yes` so a
scheduled run fails fast instead of hanging on a password or passphrase prompt.
Host keys are ignored outright (`StrictHostKeyChecking=no`, known-hosts files
pointed at the null device) and connections fail fast (`ConnectTimeout`,
`ConnectionAttempts`, server-alive probes): both ends are the user's own
machines, the address may change, and nothing may prompt. This keeps old
configs working without reintroducing in-app host-key management. The Settings
option "Verify SSH host keys for sftp: sources" opts into
`StrictHostKeyChecking=yes` with normal `known_hosts` while keeping
`BatchMode=yes`, so headless runs still fail rather than prompt.

### 7.2 Restic wrapper

Commands to port:

| Method | Command |
|---|---|
| Version | `restic version` |
| Initialized | `restic snapshots --json --last 1` |
| Init | `restic init` |
| Snapshots | `restic snapshots --json` |
| Backup | `restic backup --json <localPath> [--exclude …] [--tag …]` |
| Restore | `restic restore <id> --target <dir> [--include <path> …]` |
| Check | `restic check` |
| List contents | `restic ls --json <id>` |
| Dry run | `restic backup <path> --dry-run --json` (only if needed) |

Environment:

```text
RESTIC_REPOSITORY
RESTIC_PASSWORD
RESTIC_CACHE_DIR
RESTIC_REST_USERNAME       (rest: only)
RESTIC_REST_PASSWORD       (rest: only)
AWS_ACCESS_KEY_ID          (s3: only, pass-through)
AWS_SECRET_ACCESS_KEY      (s3: only, pass-through)
AWS_DEFAULT_REGION         (s3: only, optional)
```

Rules:

- Never put passwords in `argv`.
- Inherit the parent environment, then override.
- Use `exec.CommandContext` with a cancelable context.
- On Windows, set `CREATE_NO_WINDOW` so no console flashes.
- On Unix, set a process group and kill the group on cancel.
- Decode stdout as a stream of JSON objects (`bufio.Reader` or `json.Decoder`).
- Capture stderr separately; include it in errors.
- Use `RESTIC_CACHE_DIR` under the app-data directory unless the user set one.

Progress event types:

```go
type Progress struct {
    MessageType string  `json:"message_type"`
    PercentDone float64 `json:"percent_done"`
    FilesDone   int64   `json:"files_done"`
    TotalFiles  int64   `json:"total_files"`
    BytesDone   int64   `json:"bytes_done"`
    TotalBytes  int64   `json:"total_bytes"`
    CurrentFile string  `json:"current_file"`
    DataAdded   int64   `json:"data_added"`
    FilesNew    int64   `json:"files_new"`
    Error       string  `json:"error"`
}
```

Behavior to preserve:

- `status` → progress update.
- `summary` → finished, bytes added.
- `error` → error notification.
- Exit code != 0 → error with stderr.
- Missing local folder → user-facing error before spawning restic.
- Init is non-destructive: check first, never overwrite.

Fix while porting:

- `restore --include` should repeat the flag per path, not join with spaces.
- Drop the unfinished `IsDataUncommited`.
- Avoid `interactive` host-key flags entirely.

### 7.3 Scheduler

Preserve the current semantics, with one intentional correction:

- Tick every 60 seconds, plus one immediate tick at startup.
- For each enabled job:
  - `scheduledToday = today + ScheduleTime`.
  - Skip if `LastScheduledDate` equals today's local `YYYY-MM-DD` slot.
  - Run if `now >= scheduledToday`.
- Per-job lock: skip if already running.
- Manual runs ignore the schedule but respect the lock. They update
  `LastRunUtc`/`LastSuccessUtc` for history but never set
  `LastScheduledDate`, so a manual sync before the scheduled time does not
  suppress that day's scheduled run.
- A scheduled run records the slot date it was launched for, not its finish
  date, so a run that finishes after midnight does not skip the next day.
- Pause stops scheduled runs only.
- Failed or cancelled scheduled runs (including app shutdown) do not consume
  the slot. Failed scheduled runs are retried on later ticks until they
  succeed or the day ends.
- On finish:
  - Update `LastRunUtc`, and `LastSuccessUtc` on success.
  - On successful scheduled finish, set `LastScheduledDate` to the launched slot.
  - Save config.
  - Emit a run-log entry.
  - Show a notification if enabled.

Use a `time.Ticker`, a `context.Context`, and a `sync.Mutex` around the running
map. Do not run work on the ticker goroutine; start a goroutine per job.

### 7.4 UI mapping

| Avalonia | MyGo |
|---|---|
| `MainWindow.axaml` grid/sidebar | `ui.Row`/`ui.Column`, `ui.Sidebar` |
| `ListBox` nav | Sidebar items with selection state |
| `ContentControl` current view | Switch on `App.view`, call the view function |
| `DashboardView.axaml` | `ui.Column`, `ui.Progress`, `ui.Table` |
| `RepositoriesView.axaml` | Two panes: repositories and jobs, `ui.Form`, `ui.TextInput` |
| `SnapshotsView.axaml` | `ui.Select`, `ui.Table`, `ui.List` |
| `SettingsView.axaml` | `ui.Form`, `ui.Switch`, `ui.Checkbox`, `ui.Button` |
| `HostKeyWindow` | Delete |
| `AnimatedMascot` | `ui.Box` + `Draw` + `Painter.ImageRegion` |
| `TrayIcon`/`NativeMenu` | `mygo.NewTray` + `mygo.NewMenu` |
| `StorageProvider` folder picker | `mygo.Dialog.Open(OpenDialogOptions{Directory: true})` |
| `Dispatcher.UIThread` | `win.Update`, MyGo main thread |

UI principles:

- Keep the same information architecture; do not redesign while porting.
- Use `ui.Table` for snapshots and recent runs.
- Use `ui.Sidebar` for navigation.
- Use `ui.Form` for settings and source/job editors.
- Use `ui.Progress` for backup progress.
- Use `ui.AlertDialog` for delete confirmations.
- Use `ui.Toast` for transient success/error messages inside the window.
- Use `mygo.Dialog.Message` for modal confirmations if needed.

### 7.5 Tray and lifecycle

Sketch:

```go
func main() {
    if !mygo.App.RequestSingleInstanceLock() {
        return
    }
    mygo.App.OnSecondInstance(func([]string, string) { showWindow() })

    mygo.App.WhenReady(func() {
        app := NewApp()
        win := mygo.NewWindow(mygo.WindowOptions{
            Title:  "Backup Manager",
            Width:  900,
            Height: 600,
            Hidden: app.StartHidden(),
            Content: ui.View(app.View),
        })
        app.AttachWindow(win)

        win.OnClose(func(e *mygo.CloseEvent) {
            if app.quitting {
                return
            }
            e.PreventDefault()
            win.Hide()
        })
        mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { app.quitting = true })
        mygo.App.OnWindowAllClosed(func() {
            // The tray keeps the app alive.
        })

        app.CreateTray()
    })

    if err := mygo.App.Run(); err != nil {
        log.Fatal(err)
    }
}
```

Tray:

```go
tray, err := mygo.NewTray(mygo.TrayOptions{
    Icon:    trayPNG,
    ToolTip: "Backup Manager",
    Menu: mygo.NewMenu([]*mygo.MenuItem{
        {Label: "Open Dashboard", Click: func(*mygo.MenuItem, *mygo.Window) { showWindow() }},
        {Label: "Sync new data now", Click: func(*mygo.MenuItem, *mygo.Window) { go app.SyncNow() }},
        mygo.Separator(),
        {ID: "pause", Label: "Pause schedule", Click: func(*mygo.MenuItem, *mygo.Window) { app.TogglePause() }},
        mygo.Separator(),
        {Role: mygo.RoleQuit},
    }),
})
```

On Linux, if `NewTray` returns an error, show the window and continue without a
tray. This mirrors the current `TrayAvailable` fallback.

### 7.6 Notifications

Wrapper:

```go
func (n *Notifier) Show(title, body string, isError bool) {
    if !n.enabled {
        return
    }
    notif := mygo.NewNotification(mygo.NotificationOptions{
        Title: title,
        Body:  body,
    })
    notif.OnClick(func() { n.showWindow() })
    _ = notif.Show()
}
```

Keep the current message wording:

- Manual sync complete/failed.
- Scheduled backup complete/failed.
- Backup problem.

Windows caveat: MyGo documents notification-area balloons on Windows. Verify
whether that is acceptable. If Action Center toasts are required, plan a
Windows-specific follow-up (for example a small Go toast library or a native
module). Decide in Phase 0.

### 7.7 Secrets

Use `mygo.Secrets`:

```go
err := mygo.Secrets.Set("backup-manager/repo/"+id+"/password", []byte(pw))
pw, err := mygo.Secrets.Get("backup-manager/repo/" + id + "/password")
```

Handle:

- `ErrSecretNotFound` → prompt or fall back.
- `errors.ErrUnsupported` (Linux without libsecret) → plaintext fallback with a
  visible warning in Settings.
- Keyring locked → surface a clear error, do not crash.

### 7.8 Packaging

Build:

```sh
cd desktop
go tool mygo build -platform linux/amd64,windows/amd64
```

Expected outputs:

- Windows: `Backup Manager.exe`, `backup-manager-setup-<version>-amd64.exe`.
- Linux: `backup-manager`, `.desktop`, icon, tarball with `install.sh`,
  `.deb`, `.rpm`, `PKGBUILD`.

Windows installer behavior:

- MyGo installs per-user in `%LOCALAPPDATA%\Programs\Backup Manager`.
- No administrator rights.
- Start menu shortcut and uninstaller.
- The old NSIS installer installed in `Program Files`; uninstall it before
  installing the Go app to avoid two copies.

CI sketch:

```yaml
name: Go release
on:
  push:
    tags: ['v*']
permissions:
  contents: write
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version: '1.27.x'
      - name: Install packaging tools
        run: sudo apt-get update && sudo apt-get install -y nsis jq
      - name: Set version
        run: |
          cd desktop
          jq --arg v "${GITHUB_REF_NAME#v}" '.version = $v' mygo.json > /tmp/mygo.json
          mv /tmp/mygo.json mygo.json
      - name: Build
        run: cd desktop && go tool mygo build -platform linux/amd64,windows/amd64
      - name: Release
        uses: softprops/action-gh-release@v2
        with:
          files: |
            desktop/build/windows-amd64/*.exe
            desktop/build/linux-amd64/*.tar.gz
            desktop/build/linux-amd64/*.deb
            desktop/build/linux-amd64/*.rpm
```

Adjust paths and artifact globs to the actual MyGo output layout.

---

## 8. Testing strategy

### Unit tests

- Config load/save round-trip with a fixture from the C# app.
- `DayTime` parsing/marshaling (`"08:30:00"`, `"08:30"`).
- Path resolution on Windows/Linux (table-driven, no OS calls).
- Restic JSON decoding with captured fixtures:
  - status
  - summary
  - error
  - snapshots array
  - `ls` nodes
- Backend env builder:
  - `rest:` sets REST credentials and CA cert.
  - `sftp:` sets no REST vars.
  - `s3:` passes through AWS vars.
- Scheduler tick logic:
  - not yet time
  - already ran today
  - paused
  - duplicate run
  - manual run

### Integration tests

Use a real `restic` binary and a temporary local repository for the wrapper.
For REST-specific behavior, run rest-server in Docker:

```sh
docker compose -f deploy/rest-server/compose.yaml up -d
```

Test:

1. `init`
2. backup a temp directory
3. `snapshots`
4. `ls`
5. restore to a temp directory
6. `check`
7. non-destructive re-init

Keep these tests opt-in (`go test -tags=integration`) so unit tests run without
Docker.

### View tests

MyGo supports running views without a window. Add tests for:

- Dashboard renders with empty and populated state.
- Sources form validates required fields.
- Snapshot table handles empty/large lists.
- Settings toggles reflect config.

### Manual matrix

| Area | Cases |
|---|---|
| Windows | 10, 11; tray; notifications; start at login; hidden start; close-to-tray; quit |
| Linux X11 | GNOME, KDE; tray; notifications; autostart |
| Linux Wayland | GNOME with AppIndicator extension, KDE; tray fallback |
| Restore | empty repo, one snapshot, many files |
| Scheduler | manual, scheduled, paused, missed run, duplicate run |
| Config | fresh install, old config, corrupt config, keyring unavailable |
| Display | 100%/150%/200% scaling, dark/light |

### Performance acceptance

Measure after first frame and after 5 minutes:

- Idle RSS: < 80 MB.
- Idle CPU: < 0.5%.
- Startup to first frame: < 1 s.
- Ducky enabled: no visible CPU increase.
- Binary size: < 25 MB.

---

## 9. Risks and mitigations

| ID | Risk | Impact | Mitigation |
|---|---|---|---|
| R1 | MyGo 1.0 is still beta and APIs may change | Medium | Pin v1.0.0-beta.7, keep UI wrappers thin, upgrade deliberately with `migrate-ui` and `mygo vet` |
| R2 | Windows notifications are balloons, not Action Center toasts | Medium | Verify in Phase 0; if unacceptable, add a Windows-specific toast implementation |
| R3 | Linux tray requires `libayatana-appindicator3` and a GNOME extension | Medium | Declare package deps; fallback to showing the window; document |
| R4 | Native UI lacks a widget or behavior | Low–Medium | Use MyGo custom widgets or simplify the layout; do not block on pixel parity |
| R5 | Config migration loses data or secrets | High | Backup config, dry-run with `BM_DATA_DIR`, keep `config.pre-go.json`, test rollback |
| R6 | Secret service unavailable on Linux | Medium | Plaintext fallback with warning; do not crash |
| R7 | Two schedulers run during dual-run | Medium | Stop the C# app before starting Go; document; single-instance is per app only |
| R8 | Cloudflare limits (100 MB/100 s) | Low | Keep default pack size; document 524 mitigation |
| R9 | Go 1.27 not available locally | Low | Upgrade toolchain; CI uses 1.27 |
| R10 | Legacy SFTP configs stop prompting for host keys | Low | Document that SFTP relies on the user's `~/.ssh`; REST is the supported path |
| R11 | Installer change (Program Files → per-user) | Low | Uninstall old app first; keep old release for rollback |
| R12 | MyGo native UI accessibility gaps | Low | Test basic keyboard navigation; use labels/roles |

---

## 10. Cutover and rollback

### Branching

- Tag the final C# release as `csharp-final`.
- Develop the Go app on `go-mygo` (or a worktree) under `desktop/`.
- Keep `main` shippable until cutover.

### Dual-run rules

- Do **not** run both apps at the same time; both schedulers could start the
  same job.
- The restic repository is safe to share, but concurrent backups of the same
  job are not.
- Use the Go app's `BM_DATA_DIR`/`--data-dir` to rehearse migration against a
  copy of the real config.

### Cutover steps

1. Export/tag the C# release.
2. Back up the current app-data directory.
3. Stop and uninstall the C# app.
4. Install the Go app.
5. Start it once with the real config.
6. Verify:
   - repositories and jobs present
   - passwords work
   - `Test` succeeds
   - manual backup succeeds
   - snapshots list
   - restore to a temp folder
   - tray menu and notifications
7. Keep the C# installer for at least one release cycle.

### Rollback steps

1. Quit the Go app.
2. Reinstall the C# release.
3. Restore `config.pre-go.json` if needed.
4. Re-enter repository passwords if the Go app blanked them.
5. Restart the C# app.

The restic repository itself is never modified by the migration.

---

## 11. Definition of done

- [ ] All features in the parity checklist work.
- [ ] `config.json` from the C# app imports cleanly.
- [ ] REST backup works through Cloudflare Tunnel.
- [ ] No SSH host-key prompt or `ssh-keyscan` dependency.
- [ ] Tray works on Windows and Linux; fallback works without a tray.
- [ ] Close-to-tray, quit, start hidden, start at login, single instance work.
- [ ] Notifications work on both platforms.
- [ ] Ducky works and stays cheap.
- [ ] Idle RSS < 80 MB, idle CPU < 0.5%.
- [ ] CI builds Windows installer and Linux packages.
- [ ] Rollback tested.
- [ ] Old app removed from the release path.

---

## 12. Feature parity checklist

| Feature | Current | Go phase |
|---|---|---|
| Tray icon + menu | Yes | 0, 4 |
| Close to tray | Yes | 0, 4 |
| Start hidden | Yes | 4 |
| Start at login | Yes | 2 |
| Single instance | No | 4 |
| Dashboard status/progress | Yes | 3 |
| Recent runs | Yes | 2, 3 |
| Manual sync | Yes | 2, 3 |
| Scheduled jobs | Yes | 2 |
| Excludes/tags | Yes | 2, 3 |
| Repository add/edit/delete | Yes | 3 |
| Repository test/init | Yes | 2, 3 |
| Snapshot list | Yes | 2, 3 |
| Snapshot contents | Yes | 2, 3 |
| Restore/copy | Yes | 2, 3 |
| Notifications | Yes | 2 |
| Restic version/path | Yes | 3 |
| Ducky | Yes | 3 |
| SSH host-key prompt | Yes | Removed |
| Plaintext passwords | Yes | Fixed in phase 1 |

---

## 13. Open questions

1. Are Windows Action Center toasts a hard requirement, or are MyGo's
   notification-area balloons acceptable?
2. Is SFTP still needed in the Go app, or is REST-only acceptable? The plan
   keeps SFTP as a pass-through with no host-key management.
3. Should the Windows installer be MyGo's per-user installer, or keep the old
   admin NSIS installer for familiarity?
4. Is code signing required for Windows builds?
5. Is macOS still out of scope?
6. Are there other users/machines to migrate, or only this installation?
