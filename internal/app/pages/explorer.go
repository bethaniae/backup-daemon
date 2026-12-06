package pages

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/components"
	"github.com/bethaniae/backup-daemon/internal/app/lib"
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
	// defaultSource reports the source chosen on the Sources page, used
	// when the explorer opens on one for the first time.
	defaultSource func(config.Config) string

	repoID       string
	repoPinned   bool   // the user chose a source here, rather than following Sources
	followedRepo string // the Sources choice last followed here

	snapshots []restic.Snapshot
	snapID    string
	snapRepo  string
	snapLoad  bool
	snapOK    bool
	snapGen   int

	tree        map[string]map[string]explorerItem
	rootName    string
	cwd         string
	fileList    ui.ListState
	fileSel     int
	entriesFor  string
	entriesLoad bool
	entriesGen  int

	downloading bool
	status      string
}

func NewExplorerPage(svc *lib.Services, defaultSource func(config.Config) string) *ExplorerPage {
	return &ExplorerPage{svc: svc, defaultSource: defaultSource, fileSel: -1}
}

func (p *ExplorerPage) View(c *ui.Context, cfg config.Config) {
	p.Ensure(cfg)

	ui.Column(c).Fill().Padding(20).Gap(10).Children(func() {
		components.PageTitle(c, "Explorer")

		if len(cfg.Repositories) == 0 {
			components.Muted(c, "Add a source on the Sources tab first.")
			return
		}

		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			trigger := components.RepoSelect(c, &p.repoID, cfg.Repositories)
			trigger.Width(260)
			if trigger.Changed() {
				p.repoPinned = true
				if p.snapRepo != p.repoID {
					p.clearSnapshots()
					p.loadSnapshots(p.repoID)
				}
			}

			snapTrigger := p.snapshotPicker(c)
			snapTrigger.Width(260).Disabled(p.snapLoad || len(p.snapshots) == 0)
			if snapTrigger.Changed() && p.entriesFor != p.snapID {
				p.resetTree()
				p.entriesLoad = false
				p.entriesGen++
				p.loadEntries(cfg)
			}

			ui.Button(c, "Refresh").
				Disabled(p.snapLoad || p.entriesLoad || p.downloading).
				OnClick(func() { p.refresh(cfg) })

			if p.snapLoad || p.entriesLoad || p.downloading {
				ui.Progress(c, -1).Width(120).Label("Working")
			}
		})

		if p.status != "" {
			components.Muted(c, p.status)
		}

		p.filesView(c, cfg)
	})
}

// --- loading -------------------------------------------------------------

func (p *ExplorerPage) Ensure(cfg config.Config) {
	if len(cfg.Repositories) == 0 {
		p.repoID = ""
		p.repoPinned = false
		p.followedRepo = ""
		p.clearSnapshots()
		return
	}

	// Follow the source chosen on the Sources page until the user picks
	// another one here.
	if !p.repoPinned && p.defaultSource != nil {
		if id := p.defaultSource(cfg); id != "" && id != p.followedRepo && cfg.FindRepository(id) != nil {
			p.followedRepo = id
			if id != p.repoID {
				p.repoID = id
				p.clearSnapshots()
			}
		}
	}

	if p.repoID == "" || cfg.FindRepository(p.repoID) == nil {
		p.repoID = ""
		p.repoPinned = false
		if p.defaultSource != nil {
			p.repoID = p.defaultSource(cfg)
		}
		if cfg.FindRepository(p.repoID) == nil {
			p.repoID = cfg.Repositories[0].ID
		}
		p.clearSnapshots()
	} else if p.snapRepo != "" && p.snapRepo != p.repoID {
		p.clearSnapshots()
	}

	if p.snapRepo != p.repoID && !p.snapLoad {
		p.loadSnapshots(p.repoID)
	}
}

func (p *ExplorerPage) clearSnapshots() {
	p.snapshots = nil
	p.snapID = ""
	p.snapRepo = ""
	p.snapLoad = false
	p.snapOK = false
	p.snapGen++
	p.resetTree()
	p.entriesFor = ""
	p.entriesLoad = false
	p.entriesGen++
	p.status = ""
}

