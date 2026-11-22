package app

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/restic"
)

func (a *App) backupsView(c *ui.Context, cfg config.Config) {
	a.ensureBackups()
	repos := cfg.Repositories

	ui.Column(c).Fill().Padding(20).Gap(10).Children(func() {
		pageTitle(c, "Backups")

		if len(repos) == 0 {
			muted(c, "Add a source on the Sources tab first.")
			return
		}

		ui.Row(c).Gap(10).Children(func() {
			trigger := repoSelect(c, &a.backupRepoID, repos)
			trigger.Width(300)
			if trigger.Changed() {
				a.snapRepoLoaded = ""
				a.snapshots = nil
				a.snapSel = -1
				a.contents = nil
				a.contentsFor = ""
				a.ensureBackups()
			}
			ui.Button(c, "Pull a copy (restore)").
				Disabled(a.snapBusy || a.snapSel < 0 || a.snapSel >= len(a.snapshots)).
				OnClick(a.restoreSelected)
			ui.Button(c, "Refresh").Disabled(a.snapBusy).OnClick(func() {
				a.snapRepoLoaded = ""
				a.snapStatus = ""
				a.ensureBackups()
			})
			if a.snapBusy {
				ui.Progress(c, -1).Width(120).Label("Loading")
			}
			if a.snapStatus != "" {
				muted(c, a.snapStatus)
			}
		})

		ui.Row(c).Grow(1).Gap(12).AlignItems(ui.Stretch).Children(func() {
			ui.Column(c).Grow(2).Gap(6).Children(func() {
				ui.Text(c, "Snapshots").Bold()
				if len(a.snapshots) == 0 {
					muted(c, "No backups yet.")
					return
				}
				cols := []ui.TableColumn{
					{Title: "Time", Width: 150},
					{Title: "ID", Width: 80},
					{Title: "Host", Width: 120},
					{Title: "Tags"},
					{Title: "Size", Width: 90, Align: ui.End},
				}
				a.snapList.Selected = &a.snapSel
				a.snapList.Key = func(i int) any { return a.snapshots[i].ID }
				if ui.Table(c, &a.snapList, cols, len(a.snapshots), func(row, col int) {
					s := a.snapshots[row]
					switch col {
					case 0:
						ui.Text(c, localTime(s.Time)).SingleLine()
					case 1:
						id := s.ShortID
						if id == "" {
							id = shortID(s.ID)
						}
						ui.Text(c, id).SingleLine()
					case 2:
						ui.Text(c, s.Hostname).SingleLine()
					case 3:
						ui.Text(c, joinTags(s.Tags)).SingleLine()
					case 4:
						var size int64
						if s.Summary != nil {
							size = s.Summary.TotalBytesProcessed
						}
						ui.Text(c, humanBytes(size)).SingleLine()
					}
				}).Grow(1).Changed() {
					a.loadContents()
				}
			})

			ui.Column(c).Grow(1).Gap(6).Children(func() {
				ui.Text(c, "Contents").Bold()
				if len(a.contents) == 0 {
					muted(c, "Select a snapshot to list its files.")
					return
				}
				a.contentsList.Selected = &a.contentSel
				a.contentsList.Key = func(i int) any { return a.contents[i] }
				a.contentsList.Label = func(i int) string { return a.contents[i] }
				ui.List(c, &a.contentsList, len(a.contents), func(i int) {
					ui.Text(c, a.contents[i]).FontSize(12).SingleLine().Padding(2, 6)
				}).Grow(1)
			})
		})

		muted(c, "Select a snapshot, then choose Pull a copy to restore it into a folder.")
	})
}

func (a *App) ensureBackups() {
	cfg := a.config()
	if len(cfg.Repositories) == 0 {
		a.backupRepoID = ""
		a.snapshots = nil
		a.snapSel = -1
		a.contents = nil
		a.contentsFor = ""
		a.snapRepoLoaded = ""
		return
	}
	if a.backupRepoID == "" || cfg.FindRepository(a.backupRepoID) == nil {
		a.backupRepoID = cfg.Repositories[0].ID
		a.snapshots = nil
		a.snapSel = -1
		a.contents = nil
		a.contentsFor = ""
		a.snapRepoLoaded = ""
	}
	if a.snapRepoLoaded != a.backupRepoID && !a.snapLoading {
		a.loadSnapshots(a.backupRepoID)
	}
}

