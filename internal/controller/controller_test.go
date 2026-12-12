package controller

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"convertarr/internal/database"
	"convertarr/internal/discovery"
	"convertarr/internal/protocol"
	"convertarr/internal/scanner"

	"github.com/gorilla/websocket"
)

func TestCommitModesAndRangeAPI(t *testing.T) {
	db, err := database.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repo := database.NewRepository(db)
	hub := NewHub(repo)
	sc := scanner.NewScanner(repo, hub)
	srv := NewServer(repo, hub, sc, "secret-key", "ui-pass")

	srcDir := t.TempDir()
	mirrorDir := t.TempDir()
	archiveDir := t.TempDir()

	// Helper to test each commit mode
	testMode := func(mode protocol.OutputMode, rel string, dest, arch string) {
		t.Helper()
		srcFile := filepath.Join(srcDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(srcFile), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(srcFile, []byte("original-source-bytes-0123456789"), 0o644); err != nil {
			t.Fatal(err)
		}

		lib := &protocol.Library{
			Name:            string(mode),
			SourcePath:      srcDir,
			OutputMode:      mode,
			DestinationPath: dest,
			ArchivePath:     arch,
			Enabled:         true,
		}
		if err := repo.CreateLibrary(lib); err != nil {
			t.Fatal(err)
		}

		job, err := repo.UpsertScannedJob(&protocol.Job{
			LibraryID:          lib.ID,
			RelativePath:       rel,
			OutputRelativePath: scanner.ReplaceExtWithMKV(rel),
			SourceSizeBytes:    32,
			SourceMtime:        100,
			Status:             protocol.JobStatusPending,
		})
		if err != nil {
			t.Fatal(err)
		}

		payload := []byte("encoded-mkv-bytes")
		res, err := CommitTranscode(job, lib, bytes.NewReader(payload), int64(len(payload)))
		if err != nil {
			t.Fatalf("CommitTranscode(%s): %v", mode, err)
		}
		if _, err := repo.CompleteJob(job.ID, res.OutputSizeBytes, res.OutputRelPath, res.OutputMtime, "libx265"); err != nil {
			t.Fatalf("CompleteJob(%s): %v", mode, err)
		}
		if res.OutputSizeBytes != int64(len(payload)) {
			t.Fatalf("expected size %d, got %d", len(payload), res.OutputSizeBytes)
		}

		switch mode {
		case protocol.OutputModeOverwrite:
			if _, err := os.Stat(srcFile); !os.IsNotExist(err) {
				t.Fatalf("expected original .mp4 removed in overwrite mode")
			}
			if _, err := os.Stat(filepath.Join(srcDir, filepath.FromSlash(res.OutputRelPath))); err != nil {
				t.Fatalf("expected new .mkv in source dir: %v", err)
			}
		case protocol.OutputModeMirror:
			if _, err := os.Stat(srcFile); err != nil {
				t.Fatalf("expected original kept in mirror mode")
			}
			if _, err := os.Stat(filepath.Join(mirrorDir, filepath.FromSlash(res.OutputRelPath))); err != nil {
				t.Fatalf("expected .mkv in mirror dir: %v", err)
			}
		case protocol.OutputModeArchive:
			if _, err := os.Stat(srcFile); !os.IsNotExist(err) {
				t.Fatalf("expected original moved out of source dir in archive mode")
			}
			if _, err := os.Stat(filepath.Join(archiveDir, filepath.FromSlash(rel))); err != nil {
				t.Fatalf("expected original in archive dir: %v", err)
			}
			if _, err := os.Stat(filepath.Join(srcDir, filepath.FromSlash(res.OutputRelPath))); err != nil {
				t.Fatalf("expected .mkv in source dir in archive mode: %v", err)
			}
		}
	}

	testMode(protocol.OutputModeOverwrite, "ov/movie.mp4", "", "")
	testMode(protocol.OutputModeMirror, "mi/movie.mp4", mirrorDir, "")
	testMode(protocol.OutputModeArchive, "ar/movie.mp4", "", archiveDir)

	// Test API Auth & HTTP Range source download
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Unauthenticated UI call should return 401 when uiPassword is set
	resp, err := http.Get(ts.URL + "/api/libraries")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without login, got %d", resp.StatusCode)
	}

	// Node bearer auth on /api/nodes/node-x/claim without node registered -> 404
	req, _ := http.NewRequest("POST", ts.URL+"/api/nodes/node-x/claim", strings.NewReader(`{"encoder":"libx265"}`))
	req.Header.Set("Authorization", "Bearer secret-key")
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unregistered node claim, got %d", resp2.StatusCode)
	}

	// Register node, create pending job, claim and test HTTP Range download
	if _, err := repo.UpsertNodeRegistration("node-x", "worker", "linux", "amd64", protocol.Capabilities{CPU: true}); err != nil {
		t.Fatal(err)
	}
	lib := &protocol.Library{Name: "RangeLib", SourcePath: srcDir, OutputMode: protocol.OutputModeOverwrite, Enabled: true}
	if err := repo.CreateLibrary(lib); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "range.mp4"), []byte("0123456789abcdef"), 0o644); err != nil {
		t.Fatal(err)
	}
	job, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID:          lib.ID,
		RelativePath:       "range.mp4",
		OutputRelativePath: "range.mkv",
		SourceSizeBytes:    16,
		Status:             protocol.JobStatusPending,
	})
	if err != nil {
		t.Fatal(err)
	}

	reqClaim, _ := http.NewRequest("POST", ts.URL+"/api/nodes/node-x/claim", strings.NewReader(`{"encoder":"libx265"}`))
	reqClaim.Header.Set("Authorization", "Bearer secret-key")
	respClaim, err := http.DefaultClient.Do(reqClaim)
	if err != nil {
		t.Fatal(err)
	}
	var cr protocol.ClaimResponse
	if err := json.NewDecoder(respClaim.Body).Decode(&cr); err != nil {
		t.Fatal(err)
	}
	respClaim.Body.Close()
	if cr.Job.ID != job.ID {
		t.Fatalf("expected claimed job %d, got %d", job.ID, cr.Job.ID)
	}

	// Range download bytes=4-9 -> "456789"
	reqRange, _ := http.NewRequest("GET", fmt.Sprintf("%s/api/jobs/%d/source", ts.URL, job.ID), nil)
	reqRange.Header.Set("Authorization", "Bearer secret-key")
	reqRange.Header.Set("Range", "bytes=4-9")
	respRange, err := http.DefaultClient.Do(reqRange)
	if err != nil {
		t.Fatal(err)
	}
	defer respRange.Body.Close()
	if respRange.StatusCode != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content, got %d", respRange.StatusCode)
	}
	buf := make([]byte, 16)
	n, _ := respRange.Body.Read(buf)
	if string(buf[:n]) != "456789" {
		t.Fatalf("expected '456789', got %q", string(buf[:n]))
	}
}

