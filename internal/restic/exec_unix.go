//go:build !windows

package restic

import (
	"os/exec"
	"syscall"
)

// configureProcess puts restic in its own process group, so cancelling the
// context also stops any child processes restic starts (for example ssh).
func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// Negative pid means the whole process group.
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = cancelWaitDelay
}

// attachProcess has nothing to do on Unix: the process group created by
// configureProcess tracks all descendants, including ssh children.
func attachProcess(*exec.Cmd) {}

func cleanupCommand(*exec.Cmd) {}
