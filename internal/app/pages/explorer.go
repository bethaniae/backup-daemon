package pages

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/components"
	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/app/styles"
	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/restic"
)

// explorerItem is one entry in a folder of a snapshot, relative to the
// source folder the snapshot backs up.
type explorerItem struct {
	name         string
	rel          string
	snapshotPath string
	dir          bool
	typ          string
	size         int64
}

// ExplorerPage browses the files of a snapshot and saves them one by one.
// All fields are main-thread-only.
type ExplorerPage struct {
	svc *lib.Services
	pageState
	// defaultSource reports the source chosen on the Sources page, used
	// when the explorer opens on one for the first time.
	defaultSource func(config.Config) string

	repoID     *ui.Signal[string]
	repoPinned bool   // the user chose a source here, rather than following Sources
	followed   string // the Sources choice last followed here

	snapshots []restic.Snapshot
	snapID    *ui.Signal[string]
	snapRepo  string
	snapLoad  bool
	snapOK    bool
	snapGen   int

	tree          map[string]map[string]explorerItem
	rootName      string
	cwd           string
	fileSel       *ui.Signal[string]
	entriesFor    string
	entriesLoad   bool
	entriesGen    int
	entriesCancel context.CancelFunc

	downloading    bool
	downloadCancel context.CancelFunc
	downloadGen    int
	status         *ui.Signal[string]
}

func NewExplorerPage(svc *lib.Services, defaultSource func(config.Config) string) *ExplorerPage {
	return &ExplorerPage{
		svc: svc, pageState: newPageState(), defaultSource: defaultSource,
		repoID:  newSignal(""),
		snapID:  newSignal(""),
		fileSel: newSignal(""),
		status:  newSignal(""),
	}
}

func (p *ExplorerPage) View(cfg config.Config) {
	ensureOnMount(func() { p.Ensure(cfg) })

	ui.Watch(func() string { return p.repoID.Get() }, func(id, prev string) {
		if id == "" || id == prev || p.snapRepo == id {
			return
		}
		if prev != "" {
			p.repoPinned = true
		}
		p.clearSnapshots()
		p.loadSnapshots(id)
		p.bump()
	})
	ui.Watch(func() string { return p.snapID.Get() }, func(id, prev string) {
		p.snapshotChanged(id, prev)
	})

	p.content(func() {
		repos := cfg.Repositories
		ui.Column().Style(styles.Page).Children(func() {
			components.PageTitle("Explorer")

			if len(repos) == 0 {
				components.Muted("Add a source on the Sources tab first.")
				return
			}

			ui.Row().Style(styles.Toolbar).Children(func() {
				components.RepoSelect(p.repoID, repos).Style(styles.RepoNarrow)

				p.snapshotPicker()

				ui.Show(func() bool { return p.downloadCancel != nil }, func() {
					ui.Button("Cancel").OnClick(p.cancelDownload)
				})

				ui.Button("Refresh").
					Disabled(func() bool { return p.snapLoad || p.entriesLoad || p.downloading }).
					OnClick(func() { p.refresh(p.svc.Config()) })

				ui.Show(func() bool { return p.snapLoad || p.entriesLoad || p.downloading }, func() {
					ui.ProgressBar(-1).Label("Working").Style(styles.ProgressSmall)
				})
			})

			ui.Show(func() bool { return p.status.Get() != "" }, func() {
				ui.Text(p.status).Style(styles.Status)
			})

			p.filesView()
		})
	})
}

// --- loading -------------------------------------------------------------

