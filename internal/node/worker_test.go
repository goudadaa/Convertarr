package node

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"convertarr/internal/protocol"
)

func TestRemotePauseConfigUpdate(t *testing.T) {
	w, err := NewWorker(Config{
		ControllerURL: "http://127.0.0.1:8090",
		APIKey:        "test-key",
		ScratchDir:    t.TempDir(),
		Name:          "test-node",
		PreProbedCaps: &protocol.Capabilities{CPU: true},
	})
	if err != nil {
		t.Fatal(err)
	}

	w.mu.Lock()
	w.connected = true
	w.mu.Unlock()

	baseCfg := protocol.NodeConfigUpdate{
		Capabilities: protocol.Capabilities{CPU: true, MaxConcurrentCPU: 1},
		Paused:       true,
		PauseReason:  "Cluster paused until 18:00",
	}

	// 1. Remote pause blocks reserveSlot() and surfaces remote reason
	w.handleIncomingWS(protocol.NodeWSMessage{
		Type:   "config_update",
		Config: &baseCfg,
	})

	w.mu.RLock()
	paused := w.isPausedLocked()
	reason := w.effectivePauseReasonLocked()
	w.mu.RUnlock()
	if !paused {
		t.Fatal("expected worker to be remotely paused")
	}
	if reason != "Cluster paused until 18:00" {
		t.Fatalf("unexpected pause reason: %q", reason)
	}
	if _, _, ok := w.reserveSlot(); ok {
		t.Fatal("expected reserveSlot to fail while remotely paused")
	}

	// 2. Cached config on disk must never persist remote pause across cold restarts
	cached, err := loadCachedConfig(w.cfg.ScratchDir)
	if err != nil {
		t.Fatalf("loadCachedConfig failed: %v", err)
	}
	if cached.Paused || cached.PauseReason != "" {
		t.Fatalf("expected cached config not to persist remote pause, got %+v", cached)
	}

	// 3. Clearing remote pause re-enables reserveSlot()
	unpauseCfg := baseCfg
	unpauseCfg.Paused = false
	unpauseCfg.PauseReason = ""
	w.handleIncomingWS(protocol.NodeWSMessage{
		Type:   "config_update",
		Config: &unpauseCfg,
	})

	w.mu.RLock()
	stillPaused := w.isPausedLocked()
	w.mu.RUnlock()
	if stillPaused {
		t.Fatal("expected worker to resume when remote pause cleared")
	}
	enc, isGPU, ok := w.reserveSlot()
	if !ok || isGPU || enc != "libx265" {
		t.Fatalf("expected CPU slot reservation after resume, got enc=%q isGPU=%v ok=%v", enc, isGPU, ok)
	}
	w.releaseSlot(isGPU)
}

