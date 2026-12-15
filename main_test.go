package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRotateLogCapsSize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, []byte("old log contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	rotateLog(path, 5)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("active log still exists after rotation: %v", err)
	}
	data, err := os.ReadFile(path + ".1")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "old log contents" {
		t.Errorf("rotated contents = %q", data)
	}
	// A second rotation replaces app.log.1 instead of accumulating files.
	if err := os.WriteFile(path, []byte("new log contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	rotateLog(path, 5)
	data, _ = os.ReadFile(path + ".1")
	if string(data) != "new log contents" {
		t.Errorf("rotated contents after second rotation = %q", data)
	}
}

func TestRotateLogKeepsSmallFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, []byte("small"), 0o600); err != nil {
		t.Fatal(err)
	}
	rotateLog(path, 1024)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("small log was rotated away: %v", err)
	}
	if _, err := os.Stat(path + ".1"); !os.IsNotExist(err) {
		t.Errorf("unexpected rotated file: %v", err)
	}
}
