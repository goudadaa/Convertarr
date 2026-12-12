package node

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"convertarr/internal/protocol"
)

// TransferProgress describes live byte progress, speed, and ETA during HTTP download/upload.
type TransferProgress struct {
	BytesDone   int64
	TotalBytes  int64
	Percent     float64
	BytesPerSec float64
	ETASec      int
}

// ProgressFunc receives throttled TransferProgress updates.
type ProgressFunc func(TransferProgress)

type progressReader struct {
	r          io.Reader
	baseBytes  int64
	totalBytes int64
	readBytes  int64
	started    time.Time
	lastEmit   time.Time
	onProgress ProgressFunc
}

func (pr *progressReader) Read(p []byte) (int, error) {
	n, err := pr.r.Read(p)
	if n > 0 {
		pr.readBytes += int64(n)
	}
	now := time.Now()
	if pr.onProgress != nil && (n > 0 && now.Sub(pr.lastEmit) >= 300*time.Millisecond || err == io.EOF) {
		pr.lastEmit = now
		pr.onProgress(pr.snapshot(now))
	}
	return n, err
}

func (pr *progressReader) snapshot(now time.Time) TransferProgress {
	done := pr.baseBytes + pr.readBytes
	total := pr.totalBytes
	var pct float64
	if total > 0 {
		pct = (float64(done) / float64(total)) * 100.0
		if pct > 100 {
			pct = 100
		}
		if pct < 0 {
			pct = 0
		}
	}
	var speed float64
	if elapsed := now.Sub(pr.started).Seconds(); elapsed > 0.05 && pr.readBytes > 0 {
		speed = float64(pr.readBytes) / elapsed
	}
	var eta int
	if total > done && speed > 0 {
		eta = int(float64(total-done)/speed + 0.5)
	}
	return TransferProgress{
		BytesDone:   done,
		TotalBytes:  total,
		Percent:     pct,
		BytesPerSec: speed,
		ETASec:      eta,
	}
}

// ResolveMappedPath checks if any configured PathMapping translates controllerFullPath
// to a locally readable file whose byte size matches expectedSize.
func ResolveMappedPath(controllerFullPath string, mappings []protocol.PathMapping, expectedSize int64) (string, bool) {
	if controllerFullPath == "" || len(mappings) == 0 {
		return "", false
	}

	normCtrlPath := strings.ReplaceAll(controllerFullPath, "\\", "/")
	for _, m := range mappings {
		ctrlPrefix := strings.TrimRight(strings.ReplaceAll(m.ControllerPrefix, "\\", "/"), "/")
		if ctrlPrefix == "" || m.NodePrefix == "" {
			continue
		}

		matched := false
		var rest string
		if runtime.GOOS == "windows" {
			if strings.EqualFold(normCtrlPath, ctrlPrefix) {
				matched = true
			} else if len(normCtrlPath) > len(ctrlPrefix) &&
				strings.EqualFold(normCtrlPath[:len(ctrlPrefix)], ctrlPrefix) &&
				normCtrlPath[len(ctrlPrefix)] == '/' {
				matched = true
				rest = normCtrlPath[len(ctrlPrefix)+1:]
			}
		} else {
			if normCtrlPath == ctrlPrefix {
				matched = true
			} else if strings.HasPrefix(normCtrlPath, ctrlPrefix+"/") {
				matched = true
				rest = normCtrlPath[len(ctrlPrefix)+1:]
			}
		}
		if !matched {
			continue
		}

		localPath := filepath.Join(m.NodePrefix, filepath.FromSlash(rest))
		info, err := os.Stat(localPath)
		if err != nil || info.IsDir() {
			continue
		}
		if expectedSize > 0 && info.Size() != expectedSize {
			continue
		}
		f, err := os.Open(localPath)
		if err != nil {
			continue
		}
		_ = f.Close()
		return localPath, true
	}
	return "", false
}

// DownloadSource downloads a job's source file into <scratchJobDir>/input with HTTP Range resume.
func DownloadSource(
	ctx context.Context,
	client *http.Client,
	baseURL, apiKey string,
	jobID int64,
	scratchJobDir string,
	expectedSize int64,
) (string, error) {
	return DownloadSourceWithProgress(ctx, client, baseURL, apiKey, jobID, scratchJobDir, expectedSize, nil)
}

