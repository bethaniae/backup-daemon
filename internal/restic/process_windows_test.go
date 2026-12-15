//go:build windows

package restic

import (
	"os/exec"
	"testing"
	"time"
)

func TestCancelTerminatesWindowsProcessTree(t *testing.T) {
	cmd := exec.Command("cmd.exe", "/c", "ping", "-n", "30", "127.0.0.1")
	configureProcess(cmd)
	if err := startCommand(cmd); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Cancel(); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
		cleanupCommand(cmd)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("command did not terminate after cancellation")
	}
}
