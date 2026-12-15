//go:build windows

package restic

import (
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const createNoWindow = 0x08000000

var (
	jobsMu sync.Mutex
	jobs   = map[*exec.Cmd]windows.Handle{}
)

// configureProcess hides the console window restic would otherwise flash on
// Windows and creates a Job Object so cancellation terminates the whole
// process tree (restic and any ssh children), not just the direct child.
func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	cmd.WaitDelay = cancelWaitDelay

	job, err := windows.CreateJobObject(nil, nil)
	if err == nil {
		info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
			BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
				LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
			},
		}
		if _, err := windows.SetInformationJobObject(
			job,
			windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)),
			uint32(unsafe.Sizeof(info)),
		); err != nil {
			_ = windows.CloseHandle(job)
			job = 0
		}
	}
	if job != 0 {
		jobsMu.Lock()
		jobs[cmd] = job
		jobsMu.Unlock()
	}
	cmd.Cancel = func() error {
		jobsMu.Lock()
		job := jobs[cmd]
		jobsMu.Unlock()
		if job != 0 {
			_ = windows.TerminateJobObject(job, 1)
			return nil
		}
		if cmd.Process == nil {
			return nil
		}
		return cmd.Process.Kill()
	}
}

// attachProcess assigns the started process to its job object. Every child it
// creates inherits the job, so Cancel kills the entire tree.
func attachProcess(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	jobsMu.Lock()
	job := jobs[cmd]
	jobsMu.Unlock()
	if job == 0 {
		return
	}
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(proc)
	_ = windows.AssignProcessToJobObject(job, proc)
}

func cleanupCommand(cmd *exec.Cmd) {
	jobsMu.Lock()
	job := jobs[cmd]
	delete(jobs, cmd)
	jobsMu.Unlock()
	if job != 0 {
		_ = windows.CloseHandle(job)
	}
}