func (p *ExplorerPage) Ensure(cfg config.Config) {
	repos := cfg.Repositories
	if len(repos) == 0 {
		p.repoID.Set("")
		p.repoPinned = false
		p.followed = ""
		p.clearSnapshots()
		return
	}

	// Follow the source chosen on the Sources page until the user picks
	// another one here.
	if !p.repoPinned && p.defaultSource != nil {
		if id := p.defaultSource(cfg); id != "" && id != p.followed && cfg.FindRepository(id) != nil {
			p.followed = id
			if id != p.repoID.Get() {
				p.repoID.Set(id)
				p.clearSnapshots()
			}
		}
	}

	id := p.repoID.Get()
	if id == "" || cfg.FindRepository(id) == nil {
		if p.defaultSource != nil {
			id = p.defaultSource(cfg)
		}
		if cfg.FindRepository(id) == nil {
			id = repos[0].ID
		}
		p.repoPinned = false
		p.repoID.Set(id)
		p.clearSnapshots()
	} else if p.snapRepo != "" && p.snapRepo != id {
		p.clearSnapshots()
	}

	if p.snapRepo != id && !p.snapLoad {
		p.loadSnapshots(id)
	}
}

func (p *ExplorerPage) snapshotChanged(id, prev string) {
	if id == "" || id == prev {
		return
	}
	if p.entriesFor == id {
		return
	}
	p.invalidateEntries()
	p.status.Set("")
	p.loadEntries(p.svc.Config())
	p.bump()
}

func (p *ExplorerPage) clearSnapshots() {
	p.snapshots = nil
	p.snapID.Set("")
	p.snapRepo = ""
	p.snapLoad = false
	p.snapOK = false
	p.snapGen++
	p.invalidateEntries()
	p.status.Set("")
}

func (p *ExplorerPage) invalidateEntries() {
	p.entriesGen++
	if p.entriesCancel != nil {
		p.entriesCancel()
		p.entriesCancel = nil
	}
	p.entriesLoad = false
	p.entriesFor = ""
	p.resetTree()
}

func (p *ExplorerPage) resetTree() {
	p.tree = nil
	p.rootName = ""
	p.cwd = ""
	p.fileSel.Set("")
}

func (p *ExplorerPage) loadSnapshots(repoID string) {
	cfg := p.svc.Config()
	repo := cfg.FindRepository(repoID)
	if repo == nil || p.snapLoad {
		return
	}
	repoCopy := *repo
	p.snapLoad = true
	p.snapRepo = repoID
	p.snapGen++
	gen := p.snapGen
	p.status.Set("Loading backups…")
	p.bump()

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
			p.snapLoad = false
			if err != nil {
				p.snapOK = false
				p.snapshots = nil
				p.snapID.Set("")
				p.invalidateEntries()
				p.status.Set("Could not load backups: " + err.Error())
				p.bump()
				return
			}
			p.snapOK = true
			slices.SortStableFunc(snaps, func(a, b restic.Snapshot) int {
				switch {
				case a.Time.After(b.Time):
					return -1
				case b.Time.After(a.Time):
					return 1
				default:
					return 0
				}
			})
			p.snapshots = snaps
			p.status.Set(fmt.Sprintf("%d backup(s).", len(snaps)))
			if len(snaps) == 0 {
				p.snapID.Set("")
				p.invalidateEntries()
				p.status.Set(fmt.Sprintf("%d backup(s).", len(snaps)))
				p.bump()
				return
			}
			keep := p.snapID.Peek()
			if !p.hasSnapshot(keep) {
				keep = snaps[0].ID
			}
			if keep != p.snapID.Peek() {
				p.snapID.Set(keep)
				p.invalidateEntries()
				p.loadEntries(p.svc.Config())
			}
			p.bump()
			p.loadEntries(p.svc.Config())
		})
	})
}

