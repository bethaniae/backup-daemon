package pages

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/restic"
)

func explorerNodes() []restic.Node {
	return []restic.Node{
		{Path: "/home", Type: "dir"},
		{Path: "/home/olyxz", Type: "dir"},
		{Path: "/home/olyxz/Vault", Type: "dir"},
		{Path: "/home/olyxz/Vault/docs", Type: "dir"},
		{Path: "/home/olyxz/Vault/docs/a.txt", Type: "file", Size: 3},
		{Path: "/home/olyxz/Vault/notes.txt", Type: "file", Size: 2048},
	}
}

func TestBuildExplorerTreeClampsSourceRoot(t *testing.T) {
	tree, root := buildExplorerTree(explorerNodes(), "/home/olyxz/Vault", nil, "Vault")
	if root != "Vault" {
		t.Errorf("root name = %q, want Vault", root)
	}
	items := tree[""]
	if len(items) != 2 {
		t.Fatalf("root has %d items, want 2: %+v", len(items), items)
	}
	if item, ok := items["docs"]; !ok || !item.dir {
		t.Errorf("missing docs folder: %+v", items)
	}
	if item, ok := items["notes.txt"]; !ok || item.size != 2048 {
		t.Errorf("missing notes.txt: %+v", items)
	}
	if _, ok := items["home"]; ok {
		t.Error("ancestor /home should be clamped")
	}
	if item, ok := tree["docs"]["a.txt"]; !ok || item.snapshotPath != "/home/olyxz/Vault/docs/a.txt" {
		t.Errorf("docs/a.txt = %+v", tree["docs"])
	}
}

func TestBuildExplorerTreeUsesSnapshotRootOverLocalPath(t *testing.T) {
	for _, localPath := range []string{"/", "/home", "/home/olyxz"} {
		tree, root := buildExplorerTree(explorerNodes(), localPath, []string{"/home/olyxz/Vault"}, "My Source")
		if root != "Vault" {
			t.Errorf("localPath %q: root name = %q, want Vault", localPath, root)
		}
		items := tree[""]
		if len(items) != 2 {
			t.Fatalf("localPath %q: root has %d items, want 2: %+v", localPath, len(items), items)
		}
		if _, ok := items["docs"]; !ok {
			t.Errorf("localPath %q: missing docs folder: %+v", localPath, items)
		}
		if _, ok := items["notes.txt"]; !ok {
			t.Errorf("localPath %q: missing notes.txt: %+v", localPath, items)
		}
		for _, ancestor := range []string{"home", "olyxz"} {
			if _, ok := items[ancestor]; ok {
				t.Errorf("localPath %q: ancestor %q should be clamped", localPath, ancestor)
			}
		}
	}
}

