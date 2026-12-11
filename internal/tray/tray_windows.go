//go:build windows

package tray

import (
	"context"
	"encoding/binary"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wmDestroy     = 0x0002
	wmCommand     = 0x0111
	wmRButtonUp   = 0x0205
	wmLButtonUp   = 0x0202
	wmLButtonDbl  = 0x0203
	wmApp         = 0x8000
	wmTrayCb      = wmApp + 1
	wmStateUpdate = wmApp + 2
	wmQuitTray    = wmApp + 3

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfSeparator = 0x00000800
	mfChecked   = 0x00000008
	mfGrayed    = 0x00000001

	tpmBottomAlign = 0x0020
	tpmLeftAlign   = 0x0000
	tpmRightButton = 0x0002

	menuStatusID    = 1001
	menuOpenWebID   = 1002
	menuPauseID     = 1003
	menuAutostartID = 1004
	menuViewLogID   = 1005
	menuQuitID      = 1006
)

var (
	kernel32               = windows.NewLazySystemDLL("kernel32.dll")
	procGetModuleHandleW   = kernel32.NewProc("GetModuleHandleW")

	user32                    = windows.NewLazySystemDLL("user32.dll")
	procRegisterClassExW      = user32.NewProc("RegisterClassExW")
	procCreateWindowExW       = user32.NewProc("CreateWindowExW")
	procDefWindowProcW        = user32.NewProc("DefWindowProcW")
	procDestroyWindow         = user32.NewProc("DestroyWindow")
	procPostMessageW          = user32.NewProc("PostMessageW")
	procPostQuitMessage       = user32.NewProc("PostQuitMessage")
	procGetMessageW           = user32.NewProc("GetMessageW")
	procTranslateMessage      = user32.NewProc("TranslateMessage")
	procDispatchMessageW      = user32.NewProc("DispatchMessageW")
	procCreatePopupMenu       = user32.NewProc("CreatePopupMenu")
	procAppendMenuW           = user32.NewProc("AppendMenuW")
	procDestroyMenu           = user32.NewProc("DestroyMenu")
	procTrackPopupMenu        = user32.NewProc("TrackPopupMenu")
	procSetForegroundWindow   = user32.NewProc("SetForegroundWindow")
	procGetCursorPos          = user32.NewProc("GetCursorPos")
	procCreateIconFromResEx   = user32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon           = user32.NewProc("DestroyIcon")

	shell32             = windows.NewLazySystemDLL("shell32.dll")
	procShellNotifyIcon = shell32.NewProc("Shell_NotifyIconW")
)

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type point struct {
	X int32
	Y int32
}

type msgStruct struct {
	HWnd     uintptr
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	Pt       point
	LPrivate uint32
}

type notifyIconDataW struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     uintptr
}

// App manages the Windows system tray icon and context menu on the main thread.
type App struct {
	cb    Callbacks
	mu    sync.RWMutex
	state State
	hwnd  uintptr
	icons map[StatusKind]uintptr
}

func NewApp(initial State, cb Callbacks) *App {
	return &App{
		cb:    cb,
		state: initial,
		icons: make(map[StatusKind]uintptr),
	}
}

func (a *App) UpdateState(s State) {
	a.mu.Lock()
	if s.ControllerURL == "" {
		s.ControllerURL = a.state.ControllerURL
	}
	if s.LogPath == "" {
		s.LogPath = a.state.LogPath
	}
	a.state = s
	hwnd := a.hwnd
	a.mu.Unlock()

	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmStateUpdate, 0, 0)
	}
}

// Run blocks on the Windows message loop until ctx is canceled or Quit is selected.
func (a *App) Run(ctx context.Context) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	a.icons[StatusConnecting] = createCircleIcon(99, 102, 241) // Indigo
	a.icons[StatusOnline] = createCircleIcon(16, 185, 129)     // Emerald
	a.icons[StatusPaused] = createCircleIcon(245, 158, 11)     // Amber
	a.icons[StatusOffline] = createCircleIcon(100, 116, 139)   // Slate
	defer func() {
		for _, h := range a.icons {
			if h != 0 {
				_, _, _ = procDestroyIcon.Call(h)
			}
		}
	}()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsName, _ := syscall.UTF16PtrFromString("ConvertarrTrayWindow")

	wc := wndClassExW{
		CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		LpfnWndProc:   syscall.NewCallback(a.wndProc),
		HInstance:     hInst,
		LpszClassName: clsName,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	winTitle, _ := syscall.UTF16PtrFromString("Convertarr Node")
	hwnd, _, err := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(winTitle)),
		0,
		0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return err
	}

	a.mu.Lock()
	a.hwnd = hwnd
	a.mu.Unlock()

	a.notifyIcon(nimAdd)
	defer a.notifyIcon(nimDelete)

	go func() {
		<-ctx.Done()
		_, _, _ = procPostMessageW.Call(hwnd, wmQuitTray, 0, 0)
	}()

	var m msgStruct
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	return nil
}

