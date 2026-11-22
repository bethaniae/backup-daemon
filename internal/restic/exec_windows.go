//go:build windows

package restic

import (
	"os/exec"
	"syscall"
)

const createNoWindow = 0x08000000

// configureProcess hides the console window restic would otherwise flash on
// Windows.
func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	cmd.WaitDelay = cancelWaitDelay
}
