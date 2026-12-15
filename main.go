package main

import (
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"

	"github.com/bethaniae/backup-daemon/internal/app"
	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/crashlog"
	"github.com/bethaniae/backup-daemon/internal/version"
)

func main() {
	// Native UI on Linux loads Mesa/LLVM for OpenGL, which adds ~50 MB of
	// shared mappings to a small tray app. The CPU renderer draws this
	// window in about a millisecond and keeps idle RSS near 50 MB. Set
	// MYGO_GPU=1 to opt back into OpenGL.
	if runtime.GOOS == "linux" && os.Getenv("MYGO_GPU") == "" {
		_ = os.Setenv("MYGO_GPU", "0")
	}

	dataDirFlag := flag.String("data-dir", "", "use this app-data directory instead of the default")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		if v := mygo.App.Version(); v != "" {
			version.Value = v
			version.Full = v
		}
		fmt.Println(version.Informational())
		return
	}
	if *dataDirFlag != "" {
		if err := os.Setenv(config.DataDirOverride, *dataDirFlag); err != nil {
			fmt.Fprintln(os.Stderr, "set data dir:", err)
			os.Exit(1)
		}
	}

	dir, err := config.DataDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "resolve data dir:", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "create data dir:", err)
		os.Exit(1)
	}

	log, closeLog := setupLogging(dir)
	defer closeLog()
	crashlog.Configure(dir)

	defer func() {
		if r := recover(); r != nil {
			crashlog.Handle(r)
			os.Exit(1)
		}
	}()

	if err := app.Run(log); err != nil {
		log.Error("application exited with an error", "error", err)
		os.Exit(1)
	}
}

// maxAppLogSize caps app.log; when it reaches the cap it is rotated to
// app.log.1 (keeping one previous file) and a fresh app.log is started.
const maxAppLogSize = 5 * 1024 * 1024

func setupLogging(dir string) (*slog.Logger, func()) {
	path := filepath.Join(dir, "app.log")
	rotateLog(path, maxAppLogSize)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		log := slog.New(slog.NewTextHandler(io.Discard, nil))
		slog.SetDefault(log)
		return log, func() {}
	}
	writer := io.MultiWriter(os.Stderr, f)
	log := slog.New(slog.NewTextHandler(writer, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)
	return log, func() { _ = f.Close() }
}

func rotateLog(path string, maxSize int64) {
	if maxSize <= 0 {
		return
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() < maxSize {
		return
	}
	rotated := path + ".1"
	_ = os.Remove(rotated)
	_ = os.Rename(path, rotated)
}
