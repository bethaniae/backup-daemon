package pages

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/components"
	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/restic"
)

// BackupsPage owns the Backups screen: the selected repository, snapshot
// list, contents list and restore state. All fields are main-thread-only.
type BackupsPage struct {
	svc *lib.Services

	snapList, contentsList ui.ListState
	snapSel, contentSel    int

	repoID         string
	snapshots      []restic.Snapshot
	snapRepoLoaded string
	snapLoading    bool
	snapBusy       bool

	contents        []string
	contentsFor     string
	contentsLoading bool

	status string
}

func NewBackupsPage(svc *lib.Services) *BackupsPage {
	return &BackupsPage{svc: svc, snapSel: -1, contentSel: -1}
}

func (p *BackupsPage) View(c *ui.Context, cfg config.Config) {
	p.Ensure(cfg)
	repos := cfg.Repositories

	ui.Column(c).Fill().Padding(20).Gap(10).Children(func() {
		components.PageTitle(c, "Backups")

		if len(repos) == 0 {
			components.Muted(c, "Add a source on the Sources tab first.")
			return
		}

		ui.Row(c).Gap(10).Children(func() {
			trigger := components.RepoSelect(c, &p.repoID, repos)
			trigger.Width(300)
			if trigger.Changed() {
				p.snapRepoLoaded = ""
				p.snapshots = nil
				p.snapSel = -1
				p.contents = nil
				p.contentsFor = ""
				p.Ensure(cfg)
			}
			ui.Button(c, "Pull a copy (restore)").
				Disabled(p.snapBusy || p.snapSel < 0 || p.snapSel >= len(p.snapshots)).
				OnClick(p.restoreSelected)
			ui.Button(c, "Refresh").Disabled(p.snapBusy).OnClick(func() {
				p.snapRepoLoaded = ""
				p.status = ""
				p.Ensure(cfg)
			})
			if p.snapBusy {
				ui.Progress(c, -1).Width(120).Label("Loading")
			}
			if p.status != "" {
				components.Muted(c, p.status)
			}
		})

		ui.Row(c).Grow(1).Gap(12).AlignItems(ui.Stretch).Children(func() {
			ui.Column(c).Grow(2).Gap(6).Children(func() {
				ui.Text(c, "Snapshots").Bold()
				if len(p.snapshots) == 0 {
					components.Muted(c, "No backups yet.")
					return
				}
				cols := []ui.TableColumn{
					{Title: "Time", Width: 150},
					{Title: "ID", Width: 80},
					{Title: "Host", Width: 120},
					{Title: "Tags"},
					{Title: "Size", Width: 90, Align: ui.End},
				}
				p.snapList.Selected = &p.snapSel
				p.snapList.Key = func(i int) any { return p.snapshots[i].ID }
				if ui.Table(c, &p.snapList, cols, len(p.snapshots), func(row, col int) {
					s := p.snapshots[row]
					switch col {
					case 0:
						ui.Text(c, lib.LocalTime(s.Time)).SingleLine()
					case 1:
						id := s.ShortID
						if id == "" {
							id = lib.ShortID(s.ID)
						}
						ui.Text(c, id).SingleLine()
					case 2:
						ui.Text(c, s.Hostname).SingleLine()
					case 3:
						ui.Text(c, lib.JoinTags(s.Tags)).SingleLine()
					case 4:
						var size int64
						if s.Summary != nil {
							size = s.Summary.TotalBytesProcessed
						}
						ui.Text(c, lib.HumanBytes(size)).SingleLine()
					}
				}).Grow(1).Changed() {
					p.loadContents()
				}
			})

			ui.Column(c).Grow(1).Gap(6).Children(func() {
				ui.Text(c, "Contents").Bold()
				if len(p.contents) == 0 {
					components.Muted(c, "Select a snapshot to list its files.")
					return
				}
				p.contentsList.Selected = &p.contentSel
				p.contentsList.Key = func(i int) any { return p.contents[i] }
				p.contentsList.Label = func(i int) string { return p.contents[i] }
				ui.List(c, &p.contentsList, len(p.contents), func(i int) {
					ui.Text(c, p.contents[i]).FontSize(12).SingleLine().Padding(2, 6)
				}).Grow(1)
			})
		})

		components.Muted(c, "Select a snapshot, then choose Pull a copy to restore it into a folder.")
	})
}

func (p *BackupsPage) Ensure(cfg config.Config) {
	if len(cfg.Repositories) == 0 {
		p.repoID = ""
		p.snapshots = nil
		p.snapSel = -1
		p.contents = nil
		p.contentsFor = ""
		p.snapRepoLoaded = ""
		return
	}
	if p.repoID == "" || cfg.FindRepository(p.repoID) == nil {
		p.repoID = cfg.Repositories[0].ID
		p.snapshots = nil
		p.snapSel = -1
		p.contents = nil
		p.contentsFor = ""
		p.snapRepoLoaded = ""
	}
	if p.snapRepoLoaded != p.repoID && !p.snapLoading {
		p.loadSnapshots(p.repoID)
	}
}