func TestDualSlotAndDisabledEncoderRouting(t *testing.T) {
	w, err := NewWorker(Config{
		ControllerURL: "http://127.0.0.1:8090",
		APIKey:        "test-key",
		ScratchDir:    t.TempDir(),
		Name:          "rtx-node",
		PreProbedCaps: &protocol.Capabilities{
			NVENC:    true,
			AV1NVENC: true,
			CPU:      true,
			AV1CPU:   true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	w.mu.Lock()
	w.connected = true
	w.mu.Unlock()

	w.handleIncomingWS(protocol.NodeWSMessage{
		Type: "config_update",
		Config: &protocol.NodeConfigUpdate{
			Capabilities: protocol.Capabilities{MaxConcurrentGPU: 1, MaxConcurrentCPU: 1},
			RoutingRules: protocol.NodeRoutingRules{
				DisabledEncoders: []string{"hevc_nvenc", "libx265"},
			},
		},
	})

	gpuEncs, ok := w.reserveGPUSlot()
	if !ok || len(gpuEncs) != 1 || gpuEncs[0] != "av1_nvenc" {
		t.Fatalf("expected GPU offer [av1_nvenc] after disabling hevc_nvenc, got %v (ok=%v)", gpuEncs, ok)
	}
	w.releaseSlot(true)

	cpuEncs, ok := w.reserveCPUSlot()
	if !ok || len(cpuEncs) != 1 || cpuEncs[0] != "libsvtav1" {
		t.Fatalf("expected CPU offer [libsvtav1] after disabling libx265, got %v (ok=%v)", cpuEncs, ok)
	}
	w.releaseSlot(false)
}

func TestPipelineUploadFirstAndPrefetchRelease(t *testing.T) {
	var mu sync.Mutex
	var events []string
	var releasedID int64

	srcData := []byte("prefetched-source-bytes-12345")
	outData := []byte("encoded-output-bytes-67890")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/jobs/1/result":
			events = append(events, "upload-1")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":1,"status":"completed"}`))
		case "/api/nodes/node-test/claim":
			events = append(events, "claim-prefetch-2")
			if len(events) > 2 {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(protocol.ClaimResponse{
				Job: protocol.Job{
					ID:              2,
					RelativePath:    "next.mkv",
					SourceSizeBytes: int64(len(srcData)),
					StreamMap:       protocol.StreamMap{VideoIndex: 0},
				},
				Encoder: "libx265",
			})
		case "/api/jobs/2/source":
			events = append(events, "download-2")
			w.Header().Set("Content-Length", "29")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(srcData)
		case "/api/jobs/2/release":
			releasedID = 2
			events = append(events, "release-2")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":2,"status":"pending"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	scratchDir := t.TempDir()
	w, err := NewWorker(Config{
		ControllerURL: srv.URL,
		APIKey:        "test-key",
		ScratchDir:    scratchDir,
		Name:          "pipe-node",
		PreProbedCaps: &protocol.Capabilities{CPU: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	w.nodeID = "node-test"

	// 1. Verify effectiveScratchStorage subtracts in-flight expectedOutputBytes
	baseFree := MeasureScratchStorage(scratchDir).FreeBytes
	if baseFree == 0 {
		t.Skip("scratch disk free bytes reported as 0 in this environment")
	}
	w.mu.Lock()
	w.connected = true
	w.caps = protocol.Capabilities{CPU: true, MaxConcurrentCPU: 1}
	w.activeCPU = 1
	w.activeJobs[99] = &activeJobEntry{expectedOutputBytes: 1 << 20}
	w.mu.Unlock()

	eff := w.effectiveScratchStorage()
	if eff == nil || eff.FreeBytes > baseFree-(1<<20)+1024 {
		t.Fatalf("expected effective FreeBytes to subtract 1MiB reservation: base=%d eff=%+v", baseFree, eff)
	}

	// 2. Queue completed job #1 for upload while CPU slot is busy encoding #99
	job1Dir := filepath.Join(scratchDir, "1")
	if err := os.MkdirAll(job1Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(job1Dir, "output.mkv")
	if err := os.WriteFile(outPath, outData, 0o644); err != nil {
		t.Fatal(err)
	}
	upCtx, upCancel := context.WithCancel(context.Background())
	w.mu.Lock()
	w.activeJobs[1] = &activeJobEntry{cancel: upCancel}
	w.uploadQueue = append(w.uploadQueue, &uploadTask{
		jobID:         1,
		relativePath:  "done.mkv",
		outputPath:    outPath,
		outputSize:    int64(len(outData)),
		encoder:       "libx265",
		scratchJobDir: job1Dir,
		ctx:           upCtx,
		cancel:        upCancel,
	})
	w.mu.Unlock()

	// Run one transfer step: must upload job #1 FIRST, then claim & download job #2 into stagedJob
	w.runTransferStep(context.Background())

	mu.Lock()
	gotEvents := append([]string(nil), events...)
	mu.Unlock()
	wantEvents := []string{"upload-1", "claim-prefetch-2", "download-2"}
	if len(gotEvents) != len(wantEvents) {
		t.Fatalf("unexpected transfer sequence: got %v want %v", gotEvents, wantEvents)
	}
	for i := range wantEvents {
		if gotEvents[i] != wantEvents[i] {
			t.Fatalf("event[%d] = %q, want %q (all: %v)", i, gotEvents[i], wantEvents[i], gotEvents)
		}
	}
	if _, err := os.Stat(job1Dir); !os.IsNotExist(err) {
		t.Fatalf("expected uploaded job #1 scratch dir to be removed, err=%v", err)
	}

	w.mu.RLock()
	staged := w.stagedJob
	w.mu.RUnlock()
	if staged == nil || staged.claim.Job.ID != 2 {
		t.Fatalf("expected job #2 staged in buffer, got %+v", staged)
	}

	// 3. DisablePrefetch blocks further prefetching, and releaseStagedAndPrefetch cleans up & releases job #2
	w.releaseStagedAndPrefetch()
	mu.Lock()
	gotRel := releasedID
	mu.Unlock()
	if gotRel != 2 {
		t.Fatalf("expected job #2 to be released via /api/jobs/2/release, got %d", gotRel)
	}
	if _, err := os.Stat(filepath.Join(scratchDir, "2")); !os.IsNotExist(err) {
		t.Fatalf("expected staged job #2 scratch dir deleted on release, err=%v", err)
	}

	w.mu.Lock()
	w.routingRules.DisablePrefetch = true
	w.mu.Unlock()
	w.tryPrefetchNext(context.Background())
	mu.Lock()
	countAfterDisable := len(events)
	mu.Unlock()
	if countAfterDisable != 4 { // upload-1, claim-prefetch-2, download-2, release-2
		t.Fatalf("expected no claim when DisablePrefetch=true, got events %v", events)
	}
}

func TestWakeClaimAndPrefetchRequestFlag(t *testing.T) {
	var mu sync.Mutex
	var gotIsPrefetch []bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/nodes/node-flag/claim" {
			var req protocol.ClaimRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			gotIsPrefetch = append(gotIsPrefetch, req.IsPrefetch)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	w, err := NewWorker(Config{
		ControllerURL: srv.URL,
		APIKey:        "test-key",
		ScratchDir:    t.TempDir(),
		Name:          "flag-node",
		PreProbedCaps: &protocol.Capabilities{CPU: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	w.nodeID = "node-flag"

	// 1. Direct claimJob sends is_prefetch=false
	if _, err := w.claimJob(context.Background(), []string{"libx265"}, false); err != nil {
		t.Fatalf("claimJob failed: %v", err)
	}

	// 2. tryPrefetchNext sends is_prefetch=true
	w.mu.Lock()
	w.connected = true
	w.caps = protocol.Capabilities{CPU: true, MaxConcurrentCPU: 1}
	w.activeCPU = 1
	w.mu.Unlock()
	w.tryPrefetchNext(context.Background())

	mu.Lock()
	flags := append([]bool(nil), gotIsPrefetch...)
	mu.Unlock()
	if len(flags) != 2 || flags[0] || !flags[1] {
		t.Fatalf("expected [false, true] is_prefetch flags, got %v", flags)
	}

	// 3. wake_claim WS message triggers claimCh immediately
	select {
	case <-w.claimCh:
	default:
	}
	w.handleIncomingWS(protocol.NodeWSMessage{Type: "wake_claim"})
	select {
	case <-w.claimCh:
	default:
		t.Fatal("expected wake_claim WS message to signal claimCh")
	}
}
