package restic

import (
	"os/exec"
	"time"
)

// cancelWaitDelay is how long Wait waits for I/O after the context is
// cancelled and the process group is killed.
const cancelWaitDelay = 3 * time.Second

// startCommand starts a command and binds it to the platform's process-tree
// cleanup resource, if any.
func startCommand(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	attachProcess(cmd)
	return nil
}

// runCommand starts a command, waits for it and releases its resources.
func runCommand(cmd *exec.Cmd) error {
	if err := startCommand(cmd); err != nil {
		return err
	}
	err := cmd.Wait()
	cleanupCommand(cmd)
	return err
}

// terminateCommand stops a running command, preferring the platform's
// process-tree cancellation configured by configureProcess.
func terminateCommand(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if cmd.Cancel != nil {
		if err := cmd.Cancel(); err == nil {
			return
		}
	}
	_ = cmd.Process.Kill()
}