func TestPairingLifecycleAndBootstrap(t *testing.T) {
	db, err := database.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repo := database.NewRepository(db)
	hub := NewHub(repo)
	sc := scanner.NewScanner(repo, hub)
	srv := NewServer(repo, hub, sc, "pair-secret-123", "ui-pass")
	srv.SetOnboardingOptions("http://192.168.1.50:8090", 8091, "")

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Unauthenticated node sends pairing request
	pairBody := `{"node_id":"node-pair-1","name":"LivingRoom","os":"windows","arch":"amd64","capabilities":{"nvenc":true,"cpu":true}}`
	resp, err := http.Post(ts.URL+"/api/pair/request", "application/json", strings.NewReader(pairBody))
	if err != nil {
		t.Fatal(err)
	}
	var pr protocol.PairResponse
	if err := json.NewDecoder(resp.Body).Decode(&pr); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if pr.PairID == "" || pr.Code == "" {
		t.Fatalf("expected pair_id and code, got %+v", pr)
	}

	// 2. Poll before approval -> pending
	respPoll, err := http.Get(fmt.Sprintf("%s/api/pair/status/%s?node_id=node-pair-1", ts.URL, pr.PairID))
	if err != nil {
		t.Fatal(err)
	}
	var st protocol.PairStatusResponse
	_ = json.NewDecoder(respPoll.Body).Decode(&st)
	respPoll.Body.Close()
	if st.Status != "pending" || st.APIKey != "" {
		t.Fatalf("expected pending without key, got %+v", st)
	}

	// 3. UI approves (using Bearer auth in test)
	appReq, _ := http.NewRequest("POST", fmt.Sprintf("%s/api/pair/%s/approve", ts.URL, pr.PairID), nil)
	appReq.Header.Set("Authorization", "Bearer pair-secret-123")
	appResp, err := http.DefaultClient.Do(appReq)
	if err != nil {
		t.Fatal(err)
	}
	appResp.Body.Close()
	if appResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on approve, got %d", appResp.StatusCode)
	}

	// 4. First poll after approval -> approved with API key
	respPoll2, err := http.Get(fmt.Sprintf("%s/api/pair/status/%s?node_id=node-pair-1", ts.URL, pr.PairID))
	if err != nil {
		t.Fatal(err)
	}
	var st2 protocol.PairStatusResponse
	_ = json.NewDecoder(respPoll2.Body).Decode(&st2)
	respPoll2.Body.Close()
	if st2.Status != "approved" || st2.APIKey != "pair-secret-123" {
		t.Fatalf("expected approved with api key, got %+v", st2)
	}

	// 5. Second poll after key delivered -> expired (one-time delivery)
	respPoll3, err := http.Get(fmt.Sprintf("%s/api/pair/status/%s?node_id=node-pair-1", ts.URL, pr.PairID))
	if err != nil {
		t.Fatal(err)
	}
	var st3 protocol.PairStatusResponse
	_ = json.NewDecoder(respPoll3.Body).Decode(&st3)
	respPoll3.Body.Close()
	if st3.Status != "expired" || st3.APIKey != "" {
		t.Fatalf("expected expired after one-time delivery, got %+v", st3)
	}

	// 6. Test bootstrap endpoints with ?api_key= query auth
	for _, ep := range []struct {
		path string
		want string
	}{
		{"/api/bootstrap/node.json?api_key=pair-secret-123", `"controller_url": "http://192.168.1.50:8090"`},
		{"/api/bootstrap/windows.ps1?api_key=pair-secret-123", `node-windows-amd64.exe`},
		{"/api/bootstrap/linux.sh?api_key=pair-secret-123", `jellyfin-ffmpeg7`},
		{"/api/bootstrap/linux.sh?api_key=pair-secret-123", `LIBVA_DRIVER_NAME=iHD`},
	} {
		r, err := http.Get(ts.URL + ep.path)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.StatusCode != http.StatusOK || !strings.Contains(string(b), ep.want) {
			t.Fatalf("bootstrap %s failed (HTTP %d): %s", ep.path, r.StatusCode, string(b))
		}
	}
}

