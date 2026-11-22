package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// AppDirName is the directory the C# app used under the platform's local
// application-data directory.
const AppDirName = "BackupManager"

// DataDirOverride is an environment hook used to rehearse migrations
// without touching real data.
const DataDirOverride = "BM_DATA_DIR"

// DataDir returns the app's data directory. It matches the C# app:
//
//	Windows: %LOCALAPPDATA%\BackupManager
//	Linux:   ${XDG_DATA_HOME:-~/.local/share}/BackupManager
//
// BM_DATA_DIR overrides both, for tests and migration rehearsals.
func DataDir() (string, error) {
	if dir := strings.TrimSpace(os.Getenv(DataDirOverride)); dir != "" {
		return dir, nil
	}
	home, _ := os.UserHomeDir()
	return ResolveDataDir(runtime.GOOS, os.Getenv, home), nil
}

// ResolveDataDir computes the data directory for a GOOS. It is split out so
// path behavior is testable without changing the host OS.
func ResolveDataDir(goos string, getenv func(string) string, home string) string {
	if dir := strings.TrimSpace(getenv(DataDirOverride)); dir != "" {
		return dir
	}
	switch goos {
	case "windows":
		if dir := strings.TrimSpace(getenv("LOCALAPPDATA")); dir != "" {
			return filepath.Join(dir, AppDirName)
		}
		if dir := strings.TrimSpace(getenv("APPDATA")); dir != "" {
			return filepath.Join(dir, AppDirName)
		}
		return filepath.Join(home, "AppData", "Local", AppDirName)
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", AppDirName)
	default:
		if dir := strings.TrimSpace(getenv("XDG_DATA_HOME")); dir != "" {
			return filepath.Join(dir, AppDirName)
		}
		return filepath.Join(home, ".local", "share", AppDirName)
	}
}

// Paths are the files this app keeps beside the existing config.
type Paths struct {
	Dir         string
	Config      string
	Backup      string
	Log         string
	CrashLog    string
	ResticCache string
}

// ForDir returns the app's paths under dir.
func ForDir(dir string) Paths {
	return Paths{
		Dir:         dir,
		Config:      filepath.Join(dir, "config.json"),
		Backup:      filepath.Join(dir, "config.pre-go.json"),
		Log:         filepath.Join(dir, "app.log"),
		CrashLog:    filepath.Join(dir, "crash.log"),
		ResticCache: filepath.Join(dir, "restic-cache"),
	}
}

// corruptName names a config that could not be read.
func corruptName(dir string, now time.Time) string {
	return filepath.Join(dir, "config.corrupt-"+now.UTC().Format("20060102-150405")+".json")
}
