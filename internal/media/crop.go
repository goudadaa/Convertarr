package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"time"
)

// CropRect describes an FFmpeg crop=W:H:X:Y region.
type CropRect struct {
	W int
	H int
	X int
	Y int
}

var cropDetectRegex = regexp.MustCompile(`crop=(\d+):(\d+):(\d+):(\d+)`)

// ParseCropDetectOutput extracts all crop=W:H:X:Y entries from FFmpeg cropdetect stderr logs.
func ParseCropDetectOutput(stderr string) []CropRect {
	matches := cropDetectRegex.FindAllStringSubmatch(stderr, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([]CropRect, 0, len(matches))
	for _, m := range matches {
		w, errW := strconv.Atoi(m[1])
		h, errH := strconv.Atoi(m[2])
		x, errX := strconv.Atoi(m[3])
		y, errY := strconv.Atoi(m[4])
		if errW != nil || errH != nil || errX != nil || errY != nil {
			continue
		}
		if w <= 0 || h <= 0 || x < 0 || y < 0 {
			continue
		}
		out = append(out, CropRect{W: w, H: h, X: x, Y: y})
	}
	return out
}

// ComputeSafeCrop computes an even-aligned union bounding box across valid cropdetect samples
// so variable-aspect-ratio (e.g. IMAX) scenes preserve full picture, returning "" when no
// meaningful crop should be applied.
func ComputeSafeCrop(srcW, srcH int, samples []CropRect) string {
	if srcW <= 0 || srcH <= 0 || len(samples) == 0 {
		return ""
	}

	minX, minY := srcW, srcH
	maxRight, maxBottom := 0, 0
	validCount := 0

	for _, s := range samples {
		// Discard degenerate dark/title-card readings under half the frame size or out of bounds.
		if s.W < srcW/2 || s.H < srcH/2 || s.X < 0 || s.Y < 0 || s.X+s.W > srcW || s.Y+s.H > srcH {
			continue
		}
		validCount++
		if s.X < minX {
			minX = s.X
		}
		if s.Y < minY {
			minY = s.Y
		}
		if s.X+s.W > maxRight {
			maxRight = s.X + s.W
		}
		if s.Y+s.H > maxBottom {
			maxBottom = s.Y + s.H
		}
	}

	if validCount == 0 {
		return ""
	}

	// Align offsets down to even and outer edges up to even (4:2:0 / 10-bit hardware safe).
	x := minX &^ 1
	y := minY &^ 1
	right := (maxRight + 1) &^ 1
	if right > srcW {
		right = srcW &^ 1
	}
	bottom := (maxBottom + 1) &^ 1
	if bottom > srcH {
		bottom = srcH &^ 1
	}

	w := (right - x) &^ 1
	h := (bottom - y) &^ 1

	if w <= 0 || h <= 0 || x < 0 || y < 0 || x+w > srcW || y+h > srcH {
		return ""
	}
	// Require meaningful black bars (>= 16px removed on at least one axis).
	if (srcW-w) < 16 && (srcH-h) < 16 {
		return ""
	}
	// Never over-crop more than 40% of either axis.
	if w < srcW*60/100 || h < srcH*60/100 {
		return ""
	}
	return fmt.Sprintf("crop=%d:%d:%d:%d", w, h, x, y)
}

// DetectCrop samples multiple points across inputPath using FFmpeg's cropdetect filter
// and returns a safe FFmpeg crop=W:H:X:Y filter expression, or "" when no crop is needed.
func DetectCrop(ctx context.Context, inputPath string, durationSec float64, srcW, srcH int) (string, error) {
	if srcW <= 0 || srcH <= 0 || durationSec <= 0 {
		summary, err := Probe(ctx, inputPath)
		if err != nil {
			return "", err
		}
		if srcW <= 0 {
			srcW = summary.VideoWidth
		}
		if srcH <= 0 {
			srcH = summary.VideoHeight
		}
		if durationSec <= 0 {
			durationSec = summary.DurationSec
		}
	}
	if srcW <= 0 || srcH <= 0 {
		return "", nil
	}

	var timestamps []float64
	switch {
	case durationSec >= 30:
		for _, frac := range []float64{0.15, 0.30, 0.50, 0.70, 0.85} {
			timestamps = append(timestamps, durationSec*frac)
		}
	case durationSec >= 4:
		timestamps = []float64{durationSec * 0.25, durationSec * 0.65}
	default:
		timestamps = []float64{0}
	}

	var allSamples []CropRect
	var lastErr error
	succeeded := 0

	for _, ts := range timestamps {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		sampleCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		args := []string{"-hide_banner"}
		if ts > 0 {
			args = append(args, "-ss", fmt.Sprintf("%.2f", ts))
		}
		args = append(args,
			"-i", inputPath,
			"-t", "1.5",
			"-frames:v", "24",
			"-vf", "cropdetect=limit=24:round=2:reset=0",
			"-an", "-sn", "-dn",
			"-f", "null", "-",
		)

		cmd := exec.CommandContext(sampleCtx, "ffmpeg", args...)
		hideConsoleWindow(cmd)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		cancel()

		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err != nil {
			lastErr = err
			// Some streams may still emit cropdetect lines before a seek/EOF error.
			if parsed := ParseCropDetectOutput(stderr.String()); len(parsed) > 0 {
				allSamples = append(allSamples, parsed...)
				succeeded++
			}
			continue
		}
		succeeded++
		allSamples = append(allSamples, ParseCropDetectOutput(stderr.String())...)
	}

	if succeeded == 0 && lastErr != nil && !errors.Is(lastErr, context.Canceled) {
		return "", lastErr
	}
	return ComputeSafeCrop(srcW, srcH, allSamples), nil
}
