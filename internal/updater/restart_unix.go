//go:build !windows

package updater

import (
	"os"
	"syscall"
)

// RestartSelf lets systemd restart the service if running under systemd,
// otherwise replaces the current process in-place via execve.
func RestartSelf(exePath string, args []string) error {
	if os.Getenv("INVOCATION_ID") != "" {
		// Systemd Restart=always will launch the newly swapped binary cleanly after exit(0).
		return nil
	}
	argv := append([]string{exePath}, args...)
	return syscall.Exec(exePath, argv, append(os.Environ(), "CONVERTARR_RESTARTED=1"))
}