func (p *ExplorerPage) loadEntries(cfg config.Config) {
	snapshotID := p.snapID.Peek()
	if snapshotID == "" || p.entriesLoad || p.entriesFor == snapshotID {
		return
	}
	repoID := p.repoID.Peek()
	repo := cfg.FindRepository(repoID)
	if repo == nil {
		return
	}
	repoCopy := *repo
	paths := p.snapshotPaths(snapshotID)
	p.entriesLoad = true
	p.entriesFor = snapshotID
	p.entriesGen++
	gen := p.entriesGen
	ctx, cancel := context.WithTimeout(p.svc.Context(), 90*time.Second)
	p.entriesCancel = cancel
	p.status.Set("Loading files…")
	p.bump()

	p.svc.Go(func() {
		defer cancel()
		var nodes []restic.Node
		var err error
		resolved, rerr := p.svc.Resolver.Resolve(repoCopy)
		if rerr != nil {
			err = rerr
		} else {
			nodes, err = p.svc.Restic.Nodes(ctx, resolved, snapshotID)
		}
		p.svc.Host.Update(func() {
			if gen != p.entriesGen || snapshotID != p.snapID.Peek() ||
				repoID != p.repoID.Peek() || p.entriesFor != snapshotID {
				return
			}
			p.entriesCancel = nil
			p.entriesLoad = false
			if err != nil {
				p.resetTree()
				p.entriesFor = ""
				p.status.Set("Could not list files: " + err.Error())
				p.bump()
				return
			}
			cwd := p.cwd
			p.tree, p.rootName = buildExplorerTree(nodes, repoCopy.LocalPath, paths, repoCopy.Name)
			if cwd != "" && p.tree[cwd] != nil {
				p.cwd = cwd
			} else {
				p.cwd = ""
			}
			p.fileSel.Set("")
			p.status.Set("Loaded.")
			p.bump()
		})
	})
}

func (p *ExplorerPage) hasSnapshot(id string) bool {
	for _, snapshot := range p.snapshots {
		if snapshot.ID == id {
			return true
		}
	}
	return false
}

func (p *ExplorerPage) snapshotPaths(snapshotID string) []string {
	for _, snapshot := range p.snapshots {
		if snapshot.ID == snapshotID {
			return snapshot.Paths
		}
	}
	return nil
}

func (p *ExplorerPage) refresh(cfg config.Config) {
	p.snapGen++
	p.snapLoad = false
	p.snapRepo = ""
	p.invalidateEntries()
	p.status.Set("")
	p.Ensure(cfg)
	p.bump()
}

// Invalidate marks the snapshot list stale, e.g. after a backup finished, so
// the next view mount or Ensure reloads it and drops any in-flight load.
func (p *ExplorerPage) Invalidate() {
	p.snapGen++
	p.snapLoad = false
	p.snapRepo = ""
	p.status.Set("")
	p.bump()
}

// --- navigation ----------------------------------------------------------

func (p *ExplorerPage) openDir(rel string) {
	if rel != p.cwd {
		p.fileSel.Set("")
	}
	p.cwd = rel
	p.bump()
}

func (p *ExplorerPage) up() {
	if p.cwd == "" {
		return
	}
	parent, _ := splitExplorerPath(p.cwd)
	p.openDir(parent)
}

func (p *ExplorerPage) currentItems() []explorerItem {
	dir := p.tree[p.cwd]
	items := make([]explorerItem, 0, len(dir))
	for _, item := range dir {
		items = append(items, item)
	}
	slices.SortStableFunc(items, func(a, b explorerItem) int {
		switch {
		case a.dir && !b.dir:
			return -1
		case b.dir && !a.dir:
			return 1
		}
		if cmp := strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name)); cmp != 0 {
			return cmp
		}
		if cmp := strings.Compare(a.name, b.name); cmp != 0 {
			return cmp
		}
		if cmp := strings.Compare(a.rel, b.rel); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.snapshotPath, b.snapshotPath)
	})
	return items
}

// --- download ------------------------------------------------------------

