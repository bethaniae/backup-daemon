package pages

import (
	"context"
	"errors"
	"fmt"
	"os"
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

	restoreCancel  context.CancelFunc
	restoreGen     int
	pendingRestore *pendingRestore
	confirmRestore *ui.Signal[bool]
}

type pendingRestore struct {
	gen        int
	repo       config.Repository
	repoID     string
	snapshotID string
	shortID    string
	target     string
	ctx        context.Context
	cancel     context.CancelFunc
}

type restoreTargetState struct {
	Exists bool
	Empty  bool
}

func NewBackupsPage(svc *lib.Services) *BackupsPage {
	return &BackupsPage{
		svc: svc, pageState: newPageState(),
		repoID:         newSignal(""),
		snapSel:        newSignal(""),
		contentSel:     newSignal(""),
		status:         newSignal(""),
		confirmRestore: newSignal(false),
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
	ui.Watch(func() bool { return p.confirmRestore.Get() }, func(open, prev bool) {
		if prev && !open && p.pendingRestore != nil {
			// Escape or other dismissal of the alert refuses the restore.
			p.cancelPendingRestore()
		}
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
				components.RepoSelect(p.repoID, repos).Style(styles.RepoWide).
					Disabled(func() bool { return p.snapBusy })
				ui.Button("Pull a copy (restore)").
					Disabled(func() bool { return p.snapBusy || p.snapLoading || p.snapSel.Get() == "" }).
					OnClick(p.restoreSelected)
				ui.Show(func() bool { return p.restoreCancel != nil }, func() {
					ui.Button("Cancel").OnClick(p.cancelRestore)
				})
				ui.Button("Refresh").Disabled(func() bool { return p.snapBusy || p.snapLoading }).OnClick(p.Refresh)
				ui.Show(func() bool { return p.snapBusy || p.snapLoading }, func() {
					ui.ProgressBar(-1).Label("Working").Style(styles.ProgressSmall)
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
						}).Select(p.snapSel).
						Disabled(func() bool { return p.snapBusy }).
						Style(styles.Bounded)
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

			components.Muted("Select a snapshot, then choose Pull a copy to restore it into a folder. Files keep their original absolute paths inside the chosen folder.")
		})
	})

	ui.AlertDialog(p.confirmRestore, "Copy into a folder that already has files?",
		"restic will overwrite files with the same names. It preserves the original absolute path hierarchy under the target folder.",
		ui.AlertButton{Label: "Cancel", OnClick: p.cancelPendingRestore},
		ui.AlertButton{Label: "Copy anyway", Destructive: true, OnClick: p.confirmRestoreOverwrite})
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
	if p.snapRepoLoaded != id && !p.snapLoading && !p.snapBusy {
		p.loadSnapshots(id)
	}
}

// Invalidate marks the snapshot list stale, e.g. after a backup finished.
// Any in-flight snapshot or contents load for the old list is invalidated.
func (p *BackupsPage) Invalidate() {
	p.snapGen++
	p.snapLoading = false
	p.snapRepoLoaded = ""
	p.invalidateContents()
	p.bump()
}

// Refresh reloads the snapshot list, dropping any in-flight load.
func (p *BackupsPage) Refresh() {
	p.Invalidate()
	p.status.Set("")
	p.Ensure(p.svc.Config())
	p.bump()
}

// invalidateContents stops accepting results from an in-flight contents load.
func (p *BackupsPage) invalidateContents() {
	p.contentsGen++
	p.contentsLoading = false
	p.contentsFor = ""
}

// clearContents resets the visible contents list and invalidates in-flight loads.
func (p *BackupsPage) clearContents() {
	p.invalidateContents()
	p.contents = nil
	p.contentSel.Set("")
}

// cancelActiveRestore cancels a pending or running restore and clears its
// busy state. The generation bump makes any late completion a no-op.
func (p *BackupsPage) cancelActiveRestore() {
	p.restoreGen++
	if p.restoreCancel != nil {
		p.restoreCancel()
		p.restoreCancel = nil
	}
	if p.pendingRestore != nil {
		p.pendingRestore.cancel()
		p.pendingRestore = nil
		p.confirmRestore.Set(false)
	}
	p.snapBusy = false
}

func (p *BackupsPage) clearRepo() {
	p.snapGen++
	p.snapLoading = false
	p.snapshots = nil
	p.snapSel.Set("")
	p.clearContents()
	p.snapRepoLoaded = ""
	p.cancelActiveRestore()
	p.status.Set("")
}

