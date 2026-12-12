package media

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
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
	Width            int                `json:"width"`
	Height           int                `json:"height"`
	Channels         int                `json:"channels"`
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
	VideoWidth   int
	VideoHeight  int
	BitrateKbps  int
	DurationSec  float64
	SizeBytes    int64
}

// DetectedEncoders indicates which HEVC and AV1 encoders passed a live synthetic 1-frame encode test.
type DetectedEncoders struct {
	NVENC    bool `json:"nvenc"`
	QSV      bool `json:"qsv"`
	CPU      bool `json:"cpu"`
	AV1NVENC bool `json:"av1_nvenc,omitempty"`
	AV1QSV   bool `json:"av1_qsv,omitempty"`
	AV1CPU   bool `json:"av1_cpu,omitempty"`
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
	hideConsoleWindow(cmd)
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
			summary.VideoWidth = s.Width
			summary.VideoHeight = s.Height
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

// DetectDRIRenderDevice returns the Linux DRM render node for Intel QSV/VAAPI
// (e.g. /dev/dri/renderD128), or "" on non-Linux hosts or when absent.
func DetectDRIRenderDevice() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	if env := strings.TrimSpace(os.Getenv("CONVERTARR_QSV_DEVICE")); env != "" {
		return env
	}
	const preferred = "/dev/dri/renderD128"
	if _, err := os.Stat(preferred); err == nil {
		return preferred
	}
	matches, err := filepath.Glob("/dev/dri/renderD*")
	if err == nil && len(matches) > 0 {
		sort.Strings(matches)
		return matches[0]
	}
	return ""
}

// ProbeEncoders tests HEVC and AV1 encoders with a 1-frame synthetic lavfi encode.
func ProbeEncoders(ctx context.Context) DetectedEncoders {
	return DetectedEncoders{
		NVENC:    testEncoder(ctx, "hevc_nvenc"),
		QSV:      testEncoder(ctx, "hevc_qsv"),
		CPU:      testEncoder(ctx, "libx265"),
		AV1NVENC: testEncoder(ctx, "av1_nvenc"),
		AV1QSV:   testEncoder(ctx, "av1_qsv"),
		AV1CPU:   testEncoder(ctx, "libsvtav1"),
	}
}

func testEncoder(ctx context.Context, encoder string) bool {
	testCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	isQSV := encoder == "hevc_qsv" || encoder == "av1_qsv"
	renderDev := ""
	if isQSV {
		renderDev = DetectDRIRenderDevice()
	}

	var args []string
	if isQSV && renderDev != "" {
		args = append(args,
			"-init_hw_device", "qsv=hw:"+renderDev,
			"-filter_hw_device", "hw",
		)
	}

	args = append(args,
		"-hide_banner", "-loglevel", "error",
		"-f", "lavfi",
		"-i", "color=c=black:s=256x256:d=0.1",
		"-frames:v", "1",
	)

	if isQSV {
		if renderDev != "" {
			args = append(args, "-vf", "format=nv12,hwupload=extra_hw_frames=64")
		} else {
			args = append(args, "-pix_fmt", "nv12")
		}
	}

	args = append(args, "-c:v", encoder, "-f", "null", "-")

	cmd := exec.CommandContext(testCtx, "ffmpeg", args...)
	hideConsoleWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.Join(strings.Fields(stderr.String()), " ")
		if msg == "" {
			msg = err.Error()
		}
		log.Printf("[media] probe %s unavailable: %s", encoder, msg)
		return false
	}
	return true
}