func (p *ExplorerPage) download(item explorerItem) {
	if p.downloading {
		return
	}
	cfg := p.svc.Config()
	repo := cfg.FindRepository(p.repoID.Peek())
	if repo == nil {
		p.status.Set("Source not found.")
		return
	}
	if item.snapshotPath == "" {
		p.status.Set("This file has no path to download.")
		return
	}
	initial := item.name
	if cfg.Settings.DownloadFolder != nil && *cfg.Settings.DownloadFolder != "" {
		initial = filepath.Join(*cfg.Settings.DownloadFolder, item.name)
	}

	repoCopy := *repo
	snapshotID := p.snapID.Peek()
	ctx, cancel := context.WithTimeout(p.svc.Context(), 10*time.Minute)
	p.downloadGen++
	gen := p.downloadGen
	p.downloading = true
	p.downloadCancel = cancel
	p.status.Set("Choose where to save " + item.name + "…")
	p.bump()

	p.svc.Go(func() {
		defer cancel()
		finish := func(status string, clearStatus bool) {
			p.svc.Host.Update(func() {
				if gen != p.downloadGen {
					return
				}
				p.downloading = false
				p.downloadCancel = nil
				if clearStatus {
					p.status.Set("")
				} else {
					p.status.Set(status)
				}
				p.bump()
			})
		}
		target, err := p.svc.Host.ChooseSave("Save "+item.name, initial)
		if err != nil {
			finish("Could not open the save dialog: "+err.Error(), false)
			return
		}
		if target == "" {
			finish("", true)
			return
		}
		if ctx.Err() != nil {
			finish("Download cancelled.", false)
			return
		}

		p.svc.Host.Update(func() {
			if gen == p.downloadGen {
				p.status.Set("Downloading " + item.name + "…")
			}
		})

		resolved, rerr := p.svc.Resolver.Resolve(repoCopy)
		derr := rerr
		if derr == nil {
			derr = writeDownloadAtomic(osAtomicFiles, target, func(w io.Writer) error {
				return p.svc.Restic.Dump(ctx, resolved, snapshotID, item.snapshotPath, w)
			})
		}
		if derr != nil {
			if errors.Is(derr, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
				finish("Download cancelled.", false)
			} else {
				finish("Download failed: "+derr.Error(), false)
			}
			return
		}
		finish("Saved to "+target, false)
	})
}

func (p *ExplorerPage) cancelDownload() {
	if p.downloadCancel == nil {
		return
	}
	p.downloadCancel()
	p.status.Set("Cancelling download…")
	p.bump()
}

type tempFile interface {
	io.Writer
	Name() string
	Sync() error
	Close() error
}

type atomicFileOps struct {
	createTemp func(dir, pattern string) (tempFile, error)
	rename     func(oldpath, newpath string) error
}

var osAtomicFiles = atomicFileOps{
	createTemp: func(dir, pattern string) (tempFile, error) {
		return os.CreateTemp(dir, pattern)
	},
	rename: os.Rename,
}

// writeDownloadAtomic writes a downloaded file through a temporary file in
// the target directory and renames it into place only after the write, sync
// and close all succeed. A failed download never truncates or removes an
// existing target, and a symlink target is replaced rather than followed.
func writeDownloadAtomic(ops atomicFileOps, target string, write func(io.Writer) error) error {
	dir := filepath.Dir(target)
	pattern := "." + filepath.Base(target) + ".*.tmp"
	tmp, err := ops.createTemp(dir, pattern)
	if err != nil {
		return fmt.Errorf("create temporary download file: %w", err)
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpName)
		}
	}()

	if err := write(tmp); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync download: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close download: %w", err)
	}
	if err := ops.rename(tmpName, target); err != nil {
		return fmt.Errorf("save download: %w", err)
	}
	committed = true
	return nil
}

// --- view pieces ---------------------------------------------------------

func (p *ExplorerPage) snapshotPicker() {
	sel := ui.SelectBase(p.snapID)
	sel.Trigger.Label("Backup").Style(styles.SelectTrigger, styles.PickerNarrow).
		Disabled(func() bool { return p.snapLoad || len(p.snapshots) == 0 }).Children(func() {
		ui.Text(func() string {
			for _, snapshot := range p.snapshots {
				if snapshot.ID == p.snapID.Get() {
					return snapshotLabel(snapshot)
				}
			}
			return "Choose a backup"
		}).Style(styles.SelectLabel)
		ui.Text("▾").Style(styles.SelectChevron)
	})
	sel.Popup(func(panel ui.Element) {
		panel.Style(styles.SelectPopup)
		for _, snapshot := range p.snapshots {
			sel.Item(snapshot.ID).Label(snapshotLabel(snapshot)).Style(styles.SelectOption).Children(func() {
				ui.Text(snapshotLabel(snapshot)).Style(styles.SelectOptionTitle)
				if snapshot.Hostname != "" {
					ui.Text(snapshot.Hostname).Style(styles.SelectOptionMeta)
				}
			})
		}
	})
}

