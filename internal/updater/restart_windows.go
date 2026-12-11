//go:build windows

package updater

import (
	"os/exec"
)

// RestartSelf launches the replaced executable detached so the current Windows process can exit.
func RestartSelf(exePath string, args []string) error {
	cmd := exec.Command(exePath, args...)
	return cmd.Start()
}
