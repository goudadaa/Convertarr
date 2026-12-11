package node

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"convertarr/internal/protocol"
)

func TestResolveMappedPath(t *testing.T) {
	localRoot := t.TempDir()
	mediaFile := filepath.Join(localRoot, "movies", "sample.mp4")
	if err := os.MkdirAll(filepath.Dir(mediaFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mediaFile, []byte("1234567890"), 0o644); err != nil {
		t.Fatal(err)
	}

	mappings := []protocol.PathMapping{
		{ControllerPrefix: "/media", NodePrefix: localRoot},
	}

	got, ok := ResolveMappedPath("/media/movies/sample.mp4", mappings, 10)
	if !ok || got != mediaFile {
		t.Fatalf("expected mapped path %q, got %q (ok=%v)", mediaFile, got, ok)
	}

	// Size mismatch should reject local mapping
	if _, ok := ResolveMappedPath("/media/movies/sample.mp4", mappings, 999); ok {
		t.Fatal("expected size mismatch to reject mapped path")
	}
}

func TestDownloadSourceWithResume(t *testing.T) {
	payload := []byte("0123456789abcdef0123456789abcdef")
	srcDir := t.TempDir()
	srcFile := filepath.Join(srcDir, "source.bin")
	if err := os.WriteFile(srcFile, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.ServeFile(w, r, srcFile)
	}))
	defer srv.Close()

	scratchJobDir := filepath.Join(t.TempDir(), "1")
	if err := os.MkdirAll(scratchJobDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Pre-populate partial file with first 10 bytes
	if err := os.WriteFile(filepath.Join(scratchJobDir, "input.part"), payload[:10], 0o644); err != nil {
		t.Fatal(err)
	}

	gotPath, err := DownloadSource(context.Background(), http.DefaultClient, srv.URL, "test-key", 1, scratchJobDir, int64(len(payload)))
	if err != nil {
		t.Fatalf("DownloadSource resume: %v", err)
	}
	got, err := os.ReadFile(gotPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Fatalf("expected resumed payload %q, got %q", payload, got)
	}
}

func TestDownloadAndUploadWithProgress(t *testing.T) {
	payload := bytes.Repeat([]byte("abcd1234"), 1024) // 8KB
	srcDir := t.TempDir()
	srcFile := filepath.Join(srcDir, "source.bin")
	if err := os.WriteFile(srcFile, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	var uploaded []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.ServeFile(w, r, srcFile)
			return
		}
		b, _ := io.ReadAll(r.Body)
		uploaded = b
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	scratchJobDir := filepath.Join(t.TempDir(), "2")
	var dlEvents []TransferProgress
	inPath, err := DownloadSourceWithProgress(context.Background(), http.DefaultClient, srv.URL, "k", 2, scratchJobDir, int64(len(payload)), func(p TransferProgress) {
		dlEvents = append(dlEvents, p)
	})
	if err != nil {
		t.Fatalf("DownloadSourceWithProgress: %v", err)
	}
	if len(dlEvents) < 2 || dlEvents[len(dlEvents)-1].BytesDone != int64(len(payload)) || dlEvents[len(dlEvents)-1].Percent != 100 {
		t.Fatalf("expected download progress reaching 100%% (%d bytes), got %+v", len(payload), dlEvents)
	}

	var ulEvents []TransferProgress
	if err := UploadResultWithProgress(context.Background(), http.DefaultClient, srv.URL, "k", 2, inPath, "hevc_qsv", func(p TransferProgress) {
		ulEvents = append(ulEvents, p)
	}); err != nil {
		t.Fatalf("UploadResultWithProgress: %v", err)
	}
	if len(ulEvents) < 2 || ulEvents[len(ulEvents)-1].BytesDone != int64(len(payload)) || ulEvents[len(ulEvents)-1].Percent != 100 {
		t.Fatalf("expected upload progress reaching 100%% (%d bytes), got %+v", len(payload), ulEvents)
	}
	if !bytes.Equal(uploaded, payload) {
		t.Fatal("uploaded bytes mismatch")
	}
}

func TestMeasureScratchStorage(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "10")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "output.mkv"), make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	st := MeasureScratchStorage(dir)
	if st == nil || st.TotalBytes <= 0 || st.FreeBytes <= 0 {
		t.Fatalf("expected valid disk stats, got %+v", st)
	}
	if st.ScratchUsedBytes != 4096 {
		t.Fatalf("expected ScratchUsedBytes=4096, got %d", st.ScratchUsedBytes)
	}
}