func (p *ExplorerPage) filesView() {
	switch {
	case p.snapID.Peek() == "":
		if p.snapOK && len(p.snapshots) == 0 {
			components.Muted("No backups in this source yet.")
		} else {
			components.Muted("Choose a backup to browse its files.")
		}
		return
	case p.entriesLoad:
		components.Muted("Loading files…")
		return
	case p.tree == nil:
		components.Muted("No files to show.")
		return
	}

	ui.Column().Style(styles.FilesPane).Children(func() {
		ui.Row().Style(styles.MetaRow).Children(func() {
			ui.Button("Up").Disabled(func() bool { return p.cwd == "" }).OnClick(p.up)
			crumbs := []string{p.rootName}
			if p.cwd != "" {
				crumbs = append(crumbs, strings.Split(p.cwd, "/")...)
			}
			ui.Breadcrumbs(crumbs, func(chosen int) {
				if chosen == 0 {
					p.openDir("")
					return
				}
				parts := strings.Split(p.cwd, "/")
				p.openDir(strings.Join(parts[:min(chosen, len(parts))], "/"))
			}).Label("Path")
		})

		items := p.currentItems()
		if len(items) == 0 {
			components.Muted("This folder is empty.")
			return
		}

		ui.Column().Style(styles.BoundedPane).Children(func() {
			ui.Row().Style(styles.FileHeaderRow).Children(func() {
				ui.Text("Name").Style(styles.FileHeaderName)
				ui.Text("Size").Style(styles.FileHeaderSize)
				ui.Text("Action").Style(styles.FileHeaderAction)
			})
			ui.Divider()

			ui.List(items, func(item explorerItem) string { return item.rel },
				func(item explorerItem, row ui.ListRow) {
					ui.Row().Style(styles.FileRow).Children(func() {
						ui.Text(item.name).Style(styles.FileName)
						switch {
						case item.dir:
							ui.Text("folder").Style(styles.FileKind)
						case item.typ == "symlink" || item.typ == "link":
							ui.Text("link").Style(styles.FileKind)
						default:
							ui.Text(lib.HumanBytes(item.size)).Style(styles.FileBytes)
						}
						if item.dir {
							ui.Button("Open").OnClick(func() { p.openDir(item.rel) })
						} else if item.typ != "symlink" && item.typ != "link" {
							ui.Button("Download…").Disabled(func() bool { return p.downloading }).OnClick(func() { p.download(item) })
						} else {
							ui.Box().Style(styles.FileActionGap)
						}
					})
				}).Select(p.fileSel).
				OnActivate(func(item explorerItem) {
					if item.dir {
						p.openDir(item.rel)
					} else {
						p.download(item)
					}
				}).
				Style(styles.Bounded)
		})
	})
}

// --- helpers -------------------------------------------------------------

func snapshotLabel(snapshot restic.Snapshot) string {
	id := snapshot.ShortID
	if id == "" {
		id = lib.ShortID(snapshot.ID)
	}
	return fmt.Sprintf("%s · %s", lib.LocalTime(snapshot.Time), id)
}

func splitExplorerPath(rel string) (parent, name string) {
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		return rel[:i], rel[i+1:]
	}
	return "", rel
}

// buildExplorerTree groups snapshot nodes by their folder, relative to
// the folder the source backs up. Nodes outside that folder, such as the
// ancestors restic may list, are left out.
func buildExplorerTree(nodes []restic.Node, localPath string, snapshotPaths []string, fallbackName string) (map[string]map[string]explorerItem, string) {
	root := explorerRoot(localPath, snapshotPaths, nodes)
	tree := map[string]map[string]explorerItem{}
	for _, node := range nodes {
		rel, ok := trimExplorerRoot(node.Path, root)
		if !ok || rel == "" {
			continue
		}
		parent, name := splitExplorerPath(rel)
		ensureExplorerDirs(tree, parent)
		typ := node.Type
		if typ == "" {
			typ = "file"
		}
		if tree[parent] == nil {
			tree[parent] = map[string]explorerItem{}
		}
		tree[parent][name] = explorerItem{
			name:         name,
			rel:          rel,
			snapshotPath: node.Path,
			dir:          typ == "dir",
			typ:          typ,
			size:         node.Size,
		}
	}
	return tree, explorerRootLabel(root, fallbackName)
}

