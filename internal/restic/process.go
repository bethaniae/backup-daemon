package restic

import (
	"os/exec"
	"time"
)

// cancelWaitDelay is how long Wait waits for I/O after the context is
// cancelled and the process group is killed.
const cancelWaitDelay = 3 * time.Second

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
