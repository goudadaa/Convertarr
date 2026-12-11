//go:build !windows

package media

import "os/exec"

func hideConsoleWindow(cmd *exec.Cmd) {}