func ensureExplorerDirs(tree map[string]map[string]explorerItem, rel string) {
	if rel == "" {
		return
	}
	parts := strings.Split(rel, "/")
	for i := 1; i <= len(parts); i++ {
		dir := strings.Join(parts[:i], "/")
		parent := strings.Join(parts[:i-1], "/")
		if tree[parent] == nil {
			tree[parent] = map[string]explorerItem{}
		}
		name := parts[i-1]
		if _, ok := tree[parent][name]; !ok {
			tree[parent][name] = explorerItem{name: name, rel: dir, dir: true, typ: "dir"}
		}
	}
}

func explorerRoot(localPath string, snapshotPaths []string, nodes []restic.Node) string {
	// The snapshot's recorded paths are the authoritative roots of what was
	// backed up. The configured source folder can since have changed (for
	// example to "/" or an ancestor), so only fall back to it when the
	// snapshot has no recorded paths.
	candidates := make([]string, 0, len(snapshotPaths)+1)
	candidates = append(candidates, snapshotPaths...)
	if strings.TrimSpace(localPath) != "" {
		candidates = append(candidates, localPath)
	}
	for _, candidate := range candidates {
		root := normalizeSnapshotPath(strings.TrimSpace(candidate))
		if root == "" {
			continue
		}
		if len(root) > 1 {
			root = strings.TrimRight(root, "/")
		}
		for _, node := range nodes {
			if _, ok := trimExplorerRoot(node.Path, root); ok {
				return root
			}
		}
	}
	return commonExplorerRoot(nodes)
}

func commonExplorerRoot(nodes []restic.Node) string {
	var common []string
	absolute := false
	for _, node := range nodes {
		p := normalizeSnapshotPath(node.Path)
		if strings.HasPrefix(p, "/") {
			absolute = true
			p = strings.TrimPrefix(p, "/")
		}
		parts := strings.Split(p, "/")
		if len(parts) == 0 || parts[0] == "" {
			continue
		}
		if common == nil {
			common = parts
			continue
		}
		i := 0
		for i < len(common) && i < len(parts) && strings.EqualFold(common[i], parts[i]) {
			i++
		}
		common = common[:i]
	}
	if len(common) == 0 {
		return ""
	}
	if absolute {
		return "/" + strings.Join(common, "/")
	}
	return strings.Join(common, "/")
}

func explorerRootLabel(root, fallback string) string {
	if root == "" || root == "/" {
		if fallback != "" {
			return fallback
		}
		return "Source"
	}
	if name := path.Base(root); name != "" && name != "." && name != "/" {
		return name
	}
	if fallback != "" {
		return fallback
	}
	return "Source"
}

// trimExplorerRoot returns p relative to root, and whether p is in it.
func trimExplorerRoot(p, root string) (string, bool) {
	p = normalizeSnapshotPath(p)
	if root == "" {
		return "", false
	}
	if root == "/" {
		if p == "/" {
			return "", true
		}
		if strings.HasPrefix(p, "/") {
			return strings.TrimPrefix(p, "/"), true
		}
		return "", false
	}
	if p == root {
		return "", true
	}
	prefix := root + "/"
	if strings.HasPrefix(p, prefix) {
		return p[len(prefix):], true
	}
	if windowsExplorerPath(root) && strings.HasPrefix(strings.ToLower(p), strings.ToLower(prefix)) {
		return p[len(prefix):], true
	}
	return "", false
}

func normalizeSnapshotPath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.ReplaceAll(p, "\\", "/")
	if len(p) > 1 {
		p = strings.TrimRight(p, "/")
	}
	return p
}

func windowsExplorerPath(p string) bool {
	return len(p) >= 2 && p[1] == ':' &&
		(('a' <= p[0] && p[0] <= 'z') || ('A' <= p[0] && p[0] <= 'Z'))
}
