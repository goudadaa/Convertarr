//go:build !windows

package courtesy

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// ListProcessNames reads /proc/*/comm and /proc/*/cmdline on Linux/Unix systems.
func ListProcessNames() ([]string, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}

	var names []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		commPath := filepath.Join("/proc", entry.Name(), "comm")
		if b, err := os.ReadFile(commPath); err == nil {
			if name := strings.TrimSpace(string(b)); name != "" {
				names = append(names, name)
			}
		}
		cmdlinePath := filepath.Join("/proc", entry.Name(), "cmdline")
		if b, err := os.ReadFile(cmdlinePath); err == nil && len(b) > 0 {
			cmd := strings.ReplaceAll(string(b), "\x00", " ")
			cmd = strings.TrimSpace(cmd)
			if cmd != "" {
				names = append(names, cmd)
			}
		}
	}
	return names, nil
}

// IsFullscreenActive is a no-op on headless/non-Windows platforms.
func IsFullscreenActive() bool {
	return false
}

// SuspendProcess sends SIGSTOP to the process group (falling back to pid).
func SuspendProcess(pid int) error {
	if pid <= 0 {
		return nil
	}
	if err := syscall.Kill(-pid, syscall.SIGSTOP); err != nil {
		return syscall.Kill(pid, syscall.SIGSTOP)
	}
	return nil
}

// ResumeProcess sends SIGCONT to the process group (falling back to pid).
func ResumeProcess(pid int) error {
	if pid <= 0 {
		return nil
	}
	if err := syscall.Kill(-pid, syscall.SIGCONT); err != nil {
		return syscall.Kill(pid, syscall.SIGCONT)
	}
	return nil
}