func TestBrowseFS(t *testing.T) {
	db, err := database.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repo := database.NewRepository(db)
	hub := NewHub(repo)
	sc := scanner.NewScanner(repo, hub)
	srv := NewServer(repo, hub, sc, "fs-secret", "")

	root := t.TempDir()
	for _, sub := range []string{"Zebra", "alpha", ".hidden"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "file.mkv"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/fs/browse?path=" + url.QueryEscape(root))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	var out BrowseFSResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.CurrentPath != filepath.Clean(root) {
		t.Fatalf("expected current_path %q, got %q", filepath.Clean(root), out.CurrentPath)
	}
	if len(out.Entries) != 2 || out.Entries[0].Name != "alpha" || out.Entries[1].Name != "Zebra" {
		t.Fatalf("expected sorted subdirectories [alpha, Zebra], got %+v", out.Entries)
	}
}

func TestUpdateManagerAndNodeHashComparison(t *testing.T) {
	db, err := database.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repo := database.NewRepository(db)
	hub := NewHub(repo)
	sc := scanner.NewScanner(repo, hub)
	binDir := t.TempDir()
	nodeBin := filepath.Join(binDir, "node-linux-amd64")
	if err := os.WriteFile(nodeBin, []byte("new-node-binary-v2"), 0o755); err != nil {
		t.Fatal(err)
	}

	srv := NewServer(repo, hub, sc, "upd-secret", "")
	um := NewUpdateManager(repo, hub, "", binDir)
	srv.SetUpdateManager(um)
	srv.SetOnboardingOptions("http://127.0.0.1:8090", 8091, binDir)

	if !um.AutoUpdateNodes() {
		t.Fatal("expected AutoUpdateNodes default true")
	}

	outdatedNode := &protocol.Node{
		ID:           "n-lin",
		OS:           "linux",
		Status:       protocol.NodeStatusOnline,
		BinarySHA256: "0000000000000000000000000000000000000000000000000000000000000000",
	}
	needs, expected := um.NodeNeedsUpdate(outdatedNode)
	if !needs || expected == "" {
		t.Fatalf("expected outdated node to need update, got needs=%v sha=%q", needs, expected)
	}

	// Matching hash should not trigger update
	upToDateNode := &protocol.Node{
		ID:           "n-lin",
		OS:           "linux",
		Status:       protocol.NodeStatusOnline,
		BinarySHA256: expected,
	}
	if needs2, _ := um.NodeNeedsUpdate(upToDateNode); needs2 {
		t.Fatal("expected matching hash node not to need update")
	}

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/updates/settings", strings.NewReader(`{"auto_update_nodes":false}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on PUT /api/updates/settings, got %d", resp.StatusCode)
	}
	if um.AutoUpdateNodes() {
		t.Fatal("expected AutoUpdateNodes false after toggle")
	}
}

