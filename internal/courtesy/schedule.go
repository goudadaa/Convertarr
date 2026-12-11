package courtesy

import (
	"time"

	"convertarr/internal/protocol"
)

// IsWithinAllowedWindow reports whether `now` falls within the configured allowed
// encoding schedule in `now`'s local timezone.
// If ScheduleEnabled is false, encoding is always allowed.
// Supports cross-midnight wrap-around (e.g., StartHour=22, EndHour=7 allows 22:00..06:59).
func IsWithinAllowedWindow(now time.Time, rules protocol.CourtesyRules) bool {
	if !rules.ScheduleEnabled {
		return true
	}
	hour := now.Hour()
	start := normalizeHour(rules.StartHour)
	end := normalizeHour(rules.EndHour)

	if start == end {
		// Equal start/end means 24-hour allowed window.
		return true
	}
	if start < end {
		return hour >= start && hour < end
	}
	// Cross-midnight wrap-around (e.g., 22 -> 7).
	return hour >= start || hour < end
}

func normalizeHour(h int) int {
	h %= 24
	if h < 0 {
		h += 24
	}
	return h
}
