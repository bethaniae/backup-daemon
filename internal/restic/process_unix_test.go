//go:build !windows

package restic

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCancelTerminatesChildProcessTree(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	script := filepath.Join(dir, "restic")
	body := "#!/bin/sh\nsleep 30 &\necho $! > \"$PIDFILE\"\nwait\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	svc := New(script, filepath.Join(dir, "cache"))
	svc.ParentEnv = append(os.Environ(), "PIDFILE="+pidFile)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- svc.Dump(ctx, Repository{Location: "/repo"}, "snap", "/a.txt", io.Discard)
	}()

	deadline := time.Now().Add(5 * time.Second)
	var pid int
	for {
		data, err := os.ReadFile(pidFile)
		if err == nil && len(bytes.TrimSpace(data)) > 0 {
			pid, err = strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				t.Fatalf("parse child pid %q: %v", data, err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for child pid")
		}
		time.Sleep(5 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Dump err = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Dump did not return after cancellation")
	}

	deadline = time.Now().Add(2 * time.Second)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("child process %d survived cancellation (kill err=%v)", pid, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
