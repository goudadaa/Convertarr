//go:build windows

package courtesy

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	processSuspendResume   = 0x0800
	monitorDefaultNearest  = 2
)

var (
	ntdll                 = windows.NewLazySystemDLL("ntdll.dll")
	procNtSuspendProcess  = ntdll.NewProc("NtSuspendProcess")
	procNtResumeProcess   = ntdll.NewProc("NtResumeProcess")

	user32                = windows.NewLazySystemDLL("user32.dll")
	procGetForegroundWin  = user32.NewProc("GetForegroundWindow")
	procGetWindowRect     = user32.NewProc("GetWindowRect")
	procMonitorFromWindow = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW   = user32.NewProc("GetMonitorInfoW")
	procGetClassNameW     = user32.NewProc("GetClassNameW")
	procGetShellWindow    = user32.NewProc("GetShellWindow")
	procGetDesktopWindow  = user32.NewProc("GetDesktopWindow")
)

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type winMonitorInfo struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
}

// ListProcessNames returns the executable names of running Windows processes.
func ListProcessNames() ([]string, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("CreateToolhelp32Snapshot: %w", err)
	}
	defer windows.CloseHandle(snap)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))

	if err := windows.Process32First(snap, &entry); err != nil {
		return nil, fmt.Errorf("Process32First: %w", err)
	}

	var names []string
	for {
		names = append(names, windows.UTF16ToString(entry.ExeFile[:]))
		if err := windows.Process32Next(snap, &entry); err != nil {
			if err == windows.ERROR_NO_MORE_FILES {
				break
			}
			return names, err
		}
	}
	return names, nil
}

// IsFullscreenActive reports whether a non-shell foreground window covers >=99% of its monitor.
func IsFullscreenActive() bool {
	hwnd, _, _ := procGetForegroundWin.Call()
	if hwnd == 0 {
		return false
	}
	shellHwnd, _, _ := procGetShellWindow.Call()
	desktopHwnd, _, _ := procGetDesktopWindow.Call()
	if hwnd == shellHwnd || hwnd == desktopHwnd {
		return false
	}

	var clsBuf [128]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&clsBuf[0])), uintptr(len(clsBuf)))
	if n > 0 {
		cls := syscall.UTF16ToString(clsBuf[:n])
		switch cls {
		case "Progman", "WorkerW", "Shell_TrayWnd", "Shell_SecondaryTrayWnd":
			return false
		}
	}

	var wRect winRect
	ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wRect)))
	if ok == 0 {
		return false
	}

	hMon, _, _ := procMonitorFromWindow.Call(hwnd, monitorDefaultNearest)
	if hMon == 0 {
		return false
	}

	var mInfo winMonitorInfo
	mInfo.CbSize = uint32(unsafe.Sizeof(mInfo))
	ok, _, _ = procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mInfo)))
	if ok == 0 {
		return false
	}

	monW := mInfo.RcMonitor.Right - mInfo.RcMonitor.Left
	monH := mInfo.RcMonitor.Bottom - mInfo.RcMonitor.Top
	if monW <= 0 || monH <= 0 {
		return false
	}

	winW := wRect.Right - wRect.Left
	winH := wRect.Bottom - wRect.Top
	if winW <= 0 || winH <= 0 {
		return false
	}

	// Check >= 99% coverage of monitor dimensions and window aligned near monitor bounds.
	coversWidth := float64(winW) >= float64(monW)*0.99
	coversHeight := float64(winH) >= float64(monH)*0.99
	return coversWidth && coversHeight &&
		wRect.Left <= mInfo.RcMonitor.Left+2 &&
		wRect.Top <= mInfo.RcMonitor.Top+2
}

// SuspendProcess suspends all threads of the given process ID via NtSuspendProcess.
func SuspendProcess(pid int) error {
	if pid <= 0 {
		return nil
	}
	h, err := windows.OpenProcess(processSuspendResume, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("OpenProcess(%d): %w", pid, err)
	}
	defer windows.CloseHandle(h)

	status, _, _ := procNtSuspendProcess.Call(uintptr(h))
	if status != 0 {
		return fmt.Errorf("NtSuspendProcess(%d): NTSTATUS 0x%x", pid, status)
	}
	return nil
}

// ResumeProcess resumes all threads of the given process ID via NtResumeProcess.
func ResumeProcess(pid int) error {
	if pid <= 0 {
		return nil
	}
	h, err := windows.OpenProcess(processSuspendResume, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("OpenProcess(%d): %w", pid, err)
	}
	defer windows.CloseHandle(h)

	status, _, _ := procNtResumeProcess.Call(uintptr(h))
	if status != 0 {
		return fmt.Errorf("NtResumeProcess(%d): NTSTATUS 0x%x", pid, status)
	}
	return nil
}
