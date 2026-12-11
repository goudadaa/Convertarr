//go:build !windows

package tray

import "context"

// App is a no-op on non-Windows platforms.
type App struct{}

func NewApp(initial State, cb Callbacks) *App {
	return &App{}
}

func (a *App) UpdateState(s State) {}

func (a *App) Run(ctx context.Context) error {
	<-ctx.Done()
	return nil
}