func TestEffectiveBaseURL(t *testing.T) {
	s := &Server{}

	// 1. Non-loopback request Host overrides stale loopback lanURL
	s.SetOnboardingOptions("http://127.0.0.1:8090", 8091, "")
	req := httptest.NewRequest(http.MethodGet, "http://192.168.1.77:8090/api/settings", nil)
	if got := s.effectiveBaseURL(req); got != "http://192.168.1.77:8090" {
		t.Fatalf("expected request host to win over loopback lanURL, got %q", got)
	}

	// 2. Non-loopback request Host overrides Docker bridge lanURL
	s.SetOnboardingOptions("http://172.17.0.2:8090", 8091, "")
	if got := s.effectiveBaseURL(req); got != "http://192.168.1.77:8090" {
		t.Fatalf("expected request host to win over Docker bridge lanURL, got %q", got)
	}

	// 3. Loopback request Host uses non-loopback lanURL
	s.SetOnboardingOptions("http://192.168.1.50:8090", 8091, "")
	reqLocal := httptest.NewRequest(http.MethodGet, "http://localhost:8090/api/settings", nil)
	if got := s.effectiveBaseURL(reqLocal); got != "http://192.168.1.50:8090" {
		t.Fatalf("expected non-loopback lanURL for localhost request, got %q", got)
	}

	// 4. Reverse proxy X-Forwarded-Proto + X-Forwarded-Host
	s.SetOnboardingOptions("http://127.0.0.1:8090", 8091, "")
	reqProxy := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8090/api/settings", nil)
	reqProxy.Header.Set("X-Forwarded-Proto", "https")
	reqProxy.Header.Set("X-Forwarded-Host", "convertarr.home.arpa")
	if got := s.effectiveBaseURL(reqProxy); got != "https://convertarr.home.arpa" {
		t.Fatalf("expected forwarded https origin, got %q", got)
	}

	// 5. Loopback request Host + loopback lanURL re-detects LAN IP and preserves port 9090
	s.SetOnboardingOptions("http://127.0.0.1:9090", 8091, "")
	reqLocal9090 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9090/api/settings", nil)
	got := s.effectiveBaseURL(reqLocal9090)
	detected := discovery.DetectLANIP()
	want := "http://" + detected + ":9090"
	if got != want {
		t.Fatalf("expected %q when re-detecting with port 9090, got %q", want, got)
	}
}

