//go:build windows

package node

import "os/exec"

func setProcessGroup(cmd *exec.Cmd) {
	// Windows uses NtSuspendProcess on the FFmpeg PID directly.
}
