package pages

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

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
	for _, want := range []string{"Explorer", "My Source", "Vault", "docs", "notes.txt", "Open", "Download…", "2.0 KiB"} {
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
