//go:build windows

package updater

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

// RestartSelf launches the replaced executable detached so the current Windows process can exit.
func RestartSelf(exePath string, args []string) error {
	cmd := exec.Command(exePath, args...)
	if cwd, err := os.Getwd(); err != nil || cwd == "" {
		cmd.Dir = filepath.Dir(exePath)
	}
	cmd.Env = append(os.Environ(), "CONVERTARR_RESTARTED=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW,
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}
	return nil
}
