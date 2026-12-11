//go:build windows

package node

import (
	"os/exec"
	"syscall"
)

const createNoWindow = 0x08000000

func setProcessGroup(cmd *exec.Cmd) {
	// Windows uses NtSuspendProcess on the FFmpeg PID directly; prevent a console popup when invoked from a GUI/tray app.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}