func (a *App) wndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmStateUpdate:
		a.notifyIcon(nimModify)
		return 0

	case wmQuitTray:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0

	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0

	case wmTrayCb:
		switch uint32(lParam) {
		case wmRButtonUp, wmLButtonUp:
			a.showMenu(hwnd)
		case wmLButtonDbl:
			a.openController()
		}
		return 0

	case wmCommand:
		switch uint32(wParam & 0xffff) {
		case menuOpenWebID:
			a.openController()
		case menuPauseID:
			if a.cb.OnTogglePause != nil {
				go a.cb.OnTogglePause()
			}
		case menuAutostartID:
			_ = SetAutoStart(!IsAutoStartEnabled())
		case menuViewLogID:
			a.openLogFile()
		case menuQuitID:
			if a.cb.OnQuit != nil {
				a.cb.OnQuit()
			}
			_, _, _ = procDestroyWindow.Call(hwnd)
		}
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func (a *App) notifyIcon(action uint32) {
	a.mu.RLock()
	st := a.state
	hwnd := a.hwnd
	icon := a.icons[st.Kind]
	a.mu.RUnlock()

	if hwnd == 0 {
		return
	}

	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.HWnd = hwnd
	nid.UID = 1
	nid.UFlags = nifMessage | nifIcon | nifTip
	nid.UCallbackMessage = wmTrayCb
	nid.HIcon = icon

	tip := "Convertarr Node"
	if st.Summary != "" {
		tip = "Convertarr: " + st.Summary
	}
	copyUTF16(nid.SzTip[:], tip)

	_, _, _ = procShellNotifyIcon.Call(uintptr(action), uintptr(unsafe.Pointer(&nid)))
}

func (a *App) showMenu(hwnd uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	a.mu.RLock()
	st := a.state
	a.mu.RUnlock()

	statusLabel := st.Summary
	if statusLabel == "" {
		statusLabel = "Starting..."
	}
	appendMenuItem(menu, mfString|mfGrayed, menuStatusID, statusLabel)
	appendMenuItem(menu, mfSeparator, 0, "")

	openFlags := uintptr(mfString)
	if st.ControllerURL == "" {
		openFlags |= mfGrayed
	}
	appendMenuItem(menu, openFlags, menuOpenWebID, "Open Controller Web UI")

	pauseLabel := "Pause Encoding"
	if st.ManualPaused {
		pauseLabel = "Resume Encoding"
	}
	appendMenuItem(menu, mfString, menuPauseID, pauseLabel)

	autoFlags := uintptr(mfString)
	if IsAutoStartEnabled() {
		autoFlags |= mfChecked
	}
	appendMenuItem(menu, autoFlags, menuAutostartID, "Run at Windows Startup")

	logFlags := uintptr(mfString)
	if st.LogPath == "" {
		logFlags |= mfGrayed
	}
	appendMenuItem(menu, logFlags, menuViewLogID, "View Log File")

	appendMenuItem(menu, mfSeparator, 0, "")
	appendMenuItem(menu, mfString, menuQuitID, "Quit Convertarr Node")

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	_, _, _ = procTrackPopupMenu.Call(
		menu,
		tpmBottomAlign|tpmLeftAlign|tpmRightButton,
		uintptr(pt.X),
		uintptr(pt.Y),
		0,
		hwnd,
		0,
	)
}

func (a *App) openController() {
	a.mu.RLock()
	u := a.state.ControllerURL
	a.mu.RUnlock()
	if u != "" {
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
	}
}

func (a *App) openLogFile() {
	a.mu.RLock()
	p := a.state.LogPath
	a.mu.RUnlock()
	if p != "" {
		_ = exec.Command("notepad.exe", p).Start()
	}
}

func appendMenuItem(menu uintptr, flags uintptr, id uintptr, label string) {
	if flags&mfSeparator != 0 {
		_, _, _ = procAppendMenuW.Call(menu, flags, 0, 0)
		return
	}
	ptr, _ := syscall.UTF16PtrFromString(label)
	_, _, _ = procAppendMenuW.Call(menu, flags, id, uintptr(unsafe.Pointer(ptr)))
}

func copyUTF16(dst []uint16, s string) {
	u, _ := syscall.UTF16FromString(s)
	n := len(u)
	if n > len(dst) {
		n = len(dst)
		u[n-1] = 0
	}
	copy(dst, u[:n])
}

// createCircleIcon builds a 16x16 32bpp RGBA DIB icon in memory without external .ico files.
func createCircleIcon(r, g, b uint8) uintptr {
	const w, h = 16, 16
	const headerSize = 40
	const xorSize = w * h * 4
	const andRowBytes = ((w + 31) / 32) * 4
	const andSize = andRowBytes * h

	buf := make([]byte, headerSize+xorSize+andSize)
	binary.LittleEndian.PutUint32(buf[0:4], headerSize)
	binary.LittleEndian.PutUint32(buf[4:8], w)
	binary.LittleEndian.PutUint32(buf[8:12], h*2) // XOR + AND height
	binary.LittleEndian.PutUint16(buf[12:14], 1)  // planes
	binary.LittleEndian.PutUint16(buf[14:16], 32) // 32bpp BGRA
	binary.LittleEndian.PutUint32(buf[20:24], xorSize+andSize)

	// Draw a crisp rounded badge with a white inner play/chevron dot
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx := float64(x) - 7.5
			dy := float64(y) - 7.5
			distSq := dx*dx + dy*dy
			off := headerSize + (y*w+x)*4
			if distSq <= 7.2*7.2 {
				var alpha uint8 = 255
				cr, cg, cb := r, g, b
				// White inner triangle/play mark
				if x >= 5 && x <= 11 && y >= 5 && y <= 10 && (x-5)*2 <= (11-5) {
					// subtle center highlight
					if dx*dx+dy*dy <= 2.4*2.4 {
						cr, cg, cb = 255, 255, 255
					}
				}
				buf[off+0] = cb
				buf[off+1] = cg
				buf[off+2] = cr
				buf[off+3] = alpha
			}
		}
	}

	hIcon, _, _ := procCreateIconFromResEx.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		1,          // TRUE = icon
		0x00030000, // Win32 icon format version
		w,
		h,
		0,
	)
	return hIcon
}