func TestClusterAndNodePauseLifecycle(t *testing.T) {
	db, err := database.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repo := database.NewRepository(db)
	hub := NewHub(repo)
	sc := scanner.NewScanner(repo, hub)
	srv := NewServer(repo, hub, sc, "pause-secret", "")
	defer srv.pauseMgr.Stop()

	srcDir := t.TempDir()
	lib := &protocol.Library{
		Name:              "Movies",
		SourcePath:        srcDir,
		OutputMode:        protocol.OutputModeOverwrite,
		QualityTier:       protocol.QualityBalanced,
		MinSavingsPercent: 10.0,
		KeepLanguages:     []string{"eng"},
		Enabled:           true,
	}
	if err := repo.CreateLibrary(lib); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"movie1.mkv", "movie2.mkv"} {
		if err := os.WriteFile(filepath.Join(srcDir, rel), make([]byte, 2048), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.UpsertScannedJob(&protocol.Job{
			LibraryID:       lib.ID,
			RelativePath:    rel,
			SourceSizeBytes: 2048,
			SourceCodec:     "h264",
			StreamMap:       protocol.StreamMap{VideoIndex: 0},
			Status:          protocol.JobStatusPending,
		}); err != nil {
			t.Fatal(err)
		}
	}

	for _, nid := range []string{"n1", "n2"} {
		if _, err := repo.UpsertNodeRegistration(nid, "Node-"+nid, "linux", "amd64", protocol.Capabilities{CPU: true, MaxConcurrentCPU: 1}); err != nil {
			t.Fatal(err)
		}
	}

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	claimFor := func(nodeID string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/nodes/%s/claim", ts.URL, nodeID), strings.NewReader(`{"encoder":"libx265"}`))
		req.Header.Set("Authorization", "Bearer pause-secret")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}

	// 1. Enable timed cluster pause via HTTP API
	putReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/cluster/pause", strings.NewReader(`{"paused":true,"duration_minutes":60}`))
	putReq.Header.Set("Content-Type", "application/json")
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil {
		t.Fatal(err)
	}
	var cp protocol.ClusterPauseState
	_ = json.NewDecoder(putResp.Body).Decode(&cp)
	putResp.Body.Close()
	if putResp.StatusCode != http.StatusOK || !cp.Paused || cp.ResumeAt == nil {
		t.Fatalf("unexpected PUT /api/cluster/pause response (HTTP %d): %+v", putResp.StatusCode, cp)
	}

	// 2. Verify SQLite persistence across a fresh PauseManager
	reloaded := NewPauseManager(repo, nil)
	defer reloaded.Stop()
	reloadedState := reloaded.ClusterState()
	if !reloadedState.Paused || reloadedState.ResumeAt == nil {
		t.Fatalf("expected persisted paused state after reload, got %+v", reloadedState)
	}

	// 3. Global pause blocks claim requests (204 No Content)
	if code := claimFor("n1"); code != http.StatusNoContent {
		t.Fatalf("expected 204 during global pause, got %d", code)
	}

	// 4. Short auto-resume timer clears global pause automatically
	if _, err := srv.pauseMgr.SetClusterPause(true, 40*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		r, err := http.Get(ts.URL + "/api/cluster/pause")
		if err != nil {
			t.Fatal(err)
		}
		var st protocol.ClusterPauseState
		_ = json.NewDecoder(r.Body).Decode(&st)
		r.Body.Close()
		if !st.Paused {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if srv.pauseMgr.ClusterState().Paused {
		t.Fatal("expected cluster pause to auto-resume after short timer")
	}

	// 5. Per-node pause blocks only n1 while allowing n2 to claim
	pReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/nodes/n1/pause", strings.NewReader(`{"paused":true}`))
	pReq.Header.Set("Content-Type", "application/json")
	pResp, err := http.DefaultClient.Do(pReq)
	if err != nil {
		t.Fatal(err)
	}
	var pausedNode protocol.Node
	_ = json.NewDecoder(pResp.Body).Decode(&pausedNode)
	pResp.Body.Close()
	if pResp.StatusCode != http.StatusOK || !pausedNode.ManualPaused {
		t.Fatalf("expected 200 with manual_paused=true, got %d %+v", pResp.StatusCode, pausedNode)
	}

	if code := claimFor("n1"); code != http.StatusNoContent {
		t.Fatalf("expected 204 for paused node n1, got %d", code)
	}
	if code := claimFor("n2"); code != http.StatusOK {
		t.Fatalf("expected 200 for unpaused node n2, got %d", code)
	}

	// 6. Resuming n1 allows it to claim the remaining job
	uReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/nodes/n1/pause", strings.NewReader(`{"paused":false}`))
	uReq.Header.Set("Content-Type", "application/json")
	uResp, err := http.DefaultClient.Do(uReq)
	if err != nil {
		t.Fatal(err)
	}
	var resumedNode protocol.Node
	_ = json.NewDecoder(uResp.Body).Decode(&resumedNode)
	uResp.Body.Close()
	if uResp.StatusCode != http.StatusOK || resumedNode.ManualPaused {
		t.Fatalf("expected 200 with manual_paused=false, got %d %+v", uResp.StatusCode, resumedNode)
	}
	if code := claimFor("n1"); code != http.StatusOK {
		t.Fatalf("expected 200 after resuming n1, got %d", code)
	}
}

func TestQueueOrderEndpoint(t *testing.T) {
	db, err := database.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repo := database.NewRepository(db)
	hub := NewHub(repo)
	sc := scanner.NewScanner(repo, hub)
	srv := NewServer(repo, hub, sc, "order-secret", "")
	defer srv.pauseMgr.Stop()

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Default is fifo
	r, err := http.Get(ts.URL + "/api/queue/order")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Order protocol.QueueSortOrder `json:"order"`
	}
	_ = json.NewDecoder(r.Body).Decode(&got)
	r.Body.Close()
	if got.Order != protocol.QueueOrderFIFO {
		t.Fatalf("expected default queue order fifo, got %q", got.Order)
	}

	// Update to largest
	putReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/queue/order", strings.NewReader(`{"order":"largest"}`))
	putReq.Header.Set("Content-Type", "application/json")
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = json.NewDecoder(putResp.Body).Decode(&got)
	putResp.Body.Close()
	if putResp.StatusCode != http.StatusOK || got.Order != protocol.QueueOrderLargest {
		t.Fatalf("expected 200 and largest, got %d %+v", putResp.StatusCode, got)
	}

	// Invalid value returns 400
	badReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/queue/order", strings.NewReader(`{"order":"random"}`))
	badReq.Header.Set("Content-Type", "application/json")
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid queue order, got %d", badResp.StatusCode)
	}
}

