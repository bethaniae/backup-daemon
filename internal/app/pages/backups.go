package pages

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/components"
	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/app/styles"
	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/restic"
)

// BackupsPage owns the Backups screen: the selected repository, snapshot
// list, contents list and restore state. All fields are main-thread-only.
type BackupsPage struct {
	svc *lib.Services
	pageState

	repoID     *ui.Signal[string]
	snapSel    *ui.Signal[string]
	contentSel *ui.Signal[string]

	snapshots      []restic.Snapshot
	snapRepoLoaded string
	snapLoading    bool
	snapBusy       bool
	snapGen        int

	contents        []string
	contentsFor     string
	contentsLoading bool
	contentsGen     int

	status *ui.Signal[string]

	restoreCancel context.CancelFunc
	restoreGen    int
}

func NewBackupsPage(svc *lib.Services) *BackupsPage {
	return &BackupsPage{
		svc: svc, pageState: newPageState(),
		repoID:     newSignal(""),
		snapSel:    newSignal(""),
		contentSel: newSignal(""),
		status:     newSignal(""),
	}
}

func (p *BackupsPage) View(cfg config.Config) {
	ensureOnMount(func() { p.Ensure(cfg) })

	ui.Watch(func() string { return p.repoID.Get() }, func(id, prev string) {
		if id == "" || id == prev {
			return
		}
		if prev == "" && (p.snapRepoLoaded == id || p.snapLoading) {
			return
		}
		p.clearRepo()
		p.Ensure(cfg)
		p.bump()
	})
	ui.Watch(func() string { return p.snapSel.Get() }, func(id, prev string) {
		if id == prev || id == "" || p.contentsFor == id {
			return
		}
		// A load of the snapshot left behind may still be running; its
		// result is dropped by the generation below.
		p.contents = nil
		p.contentSel.Set("")
		p.contentsFor = ""
		p.contentsLoading = false
		p.contentsGen++
		p.loadContents()
		p.bump()
	})

	p.content(func() {
		repos := cfg.Repositories
		ui.Column().Style(styles.Page).Children(func() {
			components.PageTitle("Backups")

			if len(repos) == 0 {
				components.Muted("Add a source on the Sources tab first.")
				return
			}

			ui.Row().Style(styles.Toolbar).Children(func() {
				components.RepoSelect(p.repoID, repos).Style(styles.RepoWide)
				ui.Button("Pull a copy (restore)").
					Disabled(func() bool { return p.snapBusy || p.snapSel.Get() == "" }).
					OnClick(p.restoreSelected)
				ui.Show(func() bool { return p.restoreCancel != nil }, func() {
					ui.Button("Cancel").OnClick(p.cancelRestore)
				})
				ui.Button("Refresh").Disabled(func() bool { return p.snapBusy }).OnClick(func() {
					p.snapRepoLoaded = ""
					p.status.Set("")
					p.bump()
					p.Ensure(p.svc.Config())
				})
				ui.Show(func() bool { return p.snapBusy }, func() {
					ui.ProgressBar(-1).Label("Loading").Style(styles.ProgressSmall)
				})
				ui.Show(func() bool { return p.status.Get() != "" }, func() {
					ui.Text(p.status).Style(styles.Status)
				})
			})

			ui.Row().Style(styles.SplitTight).Children(func() {
				ui.Column().Style(styles.ListPane).Children(func() {
					ui.Text("Snapshots").Style(styles.PaneTitle)
					if len(p.snapshots) == 0 {
						components.Muted("No backups yet.")
						return
					}
					cols := []ui.TableColumn{
						{Title: "Time", Width: 150},
						{Title: "ID", Width: 80},
						{Title: "Host", Width: 120},
						{Title: "Tags"},
						{Title: "Size", Width: 90, Align: s.End},
					}
					ui.Table(p.snapshots, func(snapshot restic.Snapshot) string { return snapshot.ID }, cols,
						func(snapshot restic.Snapshot, col int) {
							switch col {
							case 0:
								ui.Text(lib.LocalTime(snapshot.Time)).Style(styles.TableCell)
							case 1:
								id := snapshot.ShortID
								if id == "" {
									id = lib.ShortID(snapshot.ID)
								}
								ui.Text(id).Style(styles.TableCell)
							case 2:
								ui.Text(snapshot.Hostname).Style(styles.TableCell)
							case 3:
								ui.Text(lib.JoinTags(snapshot.Tags)).Style(styles.TableCell)
							case 4:
								var size int64
								if snapshot.Summary != nil {
									size = snapshot.Summary.TotalBytesProcessed
								}
								ui.Text(lib.HumanBytes(size)).Style(styles.TableCell)
							}
						}).Select(p.snapSel).Style(styles.Bounded)
				})

				ui.Column().Style(styles.DetailPane).Children(func() {
					ui.Text("Contents").Style(styles.PaneTitle)
					if len(p.contents) == 0 {
						components.Muted("Select a snapshot to list its files.")
						return
					}
					ui.List(p.contents, func(path string) string { return path },
						func(path string, row ui.ListRow) {
							ui.Text(path).Style(styles.ContentsItem)
						}).Select(p.contentSel).Style(styles.Bounded)
				})
			})

			components.Muted("Select a snapshot, then choose Pull a copy to restore it into a folder.")
		})
	})
}