// Invalidate marks the snapshot list stale, e.g. after a backup finished.
func (p *BackupsPage) Invalidate() {
	p.snapRepoLoaded = ""
}

func (p *BackupsPage) loadSnapshots(repoID string) {
	cfg := p.svc.Config()
	repo := cfg.FindRepository(repoID)
	if repo == nil || p.snapLoading {
		return
	}
	p.snapLoading = true
	p.snapBusy = true
	p.status = "Loading backups…"
	p.svc.Host.Redraw()

	repoCopy := *repo
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var snaps []restic.Snapshot
		var err error
		resolved, rerr := p.svc.Resolver.Resolve(repoCopy)
		if rerr != nil {
			err = rerr
		} else {
			snaps, err = p.svc.Restic.Snapshots(ctx, resolved)
		}
		p.svc.Host.Update(func() {
			p.snapLoading = false
			p.snapBusy = false
			p.snapRepoLoaded = repoID
			if err != nil {
				p.status = "Error: " + err.Error()
				p.snapshots = nil
				p.snapSel = -1
				return
			}
			sort.SliceStable(snaps, func(i, j int) bool { return snaps[i].Time.After(snaps[j].Time) })
			p.snapshots = snaps
			if len(snaps) == 0 {
				p.status = "No backups yet."
				p.snapSel = -1
				p.contents = nil
				p.contentsFor = ""
				return
			}
			p.status = fmt.Sprintf("%d backup(s).", len(snaps))
			if p.snapSel < 0 || p.snapSel >= len(snaps) {
				p.snapSel = 0
			}
			p.contentsFor = ""
			p.loadContents()
		})
	}()
}

func (p *BackupsPage) loadContents() {
	if p.snapSel < 0 || p.snapSel >= len(p.snapshots) || p.contentsLoading {
		return
	}
	snap := p.snapshots[p.snapSel]
	if p.contentsFor == snap.ID {
		return
	}
	repoID := p.repoID
	cfg := p.svc.Config()
	repo := cfg.FindRepository(repoID)
	if repo == nil {
		return
	}
	repoCopy := *repo
	p.contentsLoading = true
	p.contents = nil
	p.contentSel = -1
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		var files []string
		var err error
		resolved, rerr := p.svc.Resolver.Resolve(repoCopy)
		if rerr != nil {
			err = rerr
		} else {
			files, err = p.svc.Restic.ListContents(ctx, resolved, snap.ID)
		}
		p.svc.Host.Update(func() {
			p.contentsLoading = false
			if err != nil {
				p.status = "Could not list contents: " + err.Error()
				return
			}
			p.contents = files
			p.contentsFor = snap.ID
			if len(files) > 0 {
				p.contentSel = 0
			}
		})
	}()
}

func (p *BackupsPage) restoreSelected() {
	if p.snapSel < 0 || p.snapSel >= len(p.snapshots) {
		p.status = "Select a source and a backup."
		return
	}
	snap := p.snapshots[p.snapSel]
	repoID := p.repoID
	cfg := p.svc.Config()
	repo := cfg.FindRepository(repoID)
	if repo == nil {
		p.status = "Source not found."
		return
	}
	repoCopy := *repo
	initial := ""
	if cfg.Settings.DownloadFolder != nil {
		initial = *cfg.Settings.DownloadFolder
	}

	go func() {
		target, err := p.svc.Host.ChooseFolder("Choose where to copy the backup", initial)
		if err != nil {
			p.svc.Host.Update(func() { p.status = "Folder picker failed: " + err.Error() })
			return
		}
		if target == "" {
			return
		}
		p.svc.Host.Update(func() {
			p.snapBusy = true
			p.status = "Copying backup to " + target + "…"
		})

		resolved, rerr := p.svc.Resolver.Resolve(repoCopy)
		if rerr != nil {
			err = rerr
		} else {
			err = p.svc.Restic.Restore(context.Background(), resolved, snap.ID, target, nil)
		}
		p.svc.Host.Update(func() {
			p.snapBusy = false
			if err != nil {
				p.status = "Restore failed: " + err.Error()
				return
			}
			p.status = "Copy complete."
		})
		if err == nil {
			id := snap.ShortID
			if id == "" {
				id = lib.ShortID(snap.ID)
			}
			p.svc.Notifier.Show("Copy complete", fmt.Sprintf("Restored backup %s to %s.", id, target), false)
		}
	}()
}