func TestReleaseEndpointForStagedJob(t *testing.T) {
	db, err := database.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repo := database.NewRepository(db)
	hub := NewHub(repo)
	sc := scanner.NewScanner(repo, hub)
	srv := NewServer(repo, hub, sc, "rel-secret", "")
	defer srv.pauseMgr.Stop()

	srcDir := t.TempDir()
	lib := &protocol.Library{
		Name:       "Movies",
		SourcePath: srcDir,
		OutputMode: protocol.OutputModeOverwrite,
		Enabled:    true,
	}
	if err := repo.CreateLibrary(lib); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID:    lib.ID,
		RelativePath: "film.mkv",
		StreamMap:    protocol.StreamMap{VideoIndex: 0},
		Status:       protocol.JobStatusPending,
	}); err != nil {
		t.Fatal(err)
	}
	for _, nid := range []string{"node-1", "node-2"} {
		if _, err := repo.UpsertNodeRegistration(nid, nid, "linux", "amd64", protocol.Capabilities{CPU: true, MaxConcurrentCPU: 1}); err != nil {
			t.Fatal(err)
		}
	}

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	claimReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/nodes/node-1/claim", strings.NewReader(`{"encoder":"libx265"}`))
	claimReq.Header.Set("Authorization", "Bearer rel-secret")
	claimResp, err := http.DefaultClient.Do(claimReq)
	if err != nil || claimResp.StatusCode != http.StatusOK {
		t.Fatalf("expected claim 200 for node-1, got %v err=%v", claimResp, err)
	}
	var cr protocol.ClaimResponse
	_ = json.NewDecoder(claimResp.Body).Decode(&cr)
	claimResp.Body.Close()

	if _, err := repo.UpdateJobProgress(cr.Job.ID, "node-1", protocol.JobStatusStaged, 100, 0, 0, "libx265"); err != nil {
		t.Fatal(err)
	}

	relReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/jobs/%d/release", ts.URL, cr.Job.ID), strings.NewReader(`{"node_id":"node-1"}`))
	relReq.Header.Set("Authorization", "Bearer rel-secret")
	relReq.Header.Set("Content-Type", "application/json")
	relResp, err := http.DefaultClient.Do(relReq)
	if err != nil {
		t.Fatal(err)
	}
	var released protocol.Job
	_ = json.NewDecoder(relResp.Body).Decode(&released)
	relResp.Body.Close()
	if relResp.StatusCode != http.StatusOK || released.Status != protocol.JobStatusPending || released.AssignedNodeID != "" {
		t.Fatalf("unexpected release response (%d): %+v", relResp.StatusCode, released)
	}

	// node-2 can now claim the released job
	claim2Req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/nodes/node-2/claim", strings.NewReader(`{"encoder":"libx265"}`))
	claim2Req.Header.Set("Authorization", "Bearer rel-secret")
	claim2Resp, err := http.DefaultClient.Do(claim2Req)
	if err != nil {
		t.Fatal(err)
	}
	claim2Resp.Body.Close()
	if claim2Resp.StatusCode != http.StatusOK {
		t.Fatalf("expected node-2 to claim released job (200), got %d", claim2Resp.StatusCode)
	}
}