func TestBuildExplorerTreeUsesSnapshotRootOverLocalPathWindows(t *testing.T) {
	nodes := []restic.Node{
		{Path: `C:\`, Type: "dir"},
		{Path: `C:\Users`, Type: "dir"},
		{Path: `C:\Users\me`, Type: "dir"},
		{Path: `C:\Users\me\Vault`, Type: "dir"},
		{Path: `C:\Users\me\Vault\docs`, Type: "dir"},
		{Path: `C:\Users\me\Vault\docs\a.txt`, Type: "file", Size: 3},
		{Path: `C:\Users\me\Vault\notes.txt`, Type: "file", Size: 2048},
	}
	for _, localPath := range []string{`C:\`, `C:\Users`, `c:\users\me`} {
		tree, root := buildExplorerTree(nodes, localPath, []string{`C:\Users\me\Vault`}, "My Source")
		if root != "Vault" {
			t.Errorf("localPath %q: root name = %q, want Vault", localPath, root)
		}
		items := tree[""]
		if len(items) != 2 {
			t.Fatalf("localPath %q: root has %d items, want 2: %+v", localPath, len(items), items)
		}
		if _, ok := items["docs"]; !ok {
			t.Errorf("localPath %q: missing docs folder: %+v", localPath, items)
		}
		if _, ok := items["notes.txt"]; !ok {
			t.Errorf("localPath %q: missing notes.txt: %+v", localPath, items)
		}
		for _, ancestor := range []string{"Users", "me", "Vault"} {
			if _, ok := items[ancestor]; ok {
				t.Errorf("localPath %q: ancestor %q should be clamped", localPath, ancestor)
			}
		}
	}
}

func TestExplorerRendersSnapshotFiles(t *testing.T) {
	cfg := config.Config{
		Repositories: []config.Repository{{
			ID: "r1", Name: "My Source", LocalPath: "/home/olyxz/Vault", Location: "/repo",
		}},
	}
	tree, root := buildExplorerTree(explorerNodes(), "/home/olyxz/Vault", nil, "My Source")
	p := NewExplorerPage(nil, nil)
	p.repoID.Set("r1")
	p.snapshots = []restic.Snapshot{{ID: "s1", ShortID: "abc123", Time: time.Now()}}
	p.snapID.Set("s1")
	p.snapRepo = "r1"
	p.tree = tree
	p.rootName = root
	p.entriesFor = "s1"
	tt := ui.NewTester(func() { p.View(cfg) }, 1000, 700)
	assertViewClean(t, tt)
	for _, want := range []string{"Explorer", "My Source", "Vault", "docs", "notes.txt", "Open", "Download…", "2.0 KB"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q; texts: %q", want, tt.Texts())
		}
	}
	if tt.HasText("/home") {
		t.Errorf("ancestor path shown; texts: %q", tt.Texts())
	}
}

type closeFailFile struct {
	*os.File
}

func (f closeFailFile) Close() error {
	_ = f.File.Close()
	return errors.New("close failed")
}

func TestWriteDownloadAtomicSuccess(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "report.txt")
	err := writeDownloadAtomic(osAtomicFiles, target, func(w io.Writer) error {
		_, err := io.WriteString(w, "hello")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hello" {
		t.Errorf("target = %q, want hello", data)
	}
	assertNoTempFiles(t, dir, "report.txt")
}

func TestWriteDownloadAtomicFailurePreservesExistingTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "report.txt")
	if err := os.WriteFile(target, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("dump failed")
	err := writeDownloadAtomic(osAtomicFiles, target, func(w io.Writer) error {
		_, _ = io.WriteString(w, "partial")
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want dump failure", err)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "keep me" {
		t.Errorf("existing target was changed: %q", data)
	}
	assertNoTempFiles(t, dir, "report.txt")
}

func TestWriteDownloadAtomicCloseFailurePreservesExistingTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "report.txt")
	if err := os.WriteFile(target, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	ops := osAtomicFiles
	ops.createTemp = func(dir, pattern string) (tempFile, error) {
		f, err := os.CreateTemp(dir, pattern)
		if err != nil {
			return nil, err
		}
		return closeFailFile{File: f}, nil
	}
	err := writeDownloadAtomic(ops, target, func(w io.Writer) error {
		_, err := io.WriteString(w, "partial")
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "close") {
		t.Fatalf("err = %v, want close failure", err)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "keep me" {
		t.Errorf("existing target was changed: %q", data)
	}
	assertNoTempFiles(t, dir, "report.txt")
}

func TestWriteDownloadAtomicOverwritesTargetOnSuccess(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "report.txt")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeDownloadAtomic(osAtomicFiles, target, func(w io.Writer) error {
		_, err := io.WriteString(w, "new")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new" {
		t.Errorf("target = %q, want new", data)
	}
	assertNoTempFiles(t, dir, "report.txt")
}

func assertNoTempFiles(t *testing.T, dir, target string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != target {
			t.Errorf("leftover file in target directory: %s", entry.Name())
		}
	}
}

func explorerRaceServices(t *testing.T) (*lib.Services, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "restic")
	body := `#!/bin/sh
case "$1" in
  ls)
    snap="$3"
    touch "$STATE/started-$snap"
    while [ ! -f "$STATE/go-$snap" ]; do sleep 0.01; done
    cat "$STATE/nodes-$snap"
    ;;
  snapshots)
    repo="$(basename "$RESTIC_REPOSITORY")"
    if [ -f "$STATE/snapshots-$repo" ]; then cat "$STATE/snapshots-$repo"; else echo '[]'; fi
    ;;
esac
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	sec := &memSecrets{}
	store, err := config.Open(dir, sec, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = sec.Set(config.RepoPasswordKey("r1"), "pw")
	_ = sec.Set(config.RepoPasswordKey("r2"), "pw")
	if err := store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories,
			config.Repository{ID: "r1", Name: "One", LocalPath: "/data", Location: "/repo1"},
			config.Repository{ID: "r2", Name: "Two", LocalPath: "/data2", Location: "/repo2"},
		)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	svc := restic.New(script, filepath.Join(dir, "cache"))
	svc.ParentEnv = append(os.Environ(), "STATE="+state)
	services := &lib.Services{
		Store: store, Restic: svc, Secrets: sec,
		Paths: store.Paths(), Host: &lib.UiHost{}, Status: &lib.AppRuntime{},
	}
	services.Resolver = lib.NewRepositoryResolver(store, sec)
	return services, state
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	waitForFilePump(t, nil, path)
}

