package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"
)

// DownloadAndVerify downloads a binary from url to a temporary file inside destDir,
// optionally verifying its SHA-256 digest against expectedSHA256.
func DownloadAndVerify(
	ctx context.Context,
	client *http.Client,
	url, apiKey, destDir, expectedSHA256 string,
) (string, error) {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("download HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	tmpPath := filepath.Join(destDir, ".update-"+uuid.NewString()+".tmp")
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return "", err
	}

	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, h), resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return "", closeErr
	}
	if n == 0 {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("downloaded update binary is empty")
	}

	if expectedSHA256 != "" {
		actual := hex.EncodeToString(h.Sum(nil))
		if !strings.EqualFold(actual, strings.TrimSpace(expectedSHA256)) {
			_ = os.Remove(tmpPath)
			return "", fmt.Errorf("SHA-256 mismatch: got %s, expected %s", actual, expectedSHA256)
		}
	}

	_ = os.Chmod(tmpPath, 0o755)
	return tmpPath, nil
}

// ApplyBinarySwap atomically replaces the currently running executable with newBinaryPath.
func ApplyBinarySwap(newBinaryPath string) (string, error) {
	exePath, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = resolved
	}

	tmpSameFS := exePath + ".new"
	if err := copyFile(newBinaryPath, tmpSameFS, 0o755); err != nil {
		return "", fmt.Errorf("stage binary next to executable: %w", err)
	}
	_ = os.Remove(newBinaryPath)

	if runtime.GOOS == "windows" {
		oldPath := exePath + ".old"
		_ = os.Remove(oldPath)
		if _, statErr := os.Stat(oldPath); statErr == nil {
			oldPath = fmt.Sprintf("%s.old.%d", exePath, os.Getpid())
			_ = os.Remove(oldPath)
		}
		if err := os.Rename(exePath, oldPath); err != nil {
			_ = os.Remove(tmpSameFS)
			return "", fmt.Errorf("move running windows binary to .old: %w", err)
		}
		if err := os.Rename(tmpSameFS, exePath); err != nil {
			_ = os.Rename(oldPath, exePath)
			_ = os.Remove(tmpSameFS)
			return "", fmt.Errorf("move new windows binary into place: %w", err)
		}
		return exePath, nil
	}

	if err := os.Rename(tmpSameFS, exePath); err != nil {
		_ = os.Remove(tmpSameFS)
		return "", fmt.Errorf("replace unix binary: %w", err)
	}
	return exePath, nil
}

// CleanupOldBinary deletes leftover .old binaries created during Windows self-updates.
func CleanupOldBinary() {
	exePath, err := os.Executable()
	if err != nil {
		return
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = resolved
	}
	if cleanupOldBinaryForPath(exePath) || runtime.GOOS != "windows" {
		return
	}
	// On Windows the exiting parent process may still hold a brief lock on .old; retry asynchronously.
	go func(target string) {
		for _, d := range []time.Duration{
			250 * time.Millisecond,
			500 * time.Millisecond,
			1 * time.Second,
			1 * time.Second,
			2 * time.Second,
			3 * time.Second,
		} {
			time.Sleep(d)
			if cleanupOldBinaryForPath(target) {
				return
			}
		}
	}(exePath)
}

func cleanupOldBinaryForPath(exePath string) bool {
	_ = os.Remove(exePath + ".new")
	allRemoved := true
	candidates := []string{exePath + ".old"}
	if matches, err := filepath.Glob(exePath + ".old.*"); err == nil {
		candidates = append(candidates, matches...)
	}
	for _, p := range candidates {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			allRemoved = false
		}
	}
	return allRemoved
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	_ = os.Remove(dst)
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}