func TestNodePriorityClaimAndWakeClaim(t *testing.T) {
	db, err := database.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repo := database.NewRepository(db)
	hub := NewHub(repo)
	sc := scanner.NewScanner(repo, hub)
	srv := NewServer(repo, hub, sc, "prio-secret", "")
	defer srv.pauseMgr.Stop()

	srcDir := t.TempDir()
	lib := &protocol.Library{
		Name:       "Movies",
		SourcePath: srcDir,
		OutputMode: protocol.OutputModeOverwrite,
		Enabled:    true,
	}
	if err := repo.CreateLibrary(lib); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID:    lib.ID,
		RelativePath: "priority_movie.mkv",
		StreamMap:    protocol.StreamMap{VideoIndex: 0},
		Status:       protocol.JobStatusPending,
	}); err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/node"
	hdr := http.Header{}
	hdr.Set("Authorization", "Bearer prio-secret")

	// Connect high-priority RTX node via WS (Priority 100, 1 free GPU slot)
	rtxConn, _, err := websocket.DefaultDialer.Dial(wsURL, hdr)
	if err != nil {
		t.Fatal(err)
	}
	defer rtxConn.Close()
	if err := rtxConn.WriteJSON(protocol.NodeWSMessage{
		Type:         "register",
		NodeID:       "rtx-high",
		Name:         "RTX-High",
		Capabilities: &protocol.Capabilities{NVENC: true, MaxConcurrentGPU: 1},
	}); err != nil {
		t.Fatal(err)
	}
	// Read initial config_update
	var initMsg protocol.NodeWSMessage
	_ = rtxConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if err := rtxConn.ReadJSON(&initMsg); err != nil || initMsg.Type != "config_update" {
		t.Fatalf("expected initial config_update on rtx-high, got %+v err=%v", initMsg, err)
	}
	if _, err := repo.UpdateNodeConfig(
		"rtx-high",
		protocol.Capabilities{NVENC: true, MaxConcurrentGPU: 1},
		protocol.CourtesyRules{},
		nil,
		protocol.NodeRoutingRules{Priority: 100},
	); err != nil {
		t.Fatal(err)
	}

	// Connect lower-priority QSV node via WS (Priority 50)
	qsvConn, _, err := websocket.DefaultDialer.Dial(wsURL, hdr)
	if err != nil {
		t.Fatal(err)
	}
	defer qsvConn.Close()
	if err := qsvConn.WriteJSON(protocol.NodeWSMessage{
		Type:         "register",
		NodeID:       "qsv-low",
		Name:         "QSV-Low",
		Capabilities: &protocol.Capabilities{QSV: true, MaxConcurrentGPU: 1},
	}); err != nil {
		t.Fatal(err)
	}
	_ = qsvConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if err := qsvConn.ReadJSON(&initMsg); err != nil || initMsg.Type != "config_update" {
		t.Fatalf("expected initial config_update on qsv-low, got %+v err=%v", initMsg, err)
	}

	// qsv-low attempts to claim -> must get 204 No Content and trigger wake_claim on rtx-high
	cLowReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/nodes/qsv-low/claim", strings.NewReader(`{"encoders":["hevc_qsv"]}`))
	cLowReq.Header.Set("Authorization", "Bearer prio-secret")
	cLowResp, err := http.DefaultClient.Do(cLowReq)
	if err != nil {
		t.Fatal(err)
	}
	cLowResp.Body.Close()
	if cLowResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 yield from qsv-low when idle rtx-high is available, got %d", cLowResp.StatusCode)
	}

	var wakeMsg protocol.NodeWSMessage
	_ = rtxConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if err := rtxConn.ReadJSON(&wakeMsg); err != nil || wakeMsg.Type != "wake_claim" {
		t.Fatalf("expected wake_claim WS message on rtx-high, got %+v err=%v", wakeMsg, err)
	}

	// rtx-high claims -> must succeed with 200 OK
	cHighReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/nodes/rtx-high/claim", strings.NewReader(`{"encoders":["hevc_nvenc"]}`))
	cHighReq.Header.Set("Authorization", "Bearer prio-secret")
	cHighResp, err := http.DefaultClient.Do(cHighReq)
	if err != nil {
		t.Fatal(err)
	}
	cHighResp.Body.Close()
	if cHighResp.StatusCode != http.StatusOK {
		t.Fatalf("expected rtx-high claim 200 OK, got %d", cHighResp.StatusCode)
	}
}

