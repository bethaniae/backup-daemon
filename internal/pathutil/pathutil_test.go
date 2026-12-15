package pathutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExpandHomeAndAbsolute(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	got, err := ExpandHome("  ~/data  ")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "data"); got != want {
		t.Errorf("ExpandHome = %q, want %q", got, want)
	}

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	got, err = Absolute("  relative/folder ")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(cwd, "relative", "folder"); got != want {
		t.Errorf("Absolute = %q, want %q", got, want)
	}

	if _, err := ExpandHome("~other/file"); err == nil {
		t.Error("unsupported ~user path should be rejected")
	}
}

func TestBinaryNormalization(t *testing.T) {
	if got, err := Binary("  restic  "); err != nil || got != "restic" {
		t.Errorf("Binary(restic) = %q, %v", got, err)
	}
	if got, err := Binary("   "); err != nil || got != "restic" {
		t.Errorf("Binary(empty) = %q, %v", got, err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	got, err := Binary(" ~/bin/restic ")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "bin", "restic"); got != want {
		t.Errorf("Binary(~) = %q, want %q", got, want)
	}
	cwd, _ := os.Getwd()
	got, err = Binary("./bin/restic")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(cwd, "bin", "restic"); got != want {
		t.Errorf("Binary(relative) = %q, want %q", got, want)
	}
}

func TestRequireDirAndFile(t *testing.T) {
	dir := t.TempDir()
	got, err := RequireDir(" "+dir+" ", "local folder")
	if err != nil || got != dir {
		t.Fatalf("RequireDir = %q, %v", got, err)
	}
	if _, err := RequireDir(filepath.Join(dir, "missing"), "local folder"); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("missing dir error = %v", err)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RequireDir(file, "local folder"); err == nil || !strings.Contains(err.Error(), "not a folder") {
		t.Errorf("file as dir error = %v", err)
	}
	if got, err := RequireFile(file, "CA certificate"); err != nil || got != file {
		t.Fatalf("RequireFile = %q, %v", got, err)
	}
	if got, err := RequireFile("  ", "CA certificate"); err != nil || got != "" {
		t.Fatalf("empty RequireFile = %q, %v", got, err)
	}
	if _, err := RequireFile(dir, "CA certificate"); err == nil {
		t.Error("folder accepted as CA file")
	}
}