func (p *BackupsPage) Ensure(cfg config.Config) {
	repos := cfg.Repositories
	if len(repos) == 0 {
		p.repoID.Set("")
		p.clearRepo()
		return
	}
	id := p.repoID.Get()
	if id == "" || cfg.FindRepository(id) == nil {
		id = repos[0].ID
		p.repoID.Set(id)
		p.clearRepo()
	}
	if p.snapRepoLoaded != id && !p.snapLoading {
		p.loadSnapshots(id)
	}
}

// Invalidate marks the snapshot list stale, e.g. after a backup finished.
func (p *BackupsPage) Invalidate() {
	p.snapRepoLoaded = ""
	p.bump()
}

func (p *BackupsPage) clearRepo() {
	p.snapGen++
	p.snapLoading = false
	p.snapBusy = false
	p.snapshots = nil
	p.snapSel.Set("")
	p.contentsGen++
	p.contentsLoading = false
	p.contents = nil
	p.contentsFor = ""
	p.contentSel.Set("")
	p.snapRepoLoaded = ""
	p.status.Set("")
}

func (p *BackupsPage) loadSnapshots(repoID string) {
	cfg := p.svc.Config()
	repo := cfg.FindRepository(repoID)
	if repo == nil || p.snapLoading {
		return
	}
	p.snapLoading = true
	p.snapBusy = true
	p.snapGen++
	gen := p.snapGen
	p.status.Set("Loading backups…")
	p.bump()

	repoCopy := *repo
	p.svc.Go(func() {
		ctx, cancel := context.WithTimeout(p.svc.Context(), 60*time.Second)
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
			if gen != p.snapGen {
				return
			}
			p.snapLoading = false
			p.snapBusy = false
			p.snapRepoLoaded = repoID
			if err != nil {
				p.status.Set("Error: " + err.Error())
				p.snapshots = nil
				p.snapSel.Set("")
				p.bump()
				return
			}
			sort.SliceStable(snaps, func(i, j int) bool { return snaps[i].Time.After(snaps[j].Time) })
			p.snapshots = snaps
			if len(snaps) == 0 {
				p.status.Set("No backups yet.")
				p.snapSel.Set("")
				p.contents = nil
				p.contentsFor = ""
				p.bump()
				return
			}
			p.status.Set(fmt.Sprintf("%d backup(s).", len(snaps)))
			if p.snapshotByID(p.snapSel.Peek()) == nil {
				p.snapSel.Set(snaps[0].ID)
			}
			p.contentsFor = ""
			p.bump()
			p.loadContents()
		})
	})
}

