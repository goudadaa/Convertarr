package media

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"convertarr/internal/protocol"
)

// ProgressState accumulates key=value fields emitted by ffmpeg -progress pipe:1.
type ProgressState struct {
	OutTimeUS int64
	FPS       float64
	Speed     float64
	Percent   float64
	ETASec    int
}

// BuildEncodeArgs builds the exact FFmpeg argument list for transcoding a job into MKV.
func BuildEncodeArgs(
	inputPath string,
	outputPath string,
	encoder string,
	tier protocol.QualityTier,
	sm protocol.StreamMap,
	extraArgs string,
) ([]string, error) {
	return BuildEncodeArgsWithDevice(inputPath, outputPath, encoder, tier, sm, extraArgs, DetectDRIRenderDevice())
}

// BuildEncodeArgsWithDevice allows specifying an explicit Linux DRM render device for QSV.
func BuildEncodeArgsWithDevice(
	inputPath string,
	outputPath string,
	encoder string,
	tier protocol.QualityTier,
	sm protocol.StreamMap,
	extraArgs string,
	qsvDevice string,
) ([]string, error) {
	if encoder == "" {
		encoder = "libx265"
	}
	if tier == "" {
		tier = protocol.QualityBalanced
	}

	args := []string{"-hide_banner"}
	if (encoder == "hevc_qsv" || encoder == "av1_qsv") && qsvDevice != "" {
		args = append(args,
			"-init_hw_device", "qsv=hw:"+qsvDevice,
			"-filter_hw_device", "hw",
		)
	}
	args = append(args,
		"-i", inputPath,
		"-map", fmt.Sprintf("0:%d", sm.VideoIndex),
	)

	for _, aIdx := range sm.AudioIndices {
		args = append(args, "-map", fmt.Sprintf("0:%d", aIdx))
	}
	for _, s := range sm.Subtitles {
		args = append(args, "-map", fmt.Sprintf("0:%d", s.Index))
	}

	args = append(args, "-map_metadata", "0", "-map_chapters", "0")

	encArgs, err := encoderPresetArgs(encoder, tier, sm.Is10Bit, qsvDevice)
	if err != nil {
		return nil, err
	}
	args = append(args, encArgs...)

	if sm.ColorPrimaries != "" {
		args = append(args, "-color_primaries", sm.ColorPrimaries)
	}
	if sm.ColorTRC != "" {
		args = append(args, "-color_trc", sm.ColorTRC)
	}
	if sm.ColorSpace != "" {
		args = append(args, "-colorspace", sm.ColorSpace)
	}
	if sm.ColorRange != "" {
		args = append(args, "-color_range", sm.ColorRange)
	}

	if len(sm.AudioIndices) > 0 {
		args = append(args, "-c:a", "copy")
	}

	for i, sub := range sm.Subtitles {
		if strings.EqualFold(sub.Codec, "mov_text") {
			args = append(args, fmt.Sprintf("-c:s:%d", i), "srt")
		} else {
			args = append(args, fmt.Sprintf("-c:s:%d", i), "copy")
		}
	}

	if strings.TrimSpace(extraArgs) != "" {
		extra, err := SplitArgs(extraArgs)
		if err != nil {
			return nil, fmt.Errorf("parse extra_ffmpeg_args: %w", err)
		}
		args = append(args, extra...)
	}

	args = append(args, "-progress", "pipe:1", "-nostats", "-y", outputPath)
	return args, nil
}

func encoderPresetArgs(encoder string, tier protocol.QualityTier, is10Bit bool, qsvDevice string) ([]string, error) {
	switch encoder {
	case "hevc_nvenc":
		var preset, cq string
		switch tier {
		case protocol.QualityHighFidelity:
			preset, cq = "p7", "24"
		case protocol.QualityCompact:
			preset, cq = "p5", "32"
		default:
			preset, cq = "p6", "28"
		}
		args := []string{
			"-c:v", "hevc_nvenc",
			"-preset", preset,
			"-rc", "vbr",
			"-cq", cq,
			"-b:v", "0",
			"-multipass", "fullres",
			"-rc-lookahead", "32",
			"-spatial-aq", "1",
			"-temporal-aq", "1",
			"-b_ref_mode", "middle",
		}
		if is10Bit {
			args = append(args, "-pix_fmt", "p010le", "-profile:v", "main10")
		}
		return args, nil

	case "hevc_qsv":
		var preset, quality string
		switch tier {
		case protocol.QualityHighFidelity:
			preset, quality = "slower", "21"
		case protocol.QualityCompact:
			preset, quality = "faster", "29"
		default:
			preset, quality = "medium", "25"
		}
		var args []string
		if qsvDevice != "" {
			if is10Bit {
				args = append(args, "-vf", "format=p010le,hwupload=extra_hw_frames=64")
			} else {
				args = append(args, "-vf", "format=nv12,hwupload=extra_hw_frames=64")
			}
		}
		args = append(args, "-c:v", "hevc_qsv", "-preset", preset, "-global_quality", quality)
		if is10Bit {
			if qsvDevice == "" {
				args = append(args, "-pix_fmt", "p010le")
			}
			args = append(args, "-profile:v", "main10")
		}
		return args, nil

	case "libx265":
		var preset, crf string
		switch tier {
		case protocol.QualityHighFidelity:
			preset, crf = "slow", "20"
		case protocol.QualityCompact:
			preset, crf = "medium", "28"
		default:
			preset, crf = "slow", "24"
		}
		args := []string{"-c:v", "libx265", "-preset", preset, "-crf", crf}
		if is10Bit {
			args = append(args, "-pix_fmt", "yuv420p10le", "-profile:v", "main10")
		}
		return args, nil

	case "av1_nvenc":
		var preset, cq string
		switch tier {
		case protocol.QualityHighFidelity:
			preset, cq = "p7", "26"
		case protocol.QualityCompact:
			preset, cq = "p5", "35"
		default:
			preset, cq = "p6", "30"
		}
		args := []string{
			"-c:v", "av1_nvenc",
			"-preset", preset,
			"-rc", "vbr",
			"-cq", cq,
			"-b:v", "0",
			"-multipass", "fullres",
			"-rc-lookahead", "32",
			"-spatial-aq", "1",
			"-temporal-aq", "1",
		}
		if is10Bit {
			args = append(args, "-pix_fmt", "p010le")
		}
		return args, nil

	case "av1_qsv":
		var preset, quality string
		switch tier {
		case protocol.QualityHighFidelity:
			preset, quality = "slower", "24"
		case protocol.QualityCompact:
			preset, quality = "faster", "34"
		default:
			preset, quality = "medium", "29"
		}
		var args []string
		if qsvDevice != "" {
			if is10Bit {
				args = append(args, "-vf", "format=p010le,hwupload=extra_hw_frames=64")
			} else {
				args = append(args, "-vf", "format=nv12,hwupload=extra_hw_frames=64")
			}
		}
		args = append(args, "-c:v", "av1_qsv", "-preset", preset, "-global_quality", quality)
		if is10Bit && qsvDevice == "" {
			args = append(args, "-pix_fmt", "p010le")
		}
		return args, nil

	case "libsvtav1":
		var preset, crf string
		switch tier {
		case protocol.QualityHighFidelity:
			preset, crf = "4", "26"
		case protocol.QualityCompact:
			preset, crf = "8", "35"
		default:
			preset, crf = "6", "30"
		}
		args := []string{"-c:v", "libsvtav1", "-preset", preset, "-crf", crf}
		if is10Bit {
			args = append(args, "-pix_fmt", "yuv420p10le")
		}
		return args, nil

	default:
		return nil, fmt.Errorf("unsupported encoder: %q", encoder)
	}
}