func waitForFilePump(t *testing.T, tt *ui.Tester, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if tt != nil {
			tt.Frame()
		}
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", path)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestExplorerSnapshotSwitchDropsInFlightLoad(t *testing.T) {
	svc, state := explorerRaceServices(t)
	if err := os.WriteFile(filepath.Join(state, "nodes-s1"), []byte("{\"path\":\"/data/a.txt\",\"type\":\"file\",\"size\":1}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "nodes-s2"), []byte("{\"path\":\"/data/b.txt\",\"type\":\"file\",\"size\":2}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := NewExplorerPage(svc, nil)
	p.repoID.Set("r1")
	p.snapshots = []restic.Snapshot{
		{ID: "s1", Paths: []string{"/data"}},
		{ID: "s2", Paths: []string{"/data"}},
	}
	p.snapRepo = "r1"
	p.snapOK = true
	p.snapID.Set("s1")
	tt := ui.NewTester(func() {
		svc.Host.CaptureContext(ui.Current())
		p.View(svc.Config())
	}, 1000, 700)

	waitForFile(t, filepath.Join(state, "started-s1"))
	p.snapID.Set("s2")
	tt.Frame()
	waitForFile(t, filepath.Join(state, "started-s2"))

	// The old s1 process may finish now; it must not replace s2's tree.
	if err := os.WriteFile(filepath.Join(state, "go-s1"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "go-s2"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		tt.Frame()
		if p.tree != nil && p.tree[""]["b.txt"].name == "b.txt" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("s2 tree did not load; tree=%+v status=%q", p.tree, p.status.Get())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, ok := p.tree[""]["a.txt"]; ok {
		t.Errorf("stale s1 files rendered under s2: %+v", p.tree)
	}
	if p.entriesFor != "s2" || p.snapID.Peek() != "s2" {
		t.Errorf("entriesFor=%q snapID=%q", p.entriesFor, p.snapID.Peek())
	}
}

func TestExplorerRepoSwitchDuringLoadEndsOnSelectedSnapshot(t *testing.T) {
	svc, state := explorerRaceServices(t)
	if err := os.WriteFile(filepath.Join(state, "nodes-s1"), []byte("{\"path\":\"/data/a.txt\",\"type\":\"file\",\"size\":1}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "nodes-s3"), []byte("{\"path\":\"/data2/c.txt\",\"type\":\"file\",\"size\":3}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	snaps := `[{"id":"s3","short_id":"s3","time":"2025-01-01T00:00:00Z","paths":["/data2"]}]`
	if err := os.WriteFile(filepath.Join(state, "snapshots-repo2"), []byte(snaps), 0o600); err != nil {
		t.Fatal(err)
	}
	p := NewExplorerPage(svc, nil)
	p.repoID.Set("r1")
	p.snapshots = []restic.Snapshot{{ID: "s1", Paths: []string{"/data"}}}
	p.snapRepo = "r1"
	p.snapOK = true
	p.snapID.Set("s1")
	tt := ui.NewTester(func() {
		svc.Host.CaptureContext(ui.Current())
		p.View(svc.Config())
	}, 1000, 700)

	waitForFile(t, filepath.Join(state, "started-s1"))
	p.repoID.Set("r2")
	waitForFilePump(t, tt, filepath.Join(state, "started-s3"))
	if err := os.WriteFile(filepath.Join(state, "go-s1"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "go-s3"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		tt.Frame()
		if p.entriesFor == "s3" && p.tree != nil && p.tree[""]["c.txt"].name == "c.txt" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("s3 tree did not load; tree=%+v snap=%q status=%q", p.tree, p.snapID.Peek(), p.status.Get())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, ok := p.tree[""]["a.txt"]; ok {
		t.Errorf("stale r1 files rendered under r2: %+v", p.tree)
	}
}

func TestExplorerInvalidateReloadsSnapshots(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "restic")
	body := `#!/bin/sh
case "$1" in
  snapshots) cat "$STATE/snapshots" 2>/dev/null || echo '[]';;
  ls) echo '{"path":"/data/a.txt","type":"file","size":1}';;
esac
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	sec := &memSecrets{}
	store, err := config.Open(dir, sec, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = sec.Set(config.RepoPasswordKey("r1"), "pw")
	if err := store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{
			ID: "r1", Name: "One", LocalPath: "/data", Location: "/repo1",
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	resticSvc := restic.New(script, filepath.Join(dir, "cache"))
	resticSvc.ParentEnv = append(os.Environ(), "STATE="+state)
	svc := &lib.Services{
		Store: store, Restic: resticSvc, Secrets: sec,
		Paths: store.Paths(), Host: &lib.UiHost{}, Status: &lib.AppRuntime{},
	}
	svc.Resolver = lib.NewRepositoryResolver(store, sec)

	writeStateFile(t, filepath.Join(state, "snapshots"), `[{"id":"s1","short_id":"s1","time":"2025-01-01T00:00:00Z","paths":["/data"]}]`)
	p := NewExplorerPage(svc, nil)
	svc.Host.Update(func() {
		p.repoID.Set("r1")
		p.Ensure(svc.Config())
	})
	waitBackups(t, svc, func() bool {
		return len(p.snapshots) == 1 && p.snapshots[0].ID == "s1"
	})

	// A finished backup adds a snapshot; after Invalidate the next Ensure
	// must reload rather than keep the stale list.
	writeStateFile(t, filepath.Join(state, "snapshots"), `[{"id":"s2","short_id":"s2","time":"2025-01-02T00:00:00Z","paths":["/data"]}]`)
	svc.Host.Update(func() {
		p.Invalidate()
		p.Ensure(svc.Config())
	})
	waitBackups(t, svc, func() bool {
		return len(p.snapshots) == 1 && p.snapshots[0].ID == "s2" &&
			p.snapID.Peek() == "s2" && !p.entriesLoad && p.entriesFor == "s2"
	})
}

func TestExplorerSortsCaseInsensitiveTiesDeterministically(t *testing.T) {
	tree := map[string]map[string]explorerItem{
		"": {
			"a": {name: "a", rel: "a"},
			"A": {name: "A", rel: "A"},
			"b": {name: "b", rel: "b"},
		},
	}
	p := NewExplorerPage(nil, nil)
	p.tree = tree
	var first []string
	for i := 0; i < 100; i++ {
		items := p.currentItems()
		got := make([]string, len(items))
		for j, item := range items {
			got[j] = item.name
		}
		if i == 0 {
			first = got
			if strings.Join(first, ",") != "A,a,b" {
				t.Fatalf("order = %v, want [A a b]", first)
			}
			continue
		}
		if strings.Join(got, ",") != strings.Join(first, ",") {
			t.Fatalf("iteration %d order changed: %v vs %v", i, got, first)
		}
	}
}

func TestExplorerOpensDirectory(t *testing.T) {
	cfg := config.Config{
		Repositories: []config.Repository{{
			ID: "r1", Name: "My Source", LocalPath: "/home/olyxz/Vault", Location: "/repo",
		}},
	}
	tree, root := buildExplorerTree(explorerNodes(), "/home/olyxz/Vault", nil, "My Source")
	p := NewExplorerPage(nil, nil)
	p.repoID.Set("r1")
	p.snapshots = []restic.Snapshot{{ID: "s1", ShortID: "abc123", Time: time.Now()}}
	p.snapID.Set("s1")
	p.snapRepo = "r1"
	p.tree = tree
	p.rootName = root
	p.entriesFor = "s1"
	p.openDir("docs")
	tt := ui.NewTester(func() { p.View(cfg) }, 1000, 700)
	assertViewClean(t, tt)
	for _, want := range []string{"docs", "a.txt"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q; texts: %q", want, tt.Texts())
		}
	}
	if tt.HasText("notes.txt") {
		t.Errorf("root file shown inside docs; texts: %q", tt.Texts())
	}
}
