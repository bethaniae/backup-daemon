//go:build integration

package restic

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestIntegrationLocalRepository exercises the wrapper against the real
// restic binary and a temporary local repository. Run with:
//
//	go test -tags=integration ./internal/restic -run TestIntegration -v
func TestIntegrationLocalRepository(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("restic is not installed")
	}
	dir := t.TempDir()
	repoPath := filepath.Join(dir, "repo")
	dataPath := filepath.Join(dir, "data")
	if err := os.MkdirAll(dataPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataPath, "hello.txt"), []byte("hello backup\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataPath, "skip.tmp"), []byte("ignore me\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	svc := New("restic", filepath.Join(dir, "cache"))
	repo := Repository{Location: repoPath, Password: "integration-pw", LocalPath: dataPath}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	initResult, err := svc.Init(ctx, repo)
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	if !initResult.Success || initResult.AlreadyExists {
		t.Fatalf("init result = %+v", initResult)
	}

	again, err := svc.Init(ctx, repo)
	if err != nil {
		t.Fatalf("second init: %v", err)
	}
	if !again.AlreadyExists {
		t.Fatalf("second init overwrote or recreated the repository: %+v", again)
	}

	result, err := svc.Backup(ctx, repo, BackupJob{LocalPath: dataPath, Excludes: []string{"*.tmp"}, Tags: []string{"integration"}}, func(p Progress) {})
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	if result.BytesAdded <= 0 {
		t.Errorf("bytes added = %d", result.BytesAdded)
	}

	snaps, err := svc.Snapshots(ctx, repo)
	if err != nil {
		t.Fatalf("snapshots: %v", err)
	}
	if len(snaps) != 1 {
		t.Fatalf("snapshots = %d, want 1", len(snaps))
	}
	if len(snaps[0].Tags) != 1 || snaps[0].Tags[0] != "integration" {
		t.Errorf("tags = %v", snaps[0].Tags)
	}

	contents, err := svc.ListContents(ctx, repo, snaps[0].ID)
	if err != nil {
		t.Fatalf("ls: %v", err)
	}
	found := false
	for _, p := range contents {
		if filepath.Base(p) == "hello.txt" {
			found = true
		}
		if filepath.Base(p) == "skip.tmp" {
			t.Errorf("excluded file was backed up: %s", p)
		}
	}
	if !found {
		t.Errorf("hello.txt not in contents: %v", contents)
	}

	target := filepath.Join(dir, "restore")
	if err := svc.Restore(ctx, repo, snaps[0].ID, target, nil); err != nil {
		t.Fatalf("restore: %v", err)
	}
	restored := filepath.Join(target, dataPath, "hello.txt")
	if _, err := os.Stat(restored); err != nil {
		t.Fatalf("restored file: %v", err)
	}

	if err := svc.Check(ctx, repo, nil); err != nil {
		t.Fatalf("check: %v", err)
	}
}

// TestIntegrationRESTRepository checks the rest: backend against a running
// rest-server. Set BM_REST_URL to its base URL, e.g.
//
//	BM_REST_URL=http://127.0.0.1:18080 go test -tags=integration ./internal/restic -run REST
func TestIntegrationRESTRepository(t *testing.T) {
	base := os.Getenv("BM_REST_URL")
	if base == "" {
		t.Skip("BM_REST_URL is not set")
	}
	dir := t.TempDir()
	dataPath := filepath.Join(dir, "data")
	if err := os.MkdirAll(dataPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataPath, "rest.txt"), []byte("over rest\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	repoName := "integration-" + time.Now().UTC().Format("20060102-150405")
	repo := Repository{
		Location:     "rest:" + strings.TrimRight(base, "/") + "/" + repoName + "/",
		Password:     "rest-integration-pw",
		LocalPath:    dataPath,
		RESTUsername: os.Getenv("BM_REST_USER"),
		RESTPassword: os.Getenv("BM_REST_PASSWORD"),
	}
	svc := New("restic", filepath.Join(dir, "cache"))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if _, err := svc.Init(ctx, repo); err != nil {
		t.Fatalf("init over REST: %v", err)
	}
	if _, err := svc.Backup(ctx, repo, BackupJob{LocalPath: dataPath, Tags: []string{"rest"}}, nil); err != nil {
		t.Fatalf("backup over REST: %v", err)
	}
	snaps, err := svc.Snapshots(ctx, repo)
	if err != nil {
		t.Fatalf("snapshots over REST: %v", err)
	}
	if len(snaps) != 1 {
		t.Fatalf("snapshots = %d", len(snaps))
	}
}
