// Package crashlog writes recovered panics with a timestamp and stack trace
// to crash.log. It is used by main and by background goroutine wrappers so a
// panic anywhere in the app leaves a diagnostic file before the process exits.
package crashlog

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"time"
)

var (
	mu   sync.Mutex
	path string
)

// Configure sets the app-data directory whose crash.log receives panics.
func Configure(dir string) {
	mu.Lock()
	if dir == "" {
		path = ""
	} else {
		path = filepath.Join(dir, "crash.log")
	}
	mu.Unlock()
}

// ConfigurePath sets the exact crash.log path.
func ConfigurePath(p string) {
	mu.Lock()
	path = p
	mu.Unlock()
}

// Format renders one crash record with timestamp, panic value and stack.
func Format(recovered any, now time.Time) []byte {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "[%s] panic: %v\n%s\n", now.Format(time.RFC3339), recovered, debug.Stack())
	return buf.Bytes()
}

// WriteTo appends a crash record to p and syncs it before returning.
func WriteTo(p string, recovered any) error {
	if p == "" {
		return fmt.Errorf("crash log path is not configured")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(Format(recovered, time.Now())); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// Handle records a panic to the configured crash.log and logs it. Writing is
// synchronous so the record is on disk before a caller exits the process.
func Handle(recovered any) {
	mu.Lock()
	p := path
	mu.Unlock()
	err := WriteTo(p, recovered)
	attrs := []any{"panic", recovered}
	if err != nil {
		attrs = append(attrs, "crash_log_error", err)
	}
	slog.Error("recovered panic", attrs...)
}

// Recover is intended to be deferred in a goroutine entry point.
func Recover() {
	if r := recover(); r != nil {
		Handle(r)
	}
}

// Guard runs fn and records any panic instead of letting it terminate the
// process without a crash.log entry.
func Guard(fn func()) {
	defer Recover()
	fn()
}

// Go starts a goroutine whose panics are recorded in crash.log.
func Go(fn func()) {
	go Guard(fn)
}