// DownloadSourceWithProgress downloads a job's source file with HTTP Range resume and progress callbacks.
func DownloadSourceWithProgress(
	ctx context.Context,
	client *http.Client,
	baseURL, apiKey string,
	jobID int64,
	scratchJobDir string,
	expectedSize int64,
	onProgress ProgressFunc,
) (string, error) {
	if err := os.MkdirAll(scratchJobDir, 0o755); err != nil {
		return "", err
	}

	finalPath := filepath.Join(scratchJobDir, "input")
	if info, err := os.Stat(finalPath); err == nil && (expectedSize == 0 || info.Size() == expectedSize) {
		return finalPath, nil
	}

	partPath := filepath.Join(scratchJobDir, "input.part")
	var existing int64
	if info, err := os.Stat(partPath); err == nil {
		existing = info.Size()
		if expectedSize > 0 && existing > expectedSize {
			_ = os.Remove(partPath)
			existing = 0
		}
	}

	url := fmt.Sprintf("%s/api/jobs/%d/source", strings.TrimRight(baseURL, "/"), jobID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	if existing > 0 && (expectedSize == 0 || existing < expectedSize) {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", existing))
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && expectedSize > 0 && existing == expectedSize {
		if err := os.Rename(partPath, finalPath); err != nil {
			return "", err
		}
		return finalPath, nil
	}

	var out *os.File
	baseBytes := int64(0)
	switch resp.StatusCode {
	case http.StatusPartialContent:
		baseBytes = existing
		out, err = os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	case http.StatusOK:
		out, err = os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	default:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("download source HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if err != nil {
		return "", err
	}

	totalBytes := expectedSize
	if totalBytes <= 0 && resp.ContentLength > 0 {
		totalBytes = baseBytes + resp.ContentLength
	}

	var src io.Reader = resp.Body
	if onProgress != nil {
		pr := &progressReader{
			r:          resp.Body,
			baseBytes:  baseBytes,
			totalBytes: totalBytes,
			started:    time.Now(),
			lastEmit:   time.Now(),
			onProgress: onProgress,
		}
		onProgress(pr.snapshot(pr.started))
		src = pr
	}

	_, copyErr := io.Copy(out, src)
	closeErr := out.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}

	info, err := os.Stat(partPath)
	if err != nil {
		return "", err
	}
	if expectedSize > 0 && info.Size() != expectedSize {
		return "", fmt.Errorf("downloaded byte mismatch: got %d, expected %d", info.Size(), expectedSize)
	}
	_ = os.Remove(finalPath)
	if err := os.Rename(partPath, finalPath); err != nil {
		return "", err
	}
	return finalPath, nil
}

// UploadTelemetry carries per-attempt transfer, encode, and FPS timing headers.
type UploadTelemetry struct {
	NodeID      string
	DownloadSec float64
	EncodeSec   float64
	AvgFPS      float64
}

// UploadResult streams the encoded MKV file to POST /api/jobs/{id}/result.
func UploadResult(
	ctx context.Context,
	client *http.Client,
	baseURL, apiKey string,
	jobID int64,
	outputPath, encoderUsed string,
) error {
	return UploadResultWithTelemetry(ctx, client, baseURL, apiKey, jobID, outputPath, encoderUsed, UploadTelemetry{}, nil)
}

// UploadResultWithProgress streams the encoded MKV file with live upload progress callbacks.
func UploadResultWithProgress(
	ctx context.Context,
	client *http.Client,
	baseURL, apiKey string,
	jobID int64,
	outputPath, encoderUsed string,
	onProgress ProgressFunc,
) error {
	return UploadResultWithTelemetry(ctx, client, baseURL, apiKey, jobID, outputPath, encoderUsed, UploadTelemetry{}, onProgress)
}

// UploadResultWithTelemetry streams the encoded MKV file with progress callbacks and performance telemetry headers.
func UploadResultWithTelemetry(
	ctx context.Context,
	client *http.Client,
	baseURL, apiKey string,
	jobID int64,
	outputPath, encoderUsed string,
	telemetry UploadTelemetry,
	onProgress ProgressFunc,
) error {
	f, err := os.Open(outputPath)
	if err != nil {
		return err
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return err
	}

	var bodyReader io.Reader = f
	if onProgress != nil {
		pr := &progressReader{
			r:          f,
			totalBytes: st.Size(),
			started:    time.Now(),
			lastEmit:   time.Now(),
			onProgress: onProgress,
		}
		onProgress(pr.snapshot(pr.started))
		bodyReader = pr
	}

	url := fmt.Sprintf("%s/api/jobs/%d/result", strings.TrimRight(baseURL, "/"), jobID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bodyReader)
	if err != nil {
		return err
	}
	req.ContentLength = st.Size()
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Output-Size", strconv.FormatInt(st.Size(), 10))
	req.Header.Set("X-Encoder-Used", encoderUsed)
	if telemetry.NodeID != "" {
		req.Header.Set("X-Node-ID", telemetry.NodeID)
	}
	if telemetry.DownloadSec > 0 {
		req.Header.Set("X-Download-Sec", strconv.FormatFloat(telemetry.DownloadSec, 'f', 2, 64))
	}
	if telemetry.EncodeSec > 0 {
		req.Header.Set("X-Encode-Sec", strconv.FormatFloat(telemetry.EncodeSec, 'f', 2, 64))
	}
	if telemetry.AvgFPS > 0 {
		req.Header.Set("X-Avg-FPS", strconv.FormatFloat(telemetry.AvgFPS, 'f', 2, 64))
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("upload result HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}
