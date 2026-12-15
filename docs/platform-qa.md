# Platform QA checklist

These checks require real desktops/VMs and are tracked outside the headless CI
suite. Record pass/fail and notes for each release.

## Windows 10/11

- [ ] Tray icon, menu actions (Open Dashboard, Sync now, Pause/Resume, Quit).
- [ ] Close-to-tray hides the window; Quit exits cleanly.
- [ ] Start hidden and start at login (`SetOpenAtLogin`) behave after logout/login.
- [ ] Notifications: completion and failure appear as MyGo's Windows
      notification-area balloons; clicking focuses the window. Confirm whether
      Action Center toasts are required; MyGo freezes v1 balloons with no
      severity/urgency field, so the current app uses title/body wording.
- [ ] Per-user installer installs, upgrades, creates Start menu/uninstaller
      entries, and uninstalls cleanly.
- [ ] `crash.log` records a recovered background panic before exit.

## Linux X11

- [ ] GNOME and KDE: tray icon/menu and tooltip updates with overlapping jobs.
- [ ] Start at login creates the expected desktop entry; password/keyring
      fallback warning is visible when libsecret is locked or missing.
- [ ] Notifications show completion/failure wording and click focuses window.

## Linux Wayland

- [ ] GNOME with AppIndicator extension: tray works; without tray, the window
      remains usable and the sidebar Pause/Resume control works.
- [ ] KDE Wayland: tray and notifications work.
- [ ] Close-to-tray behavior and Quit are consistent in both fallback and tray
      modes.
- [ ] Ducky pauses when the window is unfocused and idle CPU/RSS stay within
      README targets.

## Clean-VM package install

- [ ] Install the built `.deb` on a clean VM with declared dependencies; app
      starts from the app menu, creates `~/.local/share/BackupManager`, and
      migrates a sample C# `config.json`.
- [ ] Verify SFTP strict host-key option rejects an unknown host without
      prompting and succeeds with a trusted `known_hosts` entry.
- [ ] Verify `rest:https://` source with embedded credentials never displays or
      logs the password, and `config.pre-go.json` is removed only after the
      Settings confirmation.
