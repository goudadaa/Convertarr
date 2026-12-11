package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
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