// ParseProgressLine updates ProgressState from a single `-progress pipe:1` line.
// Returns true when a progress block ends (`progress=continue` or `progress=end`).
func ParseProgressLine(line string, durationSec float64, state *ProgressState) bool {
	line = strings.TrimSpace(line)
	if line == "" {
		return false
	}
	k, v, ok := strings.Cut(line, "=")
	if !ok {
		return false
	}
	k = strings.TrimSpace(k)
	v = strings.TrimSpace(v)

	switch k {
	case "out_time_us":
		if us, err := strconv.ParseInt(v, 10, 64); err == nil && us >= 0 {
			state.OutTimeUS = us
		}
	case "out_time_ms":
		// FFmpeg's -progress historically reports microseconds under out_time_ms;
		// only use it if out_time_us has not already populated a value.
		if state.OutTimeUS == 0 {
			if us, err := strconv.ParseInt(v, 10, 64); err == nil && us >= 0 {
				state.OutTimeUS = us
			}
		}
	case "out_time":
		if us, ok := parseClockUS(v); ok {
			state.OutTimeUS = us
		}
	case "fps":
		if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 {
			state.FPS = f
		}
	case "speed":
		v = strings.TrimSuffix(v, "x")
		if sp, err := strconv.ParseFloat(v, 64); err == nil && sp > 0 {
			state.Speed = sp
		}
	case "progress":
		if durationSec > 0 && state.OutTimeUS > 0 {
			elapsedSec := float64(state.OutTimeUS) / 1_000_000.0
			pct := (elapsedSec / durationSec) * 100.0
			if pct > 100 {
				pct = 100
			}
			if pct < 0 {
				pct = 0
			}
			state.Percent = pct
			if state.Speed > 0 {
				rem := (durationSec - elapsedSec) / state.Speed
				if rem < 0 {
					rem = 0
				}
				state.ETASec = int(rem + 0.5)
			}
		}
		if v == "end" {
			state.Percent = 100
			state.ETASec = 0
		}
		return true
	}
	return false
}

func parseClockUS(s string) (int64, bool) {
	parts := strings.Split(s, ":")
	if len(parts) != 3 {
		return 0, false
	}
	h, err1 := strconv.ParseFloat(parts[0], 64)
	m, err2 := strconv.ParseFloat(parts[1], 64)
	sec, err3 := strconv.ParseFloat(parts[2], 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, false
	}
	totalSec := h*3600 + m*60 + sec
	if totalSec < 0 {
		return 0, false
	}
	return int64(totalSec * 1_000_000.0), true
}

// SplitArgs parses a CLI flag string into tokens without invoking a shell.
func SplitArgs(input string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inToken := false
	var quote rune

	runes := []rune(input)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if quote != 0 {
			if r == '\\' && quote == '"' && i+1 < len(runes) {
				i++
				cur.WriteRune(runes[i])
				continue
			}
			if r == quote {
				quote = 0
				continue
			}
			cur.WriteRune(r)
			continue
		}

		switch {
		case unicode.IsSpace(r):
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
		case r == '"' || r == '\'':
			quote = r
			inToken = true
		case r == '\\' && i+1 < len(runes):
			i++
			cur.WriteRune(runes[i])
			inToken = true
		default:
			cur.WriteRune(r)
			inToken = true
		}
	}

	if quote != 0 {
		return nil, fmt.Errorf("unterminated quote in extra_ffmpeg_args")
	}
	if inToken {
		args = append(args, cur.String())
	}
	return args, nil
}
