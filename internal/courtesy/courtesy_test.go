package courtesy

import (
	"testing"
	"time"

	"convertarr/internal/protocol"
)

func TestIsWithinAllowedWindow(t *testing.T) {
	makeTime := func(hour int) time.Time {
		return time.Date(2026, 5, 1, hour, 30, 0, 0, time.Local)
	}

	// Schedule disabled -> always allowed
	if !IsWithinAllowedWindow(makeTime(14), protocol.CourtesyRules{ScheduleEnabled: false, StartHour: 22, EndHour: 7}) {
		t.Fatal("expected disabled schedule to always allow")
	}

	// Same-day window 9..17
	sameDay := protocol.CourtesyRules{ScheduleEnabled: true, StartHour: 9, EndHour: 17}
	if !IsWithinAllowedWindow(makeTime(9), sameDay) {
		t.Fatal("expected 09:30 to be inside 9..17")
	}
	if !IsWithinAllowedWindow(makeTime(16), sameDay) {
		t.Fatal("expected 16:30 to be inside 9..17")
	}
	if IsWithinAllowedWindow(makeTime(17), sameDay) {
		t.Fatal("expected 17:30 to be outside 9..17")
	}
	if IsWithinAllowedWindow(makeTime(8), sameDay) {
		t.Fatal("expected 08:30 to be outside 9..17")
	}

	// Cross-midnight window 22..7
	overnight := protocol.CourtesyRules{ScheduleEnabled: true, StartHour: 22, EndHour: 7}
	if !IsWithinAllowedWindow(makeTime(22), overnight) {
		t.Fatal("expected 22:30 to be inside 22..7")
	}
	if !IsWithinAllowedWindow(makeTime(3), overnight) {
		t.Fatal("expected 03:30 to be inside 22..7")
	}
	if IsWithinAllowedWindow(makeTime(7), overnight) {
		t.Fatal("expected 07:30 to be outside 22..7")
	}
	if IsWithinAllowedWindow(makeTime(14), overnight) {
		t.Fatal("expected 14:30 to be outside 22..7")
	}
}

func TestMonitorPauseAndResumeTransitions(t *testing.T) {
	var events []string
	procs := []string{"explorer.exe", "steamwebhelper.exe"}
	fullscreen := false
	now := time.Date(2026, 5, 1, 23, 0, 0, 0, time.Local)

	rules := protocol.CourtesyRules{
		ScheduleEnabled:     true,
		StartHour:           22,
		EndHour:             7,
		PauseOnProcesses:    []string{"VALORANT", "Steam"},
		PauseWhenFullscreen: true,
	}

	m := NewMonitor(rules,
		func(reason string) { events = append(events, "pause:"+reason) },
		func() { events = append(events, "resume") },
	)
	m.nowFn = func() time.Time { return now }
	m.listProcFn = func() ([]string, error) { return procs, nil }
	m.fullscreenFn = func() bool { return fullscreen }

	// Case-insensitive substring match against "Steam" -> "steamwebhelper.exe"
	m.EvaluateOnce()
	paused, reason := m.State()
	if !paused || reason != "Process active: Steam" {
		t.Fatalf("unexpected state: paused=%v reason=%q", paused, reason)
	}

	// Clear process -> resume
	procs = []string{"explorer.exe"}
	m.EvaluateOnce()
	paused, _ = m.State()
	if paused {
		t.Fatal("expected resume when process cleared")
	}

	// Trigger fullscreen -> pause
	fullscreen = true
	m.EvaluateOnce()
	paused, reason = m.State()
	if !paused || reason != "Fullscreen application detected" {
		t.Fatalf("unexpected fullscreen state: paused=%v reason=%q", paused, reason)
	}

	// Clear fullscreen -> resume
	fullscreen = false
	m.EvaluateOnce()
	if len(events) != 4 {
		t.Fatalf("expected 4 transition events, got %v", events)
	}
}