func (a *App) loadSnapshots(repoID string) {
	cfg := a.config()
	repo := cfg.FindRepository(repoID)
	if repo == nil || a.snapLoading {
		return
	}
	a.snapLoading = true
	a.snapBusy = true
	a.snapStatus = "Loading backups…"
	a.redraw()

	repoCopy := *repo
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var snaps []restic.Snapshot
		var err error
		resolved, rerr := a.resolveRepository(repoCopy)
		if rerr != nil {
			err = rerr
		} else {
			snaps, err = a.restic.Snapshots(ctx, resolved)
		}
		a.uiUpdate(func() {
			a.snapLoading = false
			a.snapBusy = false
			a.snapRepoLoaded = repoID
			if err != nil {
				a.snapStatus = "Error: " + err.Error()
				a.snapshots = nil
				a.snapSel = -1
				a.snapshots = nil
				return
			}
			sort.SliceStable(snaps, func(i, j int) bool { return snaps[i].Time.After(snaps[j].Time) })
			a.snapshots = snaps
			if len(snaps) == 0 {
				a.snapStatus = "No backups yet."
				a.snapSel = -1
				a.contents = nil
				a.contentsFor = ""
				return
			}
			a.snapStatus = fmt.Sprintf("%d backup(s).", len(snaps))
			if a.snapSel < 0 || a.snapSel >= len(snaps) {
				a.snapSel = 0
			}
			a.contentsFor = ""
			a.loadContents()
		})
	}()
}

func (a *App) loadContents() {
	if a.snapSel < 0 || a.snapSel >= len(a.snapshots) || a.contentsLoading {
		return
	}
	snap := a.snapshots[a.snapSel]
	if a.contentsFor == snap.ID {
		return
	}
	repoID := a.backupRepoID
	cfg := a.config()
	repo := cfg.FindRepository(repoID)
	if repo == nil {
		return
	}
	repoCopy := *repo
	a.contentsLoading = true
	a.contents = nil
	a.contentSel = -1
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		var files []string
		var err error
		resolved, rerr := a.resolveRepository(repoCopy)
		if rerr != nil {
			err = rerr
		} else {
			files, err = a.restic.ListContents(ctx, resolved, snap.ID)
		}
		a.uiUpdate(func() {
			a.contentsLoading = false
			if err != nil {
				a.snapStatus = "Could not list contents: " + err.Error()
				return
			}
			a.contents = files
			a.contentsFor = snap.ID
			if len(files) > 0 {
				a.contentSel = 0
			}
		})
	}()
}

func (a *App) restoreSelected() {
	if a.snapSel < 0 || a.snapSel >= len(a.snapshots) {
		a.snapStatus = "Select a source and a backup."
		return
	}
	snap := a.snapshots[a.snapSel]
	repoID := a.backupRepoID
	cfg := a.config()
	repo := cfg.FindRepository(repoID)
	if repo == nil {
		a.snapStatus = "Source not found."
		return
	}
	repoCopy := *repo
	initial := ""
	if cfg.Settings.DownloadFolder != nil {
		initial = *cfg.Settings.DownloadFolder
	}

	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:            a.win,
			Title:             "Choose where to copy the backup",
			DefaultPath:       initial,
			Directory:         true,
			CreateDirectories: true,
		})
		if err != nil {
			a.uiUpdate(func() { a.snapStatus = "Folder picker failed: " + err.Error() })
			return
		}
		if len(paths) == 0 {
			return
		}
		target := paths[0]
		a.uiUpdate(func() {
			a.snapBusy = true
			a.snapStatus = "Copying backup to " + target + "…"
		})

		resolved, rerr := a.resolveRepository(repoCopy)
		if rerr != nil {
			err = rerr
		} else {
			err = a.restic.Restore(context.Background(), resolved, snap.ID, target, nil)
		}
		a.uiUpdate(func() {
			a.snapBusy = false
			if err != nil {
				a.snapStatus = "Restore failed: " + err.Error()
				return
			}
			a.snapStatus = "Copy complete."
		})
		if err == nil {
			id := snap.ShortID
			if id == "" {
				id = shortID(snap.ID)
			}
			a.notifier.Show("Copy complete", fmt.Sprintf("Restored backup %s to %s.", id, target), false)
		}
	}()
}

// uiUpdate marshals a UI mutation to the main thread. When no window exists
// (headless view tests) it runs inline.
func (a *App) uiUpdate(fn func()) {
	if a.win != nil {
		a.win.Update(fn)
		return
	}
	// Headless view tests have no main thread; the app lock keeps their
	// polling race-free.
	a.mu.Lock()
	defer a.mu.Unlock()
	fn()
}