func (p *ExplorerPage) resetTree() {
	p.tree = nil
	p.rootName = ""
	p.cwd = ""
	p.fileList = ui.ListState{}
	p.fileSel = -1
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
	p.status = "Loading backups…"
	p.svc.Host.Redraw()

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
			if gen != p.snapGen {
				return
			}
			p.snapLoad = false
			if err != nil {
				p.snapOK = false
				p.snapshots = nil
				p.snapID = ""
				p.resetTree()
				p.entriesFor = ""
				p.status = "Could not load backups: " + err.Error()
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
			p.status = fmt.Sprintf("%d backup(s).", len(snaps))
			if len(snaps) == 0 {
				p.snapID = ""
				p.resetTree()
				p.entriesFor = ""
				return
			}
			keep := ""
			for _, s := range snaps {
				if s.ID == p.snapID {
					keep = s.ID
					break
				}
			}
			if keep == "" {
				keep = snaps[0].ID
			}
			if keep != p.snapID {
				p.snapID = keep
				p.resetTree()
				p.entriesFor = ""
				p.entriesLoad = false
				p.entriesGen++
			}
			p.loadEntries(p.svc.Config())
		})
	}()
}

func (p *ExplorerPage) loadEntries(cfg config.Config) {
	if p.snapID == "" || p.entriesLoad || p.entriesFor == p.snapID {
		return
	}
	repo := cfg.FindRepository(p.repoID)
	if repo == nil {
		return
	}
	repoCopy := *repo
	snapshotID := p.snapID
	paths := p.snapshotPaths(snapshotID)
	p.entriesLoad = true
	p.entriesFor = snapshotID
	p.entriesGen++
	gen := p.entriesGen
	p.status = "Loading files…"
	p.svc.Host.Redraw()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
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
			if gen != p.entriesGen {
				return
			}
			p.entriesLoad = false
			if err != nil {
				p.resetTree()
				p.status = "Could not list files: " + err.Error()
				return
			}
			cwd := p.cwd
			p.tree, p.rootName = buildExplorerTree(nodes, repoCopy.LocalPath, paths, repoCopy.Name)
			if cwd != "" && p.tree[cwd] != nil {
				p.cwd = cwd
			} else {
				p.cwd = ""
			}
			p.fileList = ui.ListState{}
			p.fileSel = -1
			p.status = "Loaded."
		})
	}()
}

func (p *ExplorerPage) snapshotPaths(snapshotID string) []string {
	for _, s := range p.snapshots {
		if s.ID == snapshotID {
			return s.Paths
		}
	}
	return nil
}

func (p *ExplorerPage) refresh(cfg config.Config) {
	p.snapGen++
	p.snapLoad = false
	p.entriesGen++
	p.entriesLoad = false
	p.snapRepo = ""
	p.entriesFor = ""
	p.Ensure(cfg)
}

// --- navigation ----------------------------------------------------------

func (p *ExplorerPage) openDir(rel string) {
	if rel != p.cwd {
		p.fileSel = -1
		p.fileList = ui.ListState{}
	}
	p.cwd = rel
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
		return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
	})
	return items
}

// --- download ------------------------------------------------------------

func (p *ExplorerPage) download(cfg config.Config, item explorerItem) {
	if p.downloading {
		return
	}
	repo := cfg.FindRepository(p.repoID)
	if repo == nil {
		p.status = "Source not found."
		return
	}
	if item.snapshotPath == "" {
		p.status = "This file has no path to download."
		return
	}
	initial := item.name
	if cfg.Settings.DownloadFolder != nil && *cfg.Settings.DownloadFolder != "" {
		initial = filepath.Join(*cfg.Settings.DownloadFolder, item.name)
	}

	repoCopy := *repo
	snapshotID := p.snapID
	p.downloading = true
	p.status = "Choose where to save " + item.name + "…"
	p.svc.Host.Redraw()

	go func() {
		target, err := p.svc.Host.ChooseSave("Save "+item.name, initial)
		if err != nil {
			p.svc.Host.Update(func() {
				p.downloading = false
				p.status = "Could not open the save dialog: " + err.Error()
			})
			return
		}
		if target == "" {
			p.svc.Host.Update(func() {
				p.downloading = false
				p.status = ""
			})
			return
		}

		p.svc.Host.Update(func() { p.status = "Downloading " + item.name + "…" })
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()

		resolved, rerr := p.svc.Resolver.Resolve(repoCopy)
		derr := rerr
		if derr == nil {
			var f *os.File
			f, derr = os.Create(target)
			if derr == nil {
				derr = p.svc.Restic.Dump(ctx, resolved, snapshotID, item.snapshotPath, f)
				if cerr := f.Close(); derr == nil {
					derr = cerr
				}
				if derr != nil {
					_ = os.Remove(target)
				}
			}
		}
		p.svc.Host.Update(func() {
			p.downloading = false
			if derr != nil {
				p.status = "Download failed: " + derr.Error()
				return
			}
			p.status = "Saved to " + target
		})
	}()
}

// --- view pieces ---------------------------------------------------------

