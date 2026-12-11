package media

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// FFprobeOutput mirrors the JSON structure produced by ffprobe.
type FFprobeOutput struct {
	Format  FFprobeFormat   `json:"format"`
	Streams []FFprobeStream `json:"streams"`
}

type FFprobeFormat struct {
	Filename   string `json:"filename"`
	FormatName string `json:"format_name"`
	Duration   string `json:"duration"`
	Size       string `json:"size"`
	BitRate    string `json:"bit_rate"`
}

type FFprobeDisposition struct {
	Default     int `json:"default"`
	Forced      int `json:"forced"`
	AttachedPic int `json:"attached_pic"`
}

type FFprobeStream struct {
	Index            int                `json:"index"`
	CodecName        string             `json:"codec_name"`
	CodecType        string             `json:"codec_type"`
	PixFmt           string             `json:"pix_fmt"`
	BitsPerRawSample string             `json:"bits_per_raw_sample"`
	ColorPrimaries   string             `json:"color_primaries"`
	ColorTransfer    string             `json:"color_transfer"`
	ColorSpace       string             `json:"color_space"`
	ColorRange       string             `json:"color_range"`
	BitRate          string             `json:"bit_rate"`
	Duration         string             `json:"duration"`
	Disposition      FFprobeDisposition `json:"disposition"`
	Tags             map[string]string  `json:"tags"`
}

// ProbeSummary contains normalized metadata extracted from ffprobe.
type ProbeSummary struct {
	Raw          FFprobeOutput
	VideoCodec   string
	BitrateKbps  int
	DurationSec  float64
	SizeBytes    int64
}

// DetectedEncoders indicates which H.265 encoders passed a live synthetic 1-frame encode test.
type DetectedEncoders struct {
	NVENC bool `json:"nvenc"`
	QSV   bool `json:"qsv"`
	CPU   bool `json:"cpu"`
}

// Probe runs ffprobe on a media file and returns parsed metadata.
func Probe(ctx context.Context, filePath string) (*ProbeSummary, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(probeCtx, "ffprobe",
		"-v", "quiet",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		filePath,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffprobe failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}

	var out FFprobeOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		return nil, fmt.Errorf("parse ffprobe json: %w", err)
	}

	summary := &ProbeSummary{Raw: out}
	if d, err := strconv.ParseFloat(out.Format.Duration, 64); err == nil && d > 0 {
		summary.DurationSec = d
	}
	if sz, err := strconv.ParseInt(out.Format.Size, 10, 64); err == nil && sz > 0 {
		summary.SizeBytes = sz
	}

	var videoBitrateBps int64
	for _, s := range out.Streams {
		if s.CodecType == "video" && s.Disposition.AttachedPic == 0 && summary.VideoCodec == "" {
			summary.VideoCodec = strings.ToLower(s.CodecName)
			if b, err := strconv.ParseInt(s.BitRate, 10, 64); err == nil && b > 0 {
				videoBitrateBps = b
			}
			if summary.DurationSec == 0 {
				if d, err := strconv.ParseFloat(s.Duration, 64); err == nil && d > 0 {
					summary.DurationSec = d
				}
			}
		}
	}

	if videoBitrateBps > 0 {
		summary.BitrateKbps = int(videoBitrateBps / 1000)
	} else if b, err := strconv.ParseInt(out.Format.BitRate, 10, 64); err == nil && b > 0 {
		summary.BitrateKbps = int(b / 1000)
	} else if summary.SizeBytes > 0 && summary.DurationSec > 0 {
		summary.BitrateKbps = int(float64(summary.SizeBytes*8) / summary.DurationSec / 1000)
	}

	return summary, nil
}

// VerifyOutput checks that outputPath is a valid media file containing a video stream
// whose duration is within ±2.0 seconds of expectedDurationSec.
func VerifyOutput(ctx context.Context, outputPath string, expectedDurationSec float64) (*ProbeSummary, error) {
	summary, err := Probe(ctx, outputPath)
	if err != nil {
		return nil, fmt.Errorf("verify output probe: %w", err)
	}
	if summary.VideoCodec == "" {
		return nil, fmt.Errorf("output contains no video stream")
	}
	if expectedDurationSec > 0 {
		if summary.DurationSec <= 0 {
			return nil, fmt.Errorf("output duration missing or zero")
		}
		diff := math.Abs(summary.DurationSec - expectedDurationSec)
		if diff > 2.0 {
			return nil, fmt.Errorf("output duration mismatch: got %.2fs, expected %.2fs (diff %.2fs > 2.0s)",
				summary.DurationSec, expectedDurationSec, diff)
		}
	}
	return summary, nil
}

// ProbeEncoders tests hevc_nvenc, hevc_qsv, and libx265 with a 1-frame synthetic lavfi encode.
func ProbeEncoders(ctx context.Context) DetectedEncoders {
	return DetectedEncoders{
		NVENC: testEncoder(ctx, "hevc_nvenc"),
		QSV:   testEncoder(ctx, "hevc_qsv"),
		CPU:   testEncoder(ctx, "libx265"),
	}
}

func testEncoder(ctx context.Context, encoder string) bool {
	testCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(testCtx, "ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-f", "lavfi",
		"-i", "color=c=black:s=256x256:d=0.1",
		"-frames:v", "1",
		"-c:v", encoder,
		"-f", "null", "-",
	)
	return cmd.Run() == nil
}