func (p *BackupsPage) loadSnapshots(repoID string) {
	cfg := p.svc.Config()
	repo := cfg.FindRepository(repoID)
	if repo == nil || p.snapLoading || p.snapBusy {
		return
	}
	p.snapLoading = true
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
			if err != nil {
				p.snapRepoLoaded = ""
				p.snapshots = nil
				p.snapSel.Set("")
				p.clearContents()
				p.status.Set("Error: " + err.Error())
				p.bump()
				return
			}
			p.snapRepoLoaded = repoID
			sort.SliceStable(snaps, func(i, j int) bool { return snaps[i].Time.After(snaps[j].Time) })
			p.snapshots = snaps
			if len(snaps) == 0 {
				p.status.Set("No backups yet.")
				p.snapSel.Set("")
				p.clearContents()
				p.bump()
				return
			}
			p.status.Set(fmt.Sprintf("%d backup(s).", len(snaps)))
			if p.snapshotByID(p.snapSel.Peek()) == nil {
				p.snapSel.Set(snaps[0].ID)
			}
			p.invalidateContents()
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
	p.contentsFor = snapshotID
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
			if gen != p.contentsGen || snapshotID != p.snapSel.Peek() || repoID != p.repoID.Peek() {
				return
			}
			p.contentsLoading = false
			if err != nil {
				p.contentsFor = ""
				p.contents = nil
				p.contentSel.Set("")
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
	if p.snapBusy {
		return
	}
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
	// Mark busy before the folder dialog opens so the restore button, source
	// selector and snapshot list cannot start a second operation meanwhile.
	p.snapBusy = true
	p.bump()
	p.svc.Go(func() {
		target, err := p.svc.Host.ChooseFolder("Choose where to copy the backup", initial)
		if err != nil {
			p.svc.Host.Update(func() {
				if gen != p.restoreGen {
					return
				}
				p.snapBusy = false
				p.status.Set("Folder picker failed: " + err.Error())
				p.bump()
			})
			return
		}
		if target == "" {
			p.svc.Host.Update(func() {
				if gen != p.restoreGen {
					return
				}
				p.snapBusy = false
				p.bump()
			})
			return
		}
		p.svc.Host.Update(func() {
			if gen != p.restoreGen {
				return
			}
			p.restoreTo(repoCopy, snapshotID, shortID, target)
		})
	})
}

// inspectRestoreTarget reports whether the target exists and, if it is a
// folder, whether it is empty.
func inspectRestoreTarget(target string) (restoreTargetState, error) {
	info, err := os.Stat(target)
	if errors.Is(err, os.ErrNotExist) {
		return restoreTargetState{}, nil
	}
	if err != nil {
		return restoreTargetState{}, err
	}
	if !info.IsDir() {
		return restoreTargetState{}, fmt.Errorf("restore target %q is not a folder", target)
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return restoreTargetState{}, err
	}
	return restoreTargetState{Exists: true, Empty: len(entries) == 0}, nil
}

// restoreTo validates the target and either starts the restore or asks the
// user to confirm overwriting files in a non-empty folder.
func (p *BackupsPage) restoreTo(repo config.Repository, snapshotID, shortID, target string) {
	p.restoreGen++
	gen := p.restoreGen
	ctx, cancel := context.WithCancel(p.svc.Context())
	p.snapBusy = true
	state, err := inspectRestoreTarget(target)
	if err != nil {
		cancel()
		p.snapBusy = false
		p.status.Set("Restore failed: " + err.Error())
		p.bump()
		return
	}
	pr := &pendingRestore{
		gen: gen, repo: repo, repoID: p.repoID.Peek(),
		snapshotID: snapshotID, shortID: shortID,
		target: target, ctx: ctx, cancel: cancel,
	}
	if state.Exists && !state.Empty {
		if p.pendingRestore != nil {
			p.pendingRestore.cancel()
		}
		p.pendingRestore = pr
		p.confirmRestore.Set(true)
		p.status.Set("This folder already contains files. Confirm to continue.")
		p.bump()
		return
	}
	p.startRestore(pr)
}

func (p *BackupsPage) startRestore(pr *pendingRestore) {
	if pr.gen != p.restoreGen {
		pr.cancel()
		return
	}
	p.pendingRestore = nil
	p.confirmRestore.Set(false)
	p.snapBusy = true
	p.restoreCancel = pr.cancel
	p.status.Set("Copying backup to " + pr.target + "…")
	p.bump()

	p.svc.Go(func() {
		resolved, rerr := p.svc.Resolver.Resolve(pr.repo)
		var err error
		if rerr != nil {
			err = rerr
		} else {
			err = p.svc.Restic.Restore(pr.ctx, resolved, pr.snapshotID, pr.target, nil)
		}
		p.svc.Host.Update(func() {
			if pr.gen != p.restoreGen {
				return
			}
			// A late completion must never report status on another source.
			if current := p.repoID.Peek(); current != "" && current != pr.repoID {
				p.snapBusy = false
				p.restoreCancel = nil
				return
			}
			p.snapBusy = false
			p.restoreCancel = nil
			if err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(pr.ctx.Err(), context.Canceled) {
					p.status.Set("Restore cancelled.")
				} else {
					p.status.Set("Restore failed: " + err.Error())
				}
				p.bump()
				return
			}
			p.status.Set("Copy complete.")
			p.bump()
			p.svc.Notifier.Show("Copy complete", fmt.Sprintf("Restored backup %s to %s.", pr.shortID, pr.target), false)
		})
	})
}

func (p *BackupsPage) confirmRestoreOverwrite() {
	pr := p.pendingRestore
	if pr == nil {
		return
	}
	p.pendingRestore = nil
	p.startRestore(pr)
}

func (p *BackupsPage) cancelPendingRestore() {
	pr := p.pendingRestore
	if pr == nil {
		return
	}
	p.pendingRestore = nil
	p.restoreGen++
	pr.cancel()
	p.confirmRestore.Set(false)
	p.snapBusy = false
	p.status.Set("Restore cancelled.")
	p.bump()
}

func (p *BackupsPage) cancelRestore() {
	if p.restoreCancel == nil {
		return
	}
	p.restoreCancel()
	p.status.Set("Cancelling restore…")
	p.bump()
}
