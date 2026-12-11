package tray

// StatusKind controls the tray icon color and status indicator.
type StatusKind int

const (
	StatusConnecting StatusKind = iota
	StatusOnline
	StatusPaused
	StatusOffline
)

// State represents the live node summary shown in the system tray tooltip and menu.
type State struct {
	Kind          StatusKind
	Summary       string
	ControllerURL string
	ManualPaused  bool
	LogPath       string
}

// Callbacks connects tray menu actions back to the worker node runtime.
type Callbacks struct {
	OnTogglePause func()
	OnQuit        func()
}
