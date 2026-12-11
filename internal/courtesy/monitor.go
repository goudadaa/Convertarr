package courtesy

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"convertarr/internal/protocol"
)

// Monitor periodically evaluates courtesy rules (schedule, watchlist processes, fullscreen)
// and invokes OnPause/OnResume on state transitions.
type Monitor struct {
	mu           sync.RWMutex
	rules        protocol.CourtesyRules
	paused       bool
	pauseReason  string
	onPause      func(reason string)
	onResume     func()
	nowFn        func() time.Time
	listProcFn   func() ([]string, error)
	fullscreenFn func() bool
}

// NewMonitor creates a courtesy Monitor with live OS hooks.
func NewMonitor(rules protocol.CourtesyRules, onPause func(reason string), onResume func()) *Monitor {
	return &Monitor{
		rules:        rules,
		onPause:      onPause,
		onResume:     onResume,
		nowFn:        time.Now,
		listProcFn:   ListProcessNames,
		fullscreenFn: IsFullscreenActive,
	}
}

// UpdateRules updates the active courtesy rules and triggers an immediate evaluation.
func (m *Monitor) UpdateRules(rules protocol.CourtesyRules) {
	m.mu.Lock()
	m.rules = rules
	m.mu.Unlock()
	m.EvaluateOnce()
}

// State returns whether courtesy pause is active and the current reason.
func (m *Monitor) State() (paused bool, reason string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.paused, m.pauseReason
}

// EvaluateOnce checks all courtesy rules and triggers OnPause/OnResume when state changes.
func (m *Monitor) EvaluateOnce() {
	m.mu.RLock()
	rules := m.rules
	prevPaused := m.paused
	prevReason := m.pauseReason
	m.mu.RUnlock()

	paused, reason := m.evaluateRules(rules)

	if paused == prevPaused && reason == prevReason {
		return
	}

	m.mu.Lock()
	m.paused = paused
	m.pauseReason = reason
	m.mu.Unlock()

	if paused && !prevPaused {
		if m.onPause != nil {
			m.onPause(reason)
		}
	} else if !paused && prevPaused {
		if m.onResume != nil {
			m.onResume()
		}
	} else if paused && prevPaused && reason != prevReason {
		// Pause reason changed while remaining paused.
		if m.onPause != nil {
			m.onPause(reason)
		}
	}
}

func (m *Monitor) evaluateRules(rules protocol.CourtesyRules) (bool, string) {
	if !IsWithinAllowedWindow(m.nowFn(), rules) {
		return true, fmt.Sprintf("Outside allowed schedule (%02d:00-%02d:00)", normalizeHour(rules.StartHour), normalizeHour(rules.EndHour))
	}

	if len(rules.PauseOnProcesses) > 0 {
		procs, err := m.listProcFn()
		if err == nil {
			if matched := matchProcess(procs, rules.PauseOnProcesses); matched != "" {
				return true, fmt.Sprintf("Process active: %s", matched)
			}
		}
	}

	if rules.PauseWhenFullscreen && m.fullscreenFn() {
		return true, "Fullscreen application detected"
	}

	return false, ""
}

func matchProcess(running []string, watchlist []string) string {
	for _, needleRaw := range watchlist {
		needle := strings.ToLower(strings.TrimSpace(needleRaw))
		if needle == "" {
			continue
		}
		for _, proc := range running {
			if strings.Contains(strings.ToLower(proc), needle) {
				return needleRaw
			}
		}
	}
	return ""
}

// Run starts the 3-second polling loop until ctx is canceled.
func (m *Monitor) Run(ctx context.Context) {
	m.EvaluateOnce()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.EvaluateOnce()
		}
	}
}
