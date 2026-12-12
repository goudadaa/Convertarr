package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestDownloadAndVerify(t *testing.T) {
	payload := []byte("convertarr-binary-payload")
	sum := sha256.Sum256(payload)
	wantHash := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer key123" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dir := t.TempDir()
	p, err := DownloadAndVerify(context.Background(), http.DefaultClient, srv.URL, "key123", dir, wantHash)
	if err != nil {
		t.Fatalf("DownloadAndVerify valid hash failed: %v", err)
	}
	got, err := os.ReadFile(p)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("downloaded content mismatch: %q err=%v", got, err)
	}

	// Mismatched hash must fail and clean up
	if _, err := DownloadAndVerify(context.Background(), http.DefaultClient, srv.URL, "key123", dir, "0000000000000000000000000000000000000000000000000000000000000000"); err == nil {
		t.Fatal("expected error on SHA-256 mismatch")
	}
}

func TestParseChecksums(t *testing.T) {
	raw := `
2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824  controller-linux-amd64
e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855 *node-windows-amd64.exe
invalid line
`
	m := parseChecksums(raw)
	if len(m) != 2 {
		t.Fatalf("expected 2 checksums, got %+v", m)
	}
	if m["node-windows-amd64.exe"] != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatalf("unexpected windows checksum: %+v", m)
	}
}

func TestCleanupOldBinaryPattern(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "node-windows-amd64.exe")
	stale := []string{
		exe + ".new",
		exe + ".old",
		exe + ".old.1234",
		exe + ".old.5678",
	}
	for _, p := range stale {
		if err := os.WriteFile(p, []byte("stale"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Unrelated file must not be touched.
	keep := filepath.Join(dir, "node.json")
	if err := os.WriteFile(keep, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	if ok := cleanupOldBinaryForPath(exe); !ok {
		t.Fatal("expected all stale files to be removed")
	}
	for _, p := range stale {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be deleted, stat err=%v", p, err)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("expected unrelated file %s to remain: %v", keep, err)
	}
}

func TestRestartSelfHelper(t *testing.T) {
	marker := os.Getenv("CONVERTARR_TEST_MARKER")
	if marker == "" {
		return
	}
	val := os.Getenv("CONVERTARR_RESTARTED")
	if err := os.WriteFile(marker, []byte("CONVERTARR_RESTARTED="+val), 0o644); err != nil {
		t.Fatalf("write marker: %v", err)
	}
}

func TestRestartSelfSpawnsDetachedProcess(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-specific detached process spawn test")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "restarted.txt")
	t.Setenv("CONVERTARR_TEST_MARKER", marker)

	if err := RestartSelf(os.Args[0], []string{"-test.run=^TestRestartSelfHelper$"}); err != nil {
		t.Fatalf("RestartSelf failed: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(marker); err == nil {
			if strings.TrimSpace(string(data)) != "CONVERTARR_RESTARTED=1" {
				t.Fatalf("unexpected marker contents: %q", string(data))
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for detached RestartSelf helper to write %s", marker)
}