func (p *ExplorerPage) snapshotPicker(c *ui.Context) ui.Element {
	t := c.Theme()
	sel := ui.SelectBase(c, &p.snapID)
	sel.Trigger.Padding(6, 10).Radius(t.Radius).Border(1, t.Border).Background(t.Surface).Children(func() {
		label := "Choose a backup"
		for _, s := range p.snapshots {
			if s.ID == p.snapID {
				label = snapshotLabel(s)
				break
			}
		}
		ui.Text(c, label).Grow(1).SingleLine()
		ui.Text(c, "▾").TextColor(t.TextMuted)
	})
	sel.Popup(func(panel ui.Element) {
		panel.Padding(4).Radius(t.Radius*2).Background(t.Surface).Border(1, t.Border)
		for _, s := range p.snapshots {
			item := sel.Item(s.ID).Padding(4, 10).Radius(t.Radius)
			if item.Highlighted() {
				item.Background(t.Accent).TextColor(t.AccentText)
			}
			item.Children(func() {
				ui.Text(c, snapshotLabel(s)).SingleLine()
				if s.Hostname != "" {
					ui.Text(c, s.Hostname).FontSize(11).TextColor(t.TextMuted).SingleLine()
				}
			})
		}
	})
	return sel.Trigger
}

func (p *ExplorerPage) filesView(c *ui.Context, cfg config.Config) {
	if p.snapID == "" {
		if p.snapOK && len(p.snapshots) == 0 {
			components.Muted(c, "No backups in this source yet.")
		} else {
			components.Muted(c, "Choose a backup to browse its files.")
		}
		return
	}
	if p.entriesLoad {
		components.Muted(c, "Loading files…")
		return
	}
	if p.tree == nil {
		components.Muted(c, "No files to show.")
		return
	}

	t := c.Theme()
	ui.Column(c).Grow(1).Gap(6).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Button(c, "Up").Disabled(p.cwd == "").OnClick(p.up)
			crumbs := []string{p.rootName}
			if p.cwd != "" {
				crumbs = append(crumbs, strings.Split(p.cwd, "/")...)
			}
			chosen := -1
			bc := ui.Breadcrumbs(c, crumbs, &chosen)
			if bc.Changed() && chosen >= 0 {
				if chosen == 0 {
					p.openDir("")
				} else {
					parts := strings.Split(p.cwd, "/")
					p.openDir(strings.Join(parts[:min(chosen, len(parts))], "/"))
				}
			}
		})

		items := p.currentItems()
		if len(items) == 0 {
			components.Muted(c, "This folder is empty.")
			return
		}

		ui.Column(c).Grow(1).Gap(4).Children(func() {
			ui.Row(c).Padding(2, 8).Children(func() {
				ui.Text(c, "Name").Bold().Grow(1)
				ui.Text(c, "Size").Bold().Width(90).TextAlign(ui.End)
				ui.Text(c, "Action").Bold().Width(104).TextAlign(ui.End)
			})
			ui.Divider(c)

			p.fileList.Selected = &p.fileSel
			p.fileList.Key = func(i int) any { return items[i].rel }
			p.fileList.Label = func(i int) string { return items[i].name }
			list := ui.List(c, &p.fileList, len(items), func(i int) {
				item := items[i]
				ui.Row(c).Padding(3, 8).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, item.name).Grow(1).SingleLine()
					switch {
					case item.dir:
						ui.Text(c, "folder").FontSize(11).Width(90).TextAlign(ui.End).TextColor(t.TextMuted)
					case item.typ == "symlink" || item.typ == "link":
						ui.Text(c, "link").FontSize(11).Width(90).TextAlign(ui.End).TextColor(t.TextMuted)
					default:
						ui.Text(c, lib.HumanBytes(item.size)).FontSize(11).Width(90).TextAlign(ui.End)
					}
					if item.dir {
						ui.Button(c, "Open").OnClick(func() { p.openDir(item.rel) })
					} else if item.typ != "symlink" && item.typ != "link" {
						ui.Button(c, "Download…").Disabled(p.downloading).OnClick(func() { p.download(cfg, item) })
					} else {
						ui.Box(c).Width(104)
					}
				})
			}).Grow(1)

			if list.Changed() && (p.fileSel < 0 || p.fileSel >= len(items)) {
				p.fileSel = -1
			}
			if list.Submitted() && p.fileSel >= 0 && p.fileSel < len(items) {
				item := items[p.fileSel]
				if item.dir {
					p.openDir(item.rel)
				} else {
					p.download(cfg, item)
				}
			}
		})
	})
}

// --- helpers -------------------------------------------------------------

func snapshotLabel(s restic.Snapshot) string {
	id := s.ShortID
	if id == "" {
		id = lib.ShortID(s.ID)
	}
	return fmt.Sprintf("%s · %s", lib.LocalTime(s.Time), id)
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
	candidates := append([]string{localPath}, snapshotPaths...)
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