func (p *BackupsPage) loadContents() {
	snap := p.snapshotByID(p.snapSel.Peek())
	if snap == nil || p.contentsLoading || p.contentsFor == snap.ID {
		return
	}
	repoID := p.repoID.Peek()
	cfg := p.svc.Config()
	repo := cfg.FindRepository(repoID)
	if repo == nil {
		return
	}
	repoCopy := *repo
	snapshotID := snap.ID
	p.contentsLoading = true
	p.contentsGen++
	gen := p.contentsGen
	p.contents = nil
	p.contentSel.Set("")
	p.bump()
	p.svc.Go(func() {
		ctx, cancel := context.WithTimeout(p.svc.Context(), 90*time.Second)
		defer cancel()
		var files []string
		var err error
		resolved, rerr := p.svc.Resolver.Resolve(repoCopy)
		if rerr != nil {
			err = rerr
		} else {
			files, err = p.svc.Restic.ListContents(ctx, resolved, snapshotID)
		}
		p.svc.Host.Update(func() {
			if gen != p.contentsGen {
				return
			}
			p.contentsLoading = false
			if err != nil {
				p.status.Set("Could not list contents: " + err.Error())
				p.bump()
				return
			}
			p.contents = files
			p.contentsFor = snapshotID
			if len(files) > 0 {
				p.contentSel.Set(files[0])
			}
			p.bump()
		})
	})
}

func (p *BackupsPage) snapshotByID(id string) *restic.Snapshot {
	for i := range p.snapshots {
		if p.snapshots[i].ID == id {
			return &p.snapshots[i]
		}
	}
	return nil
}

func (p *BackupsPage) restoreSelected() {
	snap := p.snapshotByID(p.snapSel.Peek())
	if snap == nil {
		p.status.Set("Select a source and a backup.")
		return
	}
	repoID := p.repoID.Peek()
	cfg := p.svc.Config()
	repo := cfg.FindRepository(repoID)
	if repo == nil {
		p.status.Set("Source not found.")
		return
	}
	repoCopy := *repo
	initial := ""
	if cfg.Settings.DownloadFolder != nil {
		initial = *cfg.Settings.DownloadFolder
	}
	snapshotID := snap.ID
	shortID := snap.ShortID
	if shortID == "" {
		shortID = lib.ShortID(snap.ID)
	}

	p.restoreGen++
	gen := p.restoreGen
	p.svc.Go(func() {
		ctx, cancel := context.WithCancel(p.svc.Context())
		defer cancel()
		target, err := p.svc.Host.ChooseFolder("Choose where to copy the backup", initial)
		if err != nil {
			p.svc.Host.Update(func() {
				p.status.Set("Folder picker failed: " + err.Error())
				p.bump()
			})
			return
		}
		if target == "" {
			return
		}
		if ctx.Err() != nil {
			p.svc.Host.Update(func() {
				if gen != p.restoreGen {
					return
				}
				p.status.Set("Restore cancelled.")
				p.bump()
			})
			return
		}
		p.svc.Host.Update(func() {
			if gen != p.restoreGen {
				return
			}
			p.snapBusy = true
			p.restoreCancel = cancel
			p.status.Set("Copying backup to " + target + "…")
			p.bump()
		})

		resolved, rerr := p.svc.Resolver.Resolve(repoCopy)
		if rerr != nil {
			err = rerr
		} else {
			err = p.svc.Restic.Restore(ctx, resolved, snapshotID, target, nil)
		}
		p.svc.Host.Update(func() {
			if gen != p.restoreGen {
				return
			}
			p.snapBusy = false
			p.restoreCancel = nil
			if err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
					p.status.Set("Restore cancelled.")
				} else {
					p.status.Set("Restore failed: " + err.Error())
				}
				p.bump()
				return
			}
			p.status.Set("Copy complete.")
			p.bump()
		})
		if err == nil {
			p.svc.Notifier.Show("Copy complete", fmt.Sprintf("Restored backup %s to %s.", shortID, target), false)
		}
	})
}

func (p *BackupsPage) cancelRestore() {
	if p.restoreCancel == nil {
		return
	}
	p.restoreCancel()
	p.status.Set("Cancelling restore…")
	p.bump()
}
