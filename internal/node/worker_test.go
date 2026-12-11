package node

import (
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
