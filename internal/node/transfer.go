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

	"convertarr/internal/protocol"
)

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
	switch resp.StatusCode {
	case http.StatusPartialContent:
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

	_, copyErr := io.Copy(out, resp.Body)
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

// UploadResult streams the encoded MKV file to POST /api/jobs/{id}/result.
func UploadResult(
	ctx context.Context,
	client *http.Client,
	baseURL, apiKey string,
	jobID int64,
	outputPath, encoderUsed string,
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

	url := fmt.Sprintf("%s/api/jobs/%d/result", strings.TrimRight(baseURL, "/"), jobID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, f)
	if err != nil {
		return err
	}
	req.ContentLength = st.Size()
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Output-Size", strconv.FormatInt(st.Size(), 10))
	req.Header.Set("X-Encoder-Used", encoderUsed)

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