func TestPerformanceReportAndCSVExportEndpoints(t *testing.T) {
	db, err := database.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repo := database.NewRepository(db)
	hub := NewHub(repo)
	sc := scanner.NewScanner(repo, hub)
	srv := NewServer(repo, hub, sc, "rep-secret", "")
	defer srv.pauseMgr.Stop()

	srcDir := t.TempDir()
	lib := &protocol.Library{
		Name:       "Cinema",
		SourcePath: srcDir,
		OutputMode: protocol.OutputModeOverwrite,
		Enabled:    true,
	}
	if err := repo.CreateLibrary(lib); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertNodeRegistration("node-fast", "FastGPU", "windows", "amd64", protocol.Capabilities{NVENC: true, MaxConcurrentGPU: 1}); err != nil {
		t.Fatal(err)
	}

	origPath := filepath.Join(srcDir, "test_clip.mkv")
	if err := os.WriteFile(origPath, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	j1, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID: lib.ID, RelativePath: "test_clip.mkv", OutputRelativePath: "test_clip.mkv",
		SourceSizeBytes: 4096, VideoHeight: 2160, DurationSec: 120,
		StreamMap: protocol.StreamMap{VideoIndex: 0}, Status: protocol.JobStatusPending,
	})
	if err != nil {
		t.Fatal(err)
	}
	j2, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID: lib.ID, RelativePath: "bad_clip.mkv", OutputRelativePath: "bad_clip.mkv",
		SourceSizeBytes: 2048, VideoHeight: 1080, DurationSec: 60,
		StreamMap: protocol.StreamMap{VideoIndex: 0}, Status: protocol.JobStatusPending,
	})
	if err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Claim and upload j1 with telemetry headers
	if _, _, _, err := repo.ClaimNextPendingJob("node-fast", []string{"hevc_nvenc"}, 0, 0, nil, protocol.NodeRoutingRules{}); err != nil {
		t.Fatal(err)
	}
	outBytes := make([]byte, 1500)
	upReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/jobs/%d/result", ts.URL, j1.ID), bytes.NewReader(outBytes))
	upReq.Header.Set("Authorization", "Bearer rep-secret")
	upReq.Header.Set("X-Output-Size", "1500")
	upReq.Header.Set("X-Encoder-Used", "hevc_nvenc")
	upReq.Header.Set("X-Node-ID", "node-fast")
	upReq.Header.Set("X-Download-Sec", "4.50")
	upReq.Header.Set("X-Encode-Sec", "20.00")
	upReq.Header.Set("X-Avg-FPS", "144.00")
	upResp, err := http.DefaultClient.Do(upReq)
	if err != nil {
		t.Fatal(err)
	}
	upResp.Body.Close()
	if upResp.StatusCode != http.StatusOK {
		t.Fatalf("upload failed: %d", upResp.StatusCode)
	}

	// Claim and fail j2 with telemetry
	if _, _, _, err := repo.ClaimNextPendingJob("node-fast", []string{"hevc_nvenc"}, 0, 0, nil, protocol.NodeRoutingRules{}); err != nil {
		t.Fatal(err)
	}
	failReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/jobs/%d/fail", ts.URL, j2.ID),
		strings.NewReader(`{"error":"bad stream","node_id":"node-fast","encoder_used":"hevc_nvenc","download_sec":2.0,"encode_sec":3.0}`))
	failReq.Header.Set("Authorization", "Bearer rep-secret")
	failReq.Header.Set("Content-Type", "application/json")
	failResp, err := http.DefaultClient.Do(failReq)
	if err != nil {
		t.Fatal(err)
	}
	failResp.Body.Close()
	if failResp.StatusCode != http.StatusOK {
		t.Fatalf("fail report HTTP %d", failResp.StatusCode)
	}

	// Fetch JSON performance report
	repResp, err := http.Get(ts.URL + "/api/reports/performance?range=7d")
	if err != nil {
		t.Fatal(err)
	}
	var report protocol.PerformanceReport
	_ = json.NewDecoder(repResp.Body).Decode(&report)
	repResp.Body.Close()
	if repResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /api/reports/performance, got %d", repResp.StatusCode)
	}
	if report.Summary.CompletedCount != 1 || report.Summary.FailedCount != 1 || report.Summary.TotalSavedBytes != 2596 {
		t.Fatalf("unexpected report summary: %+v", report.Summary)
	}
	if report.Summary.AvgRealtimeSpeed != 6.0 || report.Summary.WeightedAvgFPS != 144.0 {
		t.Fatalf("expected 6.0x realtime & 144 FPS, got %+v", report.Summary)
	}
	if len(report.Nodes) != 1 || report.Nodes[0].NodeName != "FastGPU" {
		t.Fatalf("unexpected report nodes: %+v", report.Nodes)
	}

	// Fetch CSV export
	csvResp, err := http.Get(ts.URL + "/api/reports/export.csv?range=7d")
	if err != nil {
		t.Fatal(err)
	}
	csvBody, _ := io.ReadAll(csvResp.Body)
	csvResp.Body.Close()
	if csvResp.StatusCode != http.StatusOK || !strings.Contains(csvResp.Header.Get("Content-Type"), "text/csv") {
		t.Fatalf("unexpected CSV response %d ct=%q", csvResp.StatusCode, csvResp.Header.Get("Content-Type"))
	}
	csvStr := string(csvBody)
	if !strings.Contains(csvStr, "completed_at,outcome,node_name") || !strings.Contains(csvStr, "test_clip.mkv") || !strings.Contains(csvStr, "bad_clip.mkv") {
		t.Fatalf("CSV export missing expected rows:\n%s", csvStr)
	}
}

