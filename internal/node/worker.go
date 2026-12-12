package node

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"convertarr/internal/courtesy"
	"convertarr/internal/media"
	"convertarr/internal/protocol"
	"convertarr/internal/updater"
	"convertarr/internal/version"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

type Config struct {
	ControllerURL string
	APIKey        string
	Name          string
	ScratchDir    string
	PreProbedCaps *protocol.Capabilities
}

// StateSnapshot reports live worker status to a desktop tray or UI observer.
type StateSnapshot struct {
	Connected    bool
	Paused       bool
	ManualPaused bool
	Updating     bool
	PauseReason  string
	ActiveJobs   int
	NodeName     string
}

type activeJobEntry struct {
	cancel              context.CancelFunc
	pid                 int
	suspended           bool
	pausedAt            time.Time
	pausedTotal         time.Duration
	isPrefetch          bool
	expectedOutputBytes int64
}

type stagedJob struct {
	claim         *protocol.ClaimResponse
	encoder       string
	isGPU         bool
	inputPath     string
	scratchJobDir string
	mapped        bool
	downloadSec   float64
	ctx           context.Context
	cancel        context.CancelFunc
}

type uploadTask struct {
	jobID         int64
	relativePath  string
	outputPath    string
	outputSize    int64
	encoder       string
	scratchJobDir string
	downloadSec   float64
	encodeSec     float64
	avgFPS        float64
	ctx           context.Context
	cancel        context.CancelFunc
}

type Worker struct {
	cfg          Config
	nodeID       string
	httpClient   *http.Client
	detectedCaps protocol.Capabilities

	mu                sync.RWMutex
	caps              protocol.Capabilities
	rules             protocol.CourtesyRules
	pathMappings      []protocol.PathMapping
	routingRules      protocol.NodeRoutingRules
	courtesyPaused    bool
	manualPaused      bool
	remotePaused      bool
	updating          bool
	courtesyReason    string
	remotePauseReason string
	connected         bool
	activeGPU         int
	activeCPU         int
	activeJobs        map[int64]*activeJobEntry
	stagedJob         *stagedJob
	prefetching       bool
	prefetchCancel    context.CancelFunc
	uploadQueue       []*uploadTask
	activeUpload      *uploadTask
	onStateChange     func(StateSnapshot)
	onRestart         func(exePath string)
	runCtx            context.Context

	wsMu           sync.Mutex
	wsConn         *websocket.Conn
	wsSend         chan protocol.NodeWSMessage
	claimCh        chan struct{}
	transferWakeCh chan struct{}

	monitor *courtesy.Monitor
}

func NewWorker(cfg Config) (*Worker, error) {
	if err := os.MkdirAll(cfg.ScratchDir, 0o755); err != nil {
		return nil, fmt.Errorf("create scratch dir: %w", err)
	}
	nodeID, err := LoadOrCreateNodeID(cfg.ScratchDir)
	if err != nil {
		return nil, err
	}
	if cfg.Name == "" {
		host, _ := os.Hostname()
		if host == "" {
			host = "node-" + nodeID[:8]
		}
		cfg.Name = host
	}

	w := &Worker{
		cfg:            cfg,
		nodeID:         nodeID,
		httpClient:     &http.Client{Timeout: 0},
		activeJobs:     make(map[int64]*activeJobEntry),
		claimCh:        make(chan struct{}, 4),
		transferWakeCh: make(chan struct{}, 4),
	}

	if cfg.PreProbedCaps != nil {
		w.detectedCaps = *cfg.PreProbedCaps
	}

	// Default conservative caps until controller sends authoritative config.
	w.caps = protocol.Capabilities{MaxConcurrentGPU: 1, MaxConcurrentCPU: 0}
	if cached, err := loadCachedConfig(cfg.ScratchDir); err == nil {
		w.caps = cached.Capabilities
		w.rules = cached.CourtesyRules
		w.pathMappings = cached.PathMappings
		w.routingRules = cached.RoutingRules
	}

	w.monitor = courtesy.NewMonitor(w.rules, w.onCourtesyPause, w.onCourtesyResume)
	return w, nil
}

func (w *Worker) SetStateCallback(fn func(StateSnapshot)) {
	w.mu.Lock()
	w.onStateChange = fn
	w.mu.Unlock()
	w.emitState()
}

func (w *Worker) SetRestartCallback(fn func(exePath string)) {
	w.mu.Lock()
	w.onRestart = fn
	w.mu.Unlock()
}

func (w *Worker) IsManualPaused() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.manualPaused
}

func (w *Worker) isPausedLocked() bool {
	return w.courtesyPaused || w.manualPaused || w.remotePaused
}

func (w *Worker) SetManualPause(paused bool) {
	w.mu.Lock()
	if w.manualPaused == paused {
		w.mu.Unlock()
		return
	}
	wasPaused := w.isPausedLocked()
	w.manualPaused = paused
	nowPaused := w.isPausedLocked()
	reason := w.effectivePauseReasonLocked()
	if !wasPaused && nowPaused {
		w.suspendActiveProcsLocked()
	} else if wasPaused && !nowPaused {
		w.resumeActiveProcsLocked()
	}
	activeGPU, activeCPU := w.activeGPU, w.activeCPU
	w.mu.Unlock()

	if !wasPaused && nowPaused {
		log.Printf("[node %s] manually paused: %s", w.cfg.Name, reason)
		w.sendWS(protocol.NodeWSMessage{
			Type:        "status",
			NodeID:      w.nodeID,
			Status:      protocol.NodeStatusPausedCourtesy,
			PauseReason: reason,
			ActiveGPU:   activeGPU,
			ActiveCPU:   activeCPU,
		})
	} else if wasPaused && !nowPaused {
		log.Printf("[node %s] manually resumed", w.cfg.Name)
		w.sendWS(protocol.NodeWSMessage{
			Type:      "status",
			NodeID:    w.nodeID,
			Status:    protocol.NodeStatusOnline,
			ActiveGPU: activeGPU,
			ActiveCPU: activeCPU,
		})
		w.triggerClaim()
	}
	w.emitState()
}

func (w *Worker) effectivePauseReasonLocked() string {
	if w.remotePaused {
		if w.remotePauseReason != "" {
			return w.remotePauseReason
		}
		return "Cluster paused"
	}
	if w.courtesyPaused && w.courtesyReason != "" {
		return w.courtesyReason
	}
	if w.manualPaused {
		return "Paused from system tray"
	}
	return ""
}

func (w *Worker) suspendActiveProcsLocked() {
	now := time.Now()
	for _, entry := range w.activeJobs {
		if entry.pid > 0 && !entry.suspended {
			if err := courtesy.SuspendProcess(entry.pid); err == nil {
				entry.suspended = true
				entry.pausedAt = now
			} else {
				log.Printf("[courtesy] suspend pid %d error: %v", entry.pid, err)
			}
		}
	}
}

func (w *Worker) resumeActiveProcsLocked() {
	now := time.Now()
	for _, entry := range w.activeJobs {
		if entry.pid > 0 && entry.suspended {
			if err := courtesy.ResumeProcess(entry.pid); err == nil {
				if !entry.pausedAt.IsZero() {
					entry.pausedTotal += now.Sub(entry.pausedAt)
					entry.pausedAt = time.Time{}
				}
				entry.suspended = false
			} else {
				log.Printf("[courtesy] resume pid %d error: %v", entry.pid, err)
			}
		}
	}
}

func (w *Worker) emitState() {
	w.mu.RLock()
	cb := w.onStateChange
	if cb == nil {
		w.mu.RUnlock()
		return
	}
	activeCount := 0
	for _, entry := range w.activeJobs {
		if !entry.isPrefetch {
			activeCount++
		}
	}
	snap := StateSnapshot{
		Connected:    w.connected,
		Paused:       w.isPausedLocked(),
		ManualPaused: w.manualPaused,
		Updating:     w.updating,
		PauseReason:  w.effectivePauseReasonLocked(),
		ActiveJobs:   activeCount,
		NodeName:     w.cfg.Name,
	}
	w.mu.RUnlock()
	cb(snap)
}

func (w *Worker) Run(ctx context.Context) error {
	w.mu.Lock()
	w.runCtx = ctx
	w.mu.Unlock()

	det := w.detectedCaps
	if !det.NVENC && !det.QSV && !det.CPU && !det.AV1NVENC && !det.AV1QSV && !det.AV1CPU {
		log.Printf("[node %s] probing hardware encoders...", w.cfg.Name)
		probed := media.ProbeEncoders(ctx)
		det = protocol.Capabilities{
			NVENC:    probed.NVENC,
			QSV:      probed.QSV,
			CPU:      probed.CPU,
			AV1NVENC: probed.AV1NVENC,
			AV1QSV:   probed.AV1QSV,
			AV1CPU:   probed.AV1CPU,
		}
		w.detectedCaps = det
	}
	w.mu.Lock()
	w.caps.NVENC = det.NVENC
	w.caps.QSV = det.QSV
	w.caps.CPU = det.CPU
	w.caps.AV1NVENC = det.AV1NVENC
	w.caps.AV1QSV = det.AV1QSV
	w.caps.AV1CPU = det.AV1CPU
	if w.caps.MaxConcurrentGPU == 0 && w.caps.MaxConcurrentCPU == 0 {
		if det.NVENC || det.QSV || det.AV1NVENC || det.AV1QSV {
			w.caps.MaxConcurrentGPU = 1
		} else {
			w.caps.MaxConcurrentCPU = 1
		}
	}
	w.mu.Unlock()
	log.Printf("[node %s] encoders detected: HEVC(NVENC=%v QSV=%v CPU=%v) AV1(NVENC=%v QSV=%v CPU=%v)",
		w.cfg.Name, det.NVENC, det.QSV, det.CPU, det.AV1NVENC, det.AV1QSV, det.AV1CPU)

	go w.monitor.Run(ctx)
	go w.wsLoop(ctx)
	go w.heartbeatLoop(ctx)
	go w.transferLoop(ctx)
	go w.claimLoop(ctx)

	<-ctx.Done()
	log.Printf("[node %s] shutting down; releasing staged and stopping active jobs...", w.cfg.Name)
	w.shutdownActiveJobs()
	return nil
}

func (w *Worker) shutdownActiveJobs() {
	w.releaseStagedAndPrefetch()

	w.mu.Lock()
	for _, entry := range w.activeJobs {
		if entry.pid > 0 && entry.suspended {
			_ = courtesy.ResumeProcess(entry.pid)
			entry.suspended = false
		}
		if entry.cancel != nil {
			entry.cancel()
		}
	}
	w.mu.Unlock()

	// Brief wait for child cleanup
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		w.mu.RLock()
		n := len(w.activeJobs)
		w.mu.RUnlock()
		if n == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (w *Worker) onCourtesyPause(reason string) {
	w.mu.Lock()
	wasPaused := w.isPausedLocked()
	w.courtesyPaused = true
	w.courtesyReason = reason
	if !wasPaused {
		w.suspendActiveProcsLocked()
	}
	effReason := w.effectivePauseReasonLocked()
	activeGPU, activeCPU := w.activeGPU, w.activeCPU
	w.mu.Unlock()

	log.Printf("[courtesy] paused: %s", reason)
	w.sendWS(protocol.NodeWSMessage{
		Type:        "status",
		NodeID:      w.nodeID,
		Status:      protocol.NodeStatusPausedCourtesy,
		PauseReason: effReason,
		ActiveGPU:   activeGPU,
		ActiveCPU:   activeCPU,
		Storage:     MeasureScratchStorage(w.cfg.ScratchDir),
	})
	w.emitState()
}

func (w *Worker) onCourtesyResume() {
	w.mu.Lock()
	w.courtesyPaused = false
	w.courtesyReason = ""
	stillPaused := w.isPausedLocked()
	effReason := w.effectivePauseReasonLocked()
	if !stillPaused {
		w.resumeActiveProcsLocked()
	}
	activeGPU, activeCPU := w.activeGPU, w.activeCPU
	w.mu.Unlock()

	if stillPaused {
		w.sendWS(protocol.NodeWSMessage{
			Type:        "status",
			NodeID:      w.nodeID,
			Status:      protocol.NodeStatusPausedCourtesy,
			PauseReason: effReason,
			ActiveGPU:   activeGPU,
			ActiveCPU:   activeCPU,
			Storage:     MeasureScratchStorage(w.cfg.ScratchDir),
		})
		w.emitState()
		return
	}

	log.Printf("[courtesy] resumed encoding")
	w.sendWS(protocol.NodeWSMessage{
		Type:      "status",
		NodeID:    w.nodeID,
		Status:    protocol.NodeStatusOnline,
		ActiveGPU: activeGPU,
		ActiveCPU: activeCPU,
		Storage:   MeasureScratchStorage(w.cfg.ScratchDir),
	})
	w.emitState()
	w.triggerClaim()
}

func (w *Worker) wsLoop(ctx context.Context) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		err := w.connectAndServeWS(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("[ws] disconnected: %v (reconnecting in %s)", err, backoff)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 15*time.Second)
	}
}

func (w *Worker) connectAndServeWS(ctx context.Context) error {
	wsURL, err := buildWSURL(w.cfg.ControllerURL)
	if err != nil {
		return err
	}
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+w.cfg.APIKey)

	conn, _, err := websocket.DefaultDialer.DialContext(ctx, wsURL, headers)
	if err != nil {
		return err
	}

	sendCh := make(chan protocol.NodeWSMessage, 64)
	w.wsMu.Lock()
	w.wsConn = conn
	w.wsSend = sendCh
	w.wsMu.Unlock()

	w.mu.Lock()
	w.connected = true
	activeGPU, activeCPU := w.activeGPU, w.activeCPU
	paused := w.isPausedLocked()
	pauseReason := w.effectivePauseReasonLocked()
	w.mu.Unlock()
	w.emitState()

	defer func() {
		w.mu.Lock()
		w.connected = false
		w.mu.Unlock()
		w.emitState()
		w.wsMu.Lock()
		w.wsConn = nil
		w.wsSend = nil
		w.wsMu.Unlock()
		close(sendCh)
		_ = conn.Close()
	}()

	// Dedicated writer goroutine
	writeErrCh := make(chan error, 1)
	go func() {
		for msg := range sendCh {
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteJSON(msg); err != nil {
				writeErrCh <- err
				return
			}
		}
		writeErrCh <- nil
	}()

	// Register node immediately
	w.sendWS(protocol.NodeWSMessage{
		Type:         "register",
		NodeID:       w.nodeID,
		Name:         w.cfg.Name,
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		Capabilities: &w.detectedCaps,
		ActiveGPU:    activeGPU,
		ActiveCPU:    activeCPU,
		Storage:      MeasureScratchStorage(w.cfg.ScratchDir),
		Version:      version.Version,
		BinarySHA256: version.SelfBinarySHA256(),
		InDocker:     version.IsRunningInDocker(),
	})
	if paused {
		w.sendWS(protocol.NodeWSMessage{
			Type:        "status",
			NodeID:      w.nodeID,
			Status:      protocol.NodeStatusPausedCourtesy,
			PauseReason: pauseReason,
			ActiveGPU:   activeGPU,
			ActiveCPU:   activeCPU,
			Storage:     MeasureScratchStorage(w.cfg.ScratchDir),
		})
	}

	readErrCh := make(chan error, 1)
	go func() {
		for {
			var msg protocol.NodeWSMessage
			if err := conn.ReadJSON(&msg); err != nil {
				readErrCh <- err
				return
			}
			w.handleIncomingWS(msg)
		}
	}()

	select {
	case <-ctx.Done():
		return nil
	case err := <-readErrCh:
		return err
	case err := <-writeErrCh:
		return err
	}
}

func (w *Worker) handleIncomingWS(msg protocol.NodeWSMessage) {
	switch msg.Type {
	case "config_update":
		if msg.Config == nil {
			return
		}
		w.mu.Lock()
		wasPaused := w.isPausedLocked()
		prevReason := w.effectivePauseReasonLocked()
		w.caps.MaxConcurrentGPU = msg.Config.Capabilities.MaxConcurrentGPU
		w.caps.MaxConcurrentCPU = msg.Config.Capabilities.MaxConcurrentCPU
		w.rules = msg.Config.CourtesyRules
		w.pathMappings = msg.Config.PathMappings
		w.routingRules = msg.Config.RoutingRules
		w.remotePaused = msg.Config.Paused
		w.remotePauseReason = msg.Config.PauseReason
		nowPaused := w.isPausedLocked()
		reason := w.effectivePauseReasonLocked()
		if !wasPaused && nowPaused {
			w.suspendActiveProcsLocked()
		} else if wasPaused && !nowPaused {
			w.resumeActiveProcsLocked()
		}
		activeGPU, activeCPU := w.activeGPU, w.activeCPU
		w.mu.Unlock()

		cachedCfg := *msg.Config
		cachedCfg.Paused = false
		cachedCfg.PauseReason = ""
		_ = saveCachedConfig(w.cfg.ScratchDir, cachedCfg)
		w.monitor.UpdateRules(msg.Config.CourtesyRules)

		if (!wasPaused && nowPaused) || (nowPaused && reason != prevReason) {
			log.Printf("[node %s] paused by controller: %s", w.cfg.Name, reason)
			w.sendWS(protocol.NodeWSMessage{
				Type:        "status",
				NodeID:      w.nodeID,
				Status:      protocol.NodeStatusPausedCourtesy,
				PauseReason: reason,
				ActiveGPU:   activeGPU,
				ActiveCPU:   activeCPU,
				Storage:     MeasureScratchStorage(w.cfg.ScratchDir),
			})
		} else if wasPaused && !nowPaused {
			log.Printf("[node %s] resumed by controller", w.cfg.Name)
			w.sendWS(protocol.NodeWSMessage{
				Type:      "status",
				NodeID:    w.nodeID,
				Status:    protocol.NodeStatusOnline,
				ActiveGPU: activeGPU,
				ActiveCPU: activeCPU,
				Storage:   MeasureScratchStorage(w.cfg.ScratchDir),
			})
		}
		if !nowPaused {
			w.triggerClaim()
			w.triggerTransfer()
		}
		w.emitState()

	case "job_cancel":
		if msg.JobID <= 0 {
			return
		}
		w.mu.Lock()
		if w.stagedJob != nil && w.stagedJob.claim.Job.ID == msg.JobID {
			sj := w.stagedJob
			w.stagedJob = nil
			delete(w.activeJobs, msg.JobID)
			w.mu.Unlock()
			sj.cancel()
			_ = os.RemoveAll(sj.scratchJobDir)
			w.emitState()
			w.triggerTransfer()
			return
		}
		for i, task := range w.uploadQueue {
			if task.jobID == msg.JobID {
				w.uploadQueue = append(w.uploadQueue[:i], w.uploadQueue[i+1:]...)
				delete(w.activeJobs, msg.JobID)
				w.mu.Unlock()
				task.cancel()
				_ = os.RemoveAll(task.scratchJobDir)
				w.emitState()
				w.triggerTransfer()
				return
			}
		}
		if entry, ok := w.activeJobs[msg.JobID]; ok {
			if entry.pid > 0 && entry.suspended {
				_ = courtesy.ResumeProcess(entry.pid)
				entry.suspended = false
			}
			if entry.cancel != nil {
				entry.cancel()
			}
		}
		w.mu.Unlock()

	case "wake_claim":
		w.triggerClaim()

	case "self_update":
		go w.performSelfUpdate(msg.ExpectedSHA256)
	}
}

func (w *Worker) performSelfUpdate(expectedSHA string) {
	if version.IsRunningInDocker() {
		log.Printf("[updater] ignoring self_update inside Docker container")
		return
	}

	w.mu.Lock()
	if w.updating {
		w.mu.Unlock()
		return
	}
	w.updating = true
	ctx := w.runCtx
	restartFn := w.onRestart
	w.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}

	w.emitState()
	w.releaseStagedAndPrefetch()
	log.Printf("[updater] update requested; draining active jobs before swapping binary...")

	// Wait gracefully for any active encodes or queued uploads to finish.
	for {
		w.mu.RLock()
		activeCount := len(w.activeJobs)
		w.mu.RUnlock()
		if activeCount == 0 {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}

	dlURL := fmt.Sprintf("%s/api/bootstrap/binary/%s", strings.TrimRight(w.cfg.ControllerURL, "/"), runtime.GOOS)
	dlCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()

	tmpPath, err := updater.DownloadAndVerify(dlCtx, w.httpClient, dlURL, w.cfg.APIKey, w.cfg.ScratchDir, expectedSHA)
	if err != nil {
		log.Printf("[updater] download failed: %v", err)
		w.mu.Lock()
		w.updating = false
		w.mu.Unlock()
		w.emitState()
		w.triggerClaim()
		w.triggerTransfer()
		return
	}

	exePath, err := updater.ApplyBinarySwap(tmpPath)
	if err != nil {
		log.Printf("[updater] binary swap failed: %v", err)
		_ = os.Remove(tmpPath)
		w.mu.Lock()
		w.updating = false
		w.mu.Unlock()
		w.emitState()
		w.triggerClaim()
		w.triggerTransfer()
		return
	}

	log.Printf("[updater] updated binary at %s; restarting...", exePath)
	if restartFn != nil {
		restartFn(exePath)
	}
}

func (w *Worker) heartbeatLoop(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.mu.RLock()
			connected := w.connected
			paused := w.isPausedLocked()
			reason := w.effectivePauseReasonLocked()
			activeGPU := w.activeGPU
			activeCPU := w.activeCPU
			w.mu.RUnlock()
			if !connected {
				continue
			}
			status := protocol.NodeStatusOnline
			if paused {
				status = protocol.NodeStatusPausedCourtesy
			}
			w.sendWS(protocol.NodeWSMessage{
				Type:        "heartbeat",
				NodeID:      w.nodeID,
				Status:      status,
				PauseReason: reason,
				ActiveGPU:   activeGPU,
				ActiveCPU:   activeCPU,
				Storage:     MeasureScratchStorage(w.cfg.ScratchDir),
			})
		}
	}
}

func (w *Worker) claimLoop(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.tryClaimSlots(ctx)
		case <-w.claimCh:
			w.tryClaimSlots(ctx)
		}
	}
}

func (w *Worker) triggerClaim() {
	select {
	case w.claimCh <- struct{}{}:
	default:
	}
}

func (w *Worker) triggerTransfer() {
	select {
	case w.transferWakeCh <- struct{}{}:
	default:
	}
}

func (w *Worker) tryPopStagedIntoSlot() *stagedJob {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.stagedJob == nil || !w.connected || w.isPausedLocked() || w.updating {
		return nil
	}
	sj := w.stagedJob
	canGPU := w.caps.MaxConcurrentGPU > 0 && w.activeGPU < w.caps.MaxConcurrentGPU && (sj.encoder == "copy" || len(w.gpuCandidatesLocked()) > 0)
	canCPU := w.caps.MaxConcurrentCPU > 0 && w.activeCPU < w.caps.MaxConcurrentCPU && (sj.encoder == "copy" || len(w.cpuCandidatesLocked()) > 0)

	switch {
	case sj.isGPU && canGPU:
		w.activeGPU++
	case !sj.isGPU && canCPU:
		w.activeCPU++
	case sj.encoder == "copy" && canGPU:
		sj.isGPU = true
		w.activeGPU++
	case sj.encoder == "copy" && canCPU:
		sj.isGPU = false
		w.activeCPU++
	default:
		return nil
	}

	w.stagedJob = nil
	if entry, ok := w.activeJobs[sj.claim.Job.ID]; ok {
		entry.isPrefetch = false
		entry.expectedOutputBytes = sj.claim.Job.SourceSizeBytes
	}
	return sj
}

func (w *Worker) sendSlotStatus() {
	w.mu.RLock()
	if !w.connected {
		w.mu.RUnlock()
		return
	}
	status := protocol.NodeStatusOnline
	reason := ""
	if w.isPausedLocked() {
		status = protocol.NodeStatusPausedCourtesy
		reason = w.effectivePauseReasonLocked()
	}
	activeGPU := w.activeGPU
	activeCPU := w.activeCPU
	w.mu.RUnlock()

	w.sendWS(protocol.NodeWSMessage{
		Type:        "status",
		NodeID:      w.nodeID,
		Status:      status,
		PauseReason: reason,
		ActiveGPU:   activeGPU,
		ActiveCPU:   activeCPU,
	})
}

func (w *Worker) tryClaimSlots(ctx context.Context) {
	// 1. Start an already-staged job immediately if its encoder slot is free.
	for {
		if ctx.Err() != nil {
			return
		}
		sj := w.tryPopStagedIntoSlot()
		if sj == nil {
			break
		}
		w.sendSlotStatus()
		go w.runEncodeAndQueueUpload(ctx, sj)
		w.triggerTransfer()
	}

	// 2. Fill remaining GPU slots directly before CPU slots.
	for {
		if ctx.Err() != nil {
			return
		}
		encs, ok := w.reserveGPUSlot()
		if !ok {
			break
		}
		claim, err := w.claimJob(ctx, encs, false)
		if err != nil || claim == nil {
			w.releaseSlot(true)
			break
		}
		w.sendSlotStatus()
		selectedEnc := claim.Encoder
		if selectedEnc == "" {
			selectedEnc = encs[0]
		}
		go w.executeJob(ctx, claim, selectedEnc, true)
	}

	// 3. Fill remaining CPU slots (which can also pick up AV1 jobs if GPU is HEVC-only).
	for {
		if ctx.Err() != nil {
			return
		}
		encs, ok := w.reserveCPUSlot()
		if !ok {
			return
		}
		claim, err := w.claimJob(ctx, encs, false)
		if err != nil || claim == nil {
			w.releaseSlot(false)
			return
		}
		w.sendSlotStatus()
		selectedEnc := claim.Encoder
		if selectedEnc == "" {
			selectedEnc = encs[0]
		}
		go w.executeJob(ctx, claim, selectedEnc, false)
	}
}

func filterDisabledEncoders(candidates, disabled []string) []string {
	if len(disabled) == 0 {
		return candidates
	}
	disabledSet := make(map[string]bool, len(disabled))
	for _, d := range disabled {
		e := strings.ToLower(strings.TrimSpace(d))
		if e != "" {
			disabledSet[e] = true
		}
	}
	out := make([]string, 0, len(candidates))
	for _, c := range candidates {
		if !disabledSet[strings.ToLower(c)] {
			out = append(out, c)
		}
	}
	return out
}

func (w *Worker) gpuCandidatesLocked() []string {
	var candidates []string
	if w.detectedCaps.NVENC {
		candidates = append(candidates, "hevc_nvenc")
	}
	if w.detectedCaps.AV1NVENC {
		candidates = append(candidates, "av1_nvenc")
	}
	if w.detectedCaps.QSV {
		candidates = append(candidates, "hevc_qsv")
	}
	if w.detectedCaps.AV1QSV {
		candidates = append(candidates, "av1_qsv")
	}
	return filterDisabledEncoders(candidates, w.routingRules.DisabledEncoders)
}

func (w *Worker) cpuCandidatesLocked() []string {
	var candidates []string
	if w.detectedCaps.CPU {
		candidates = append(candidates, "libx265")
	}
	if w.detectedCaps.AV1CPU {
		candidates = append(candidates, "libsvtav1")
	}
	return filterDisabledEncoders(candidates, w.routingRules.DisabledEncoders)
}

func (w *Worker) reserveGPUSlot() ([]string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !w.connected || w.isPausedLocked() || w.updating || w.activeGPU >= w.caps.MaxConcurrentGPU {
		return nil, false
	}

	candidates := w.gpuCandidatesLocked()
	if len(candidates) == 0 {
		return nil, false
	}
	w.activeGPU++
	return candidates, true
}

func (w *Worker) reserveCPUSlot() ([]string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !w.connected || w.isPausedLocked() || w.updating || w.activeCPU >= w.caps.MaxConcurrentCPU {
		return nil, false
	}

	candidates := w.cpuCandidatesLocked()
	if len(candidates) == 0 {
		return nil, false
	}
	w.activeCPU++
	return candidates, true
}

// reserveSlot preserves compatibility for unit tests reserving a single slot (GPU preferred, then CPU).
func (w *Worker) reserveSlot() (encoder string, isGPU bool, ok bool) {
	if encs, ok := w.reserveGPUSlot(); ok {
		return encs[0], true, true
	}
	if encs, ok := w.reserveCPUSlot(); ok {
		return encs[0], false, true
	}
	return "", false, false
}

func (w *Worker) releaseSlot(isGPU bool) {
	w.mu.Lock()
	released := false
	if isGPU && w.activeGPU > 0 {
		w.activeGPU--
		released = true
	} else if !isGPU && w.activeCPU > 0 {
		w.activeCPU--
		released = true
	}
	w.mu.Unlock()
	if released {
		w.sendSlotStatus()
	}
}

func (w *Worker) effectiveScratchStorage() *protocol.NodeStorage {
	st := MeasureScratchStorage(w.cfg.ScratchDir)
	if st == nil {
		return nil
	}
	var reserved int64
	w.mu.RLock()
	for _, entry := range w.activeJobs {
		if !entry.isPrefetch && entry.expectedOutputBytes > 0 {
			reserved += entry.expectedOutputBytes
		}
	}
	w.mu.RUnlock()
	if reserved > 0 {
		if st.FreeBytes > reserved {
			st.FreeBytes -= reserved
		} else {
			st.FreeBytes = 0
		}
	}
	return st
}

func (w *Worker) claimJob(ctx context.Context, encoders []string, isPrefetch bool) (*protocol.ClaimResponse, error) {
	if len(encoders) == 0 {
		return nil, nil
	}
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	body, _ := json.Marshal(protocol.ClaimRequest{
		Encoder:    encoders[0],
		Encoders:   encoders,
		Storage:    w.effectiveScratchStorage(),
		IsPrefetch: isPrefetch,
	})
	u := fmt.Sprintf("%s/api/nodes/%s/claim", strings.TrimRight(w.cfg.ControllerURL, "/"), url.PathEscape(w.nodeID))
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+w.cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := w.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("claim HTTP %d", resp.StatusCode)
	}

	var claim protocol.ClaimResponse
	if err := json.NewDecoder(resp.Body).Decode(&claim); err != nil {
		return nil, err
	}
	return &claim, nil
}

func (w *Worker) executeJob(parentCtx context.Context, claim *protocol.ClaimResponse, encoder string, isGPU bool) {
	jobCtx, cancel := context.WithCancel(parentCtx)
	jobID := claim.Job.ID
	scratchJobDir := filepath.Join(w.cfg.ScratchDir, strconv.FormatInt(jobID, 10))

	w.mu.Lock()
	w.activeJobs[jobID] = &activeJobEntry{
		cancel:              cancel,
		expectedOutputBytes: claim.Job.SourceSizeBytes,
	}
	w.mu.Unlock()
	w.emitState()

	delegated := false
	defer func() {
		if !delegated {
			cancel()
			w.mu.Lock()
			delete(w.activeJobs, jobID)
			w.mu.Unlock()
			w.releaseSlot(isGPU)
			w.emitState()
			_ = os.RemoveAll(scratchJobDir)
			w.triggerClaim()
		}
	}()

	// 1. Acquire source (mapped local path or HTTP Range download)
	w.mu.RLock()
	mappings := append([]protocol.PathMapping(nil), w.pathMappings...)
	w.mu.RUnlock()

	inputPath, mapped := ResolveMappedPath(claim.SourceFullPath, mappings, claim.Job.SourceSizeBytes)
	var downloadSec float64
	if !mapped {
		dlStart := time.Now()
		w.sendTransferProgress(jobID, protocol.JobStatusTransferring, TransferProgress{TotalBytes: claim.Job.SourceSizeBytes}, encoder)
		var err error
		for attempt := 1; attempt <= 2; attempt++ {
			inputPath, err = DownloadSourceWithProgress(jobCtx, w.httpClient, w.cfg.ControllerURL, w.cfg.APIKey, jobID, scratchJobDir, claim.Job.SourceSizeBytes, func(p TransferProgress) {
				w.sendTransferProgress(jobID, protocol.JobStatusTransferring, p, encoder)
			})
			if err == nil {
				break
			}
			if jobCtx.Err() != nil {
				return
			}
			time.Sleep(time.Second)
		}
		downloadSec = time.Since(dlStart).Seconds()
		if err != nil {
			w.reportFailWithTelemetry(jobID, "download source failed: "+err.Error(), encoder, downloadSec, 0, 0, 0)
			return
		}
	}

	if err := os.MkdirAll(scratchJobDir, 0o755); err != nil {
		w.reportFailWithTelemetry(jobID, "create scratch dir: "+err.Error(), encoder, downloadSec, 0, 0, 0)
		return
	}

	sj := &stagedJob{
		claim:         claim,
		encoder:       encoder,
		isGPU:         isGPU,
		inputPath:     inputPath,
		scratchJobDir: scratchJobDir,
		mapped:        mapped,
		downloadSec:   downloadSec,
		ctx:           jobCtx,
		cancel:        cancel,
	}
	delegated = true

	// Download finished (or mapped locally): wake transfer lane so next job can prefetch while encoding.
	w.triggerTransfer()
	w.runEncodeAndQueueUpload(parentCtx, sj)
}

func (w *Worker) runEncodeAndQueueUpload(parentCtx context.Context, sj *stagedJob) {
	claim := sj.claim
	jobID := claim.Job.ID
	encoder := sj.encoder
	outputPath := filepath.Join(sj.scratchJobDir, "output.mkv")

	handedOffToUpload := false
	defer func() {
		if !handedOffToUpload {
			sj.cancel()
			w.mu.Lock()
			delete(w.activeJobs, jobID)
			w.mu.Unlock()
			w.releaseSlot(sj.isGPU)
			w.emitState()
			_ = os.RemoveAll(sj.scratchJobDir)
			w.triggerClaim()
			w.triggerTransfer()
		}
	}()

	// Ensure scratchJobDir exists for both cold-start and staged runs.
	if err := os.MkdirAll(sj.scratchJobDir, 0o755); err != nil {
		w.reportFail(jobID, "create scratch dir: "+err.Error())
		return
	}

	// 2. Encode with FFmpeg (detecting black bars first when enabled)
	var cropFilter string
	if claim.CropBlackBars && !claim.Job.StreamMap.VideoCopy {
		var cropErr error
		cropFilter, cropErr = media.DetectCrop(
			sj.ctx,
			sj.inputPath,
			claim.Job.DurationSec,
			claim.Job.StreamMap.VideoWidth,
			claim.Job.StreamMap.VideoHeight,
		)
		if parentCtx.Err() != nil || errors.Is(cropErr, context.Canceled) {
			return
		}
		if cropErr != nil {
			log.Printf("[node %s] job %d cropdetect failed (encoding uncropped): %v", w.cfg.Name, jobID, cropErr)
			cropFilter = ""
		} else if cropFilter != "" {
			log.Printf("[node %s] job %d detected black bars -> %s", w.cfg.Name, jobID, cropFilter)
		}
	}

	args, err := media.BuildEncodeArgsWithOptions(sj.inputPath, outputPath, claim.Job.StreamMap, media.EncodeOptions{
		Encoder:            encoder,
		Tier:               claim.QualityTier,
		CustomQuality:      claim.CustomQuality,
		CustomSpeed:        claim.CustomSpeed,
		MaxOutputHeight:    claim.MaxOutputHeight,
		CropFilter:         cropFilter,
		AudioMode:          claim.AudioMode,
		AudioCodec:         claim.AudioCodec,
		AudioDownmixStereo: claim.AudioDownmixStereo,
		ExtraArgs:          claim.ExtraFFmpegArgs,
		QSVDevice:          media.DetectDRIRenderDevice(),
	})
	if err != nil {
		w.reportFail(jobID, "build ffmpeg args: "+err.Error())
		return
	}

	w.mu.Lock()
	if entry, ok := w.activeJobs[jobID]; ok {
		entry.pausedTotal = 0
		entry.pausedAt = time.Time{}
	}
	w.mu.Unlock()

	encodeStart := time.Now()
	w.sendJobProgress(jobID, protocol.JobStatusEncoding, 0, 0, 0, encoder)
	avgFPS, runErr := w.runFFmpeg(sj.ctx, jobID, encoder, claim.Job.DurationSec, args)

	w.mu.RLock()
	var pausedDur time.Duration
	if entry, ok := w.activeJobs[jobID]; ok {
		pausedDur = entry.pausedTotal
		if entry.suspended && !entry.pausedAt.IsZero() {
			pausedDur += time.Since(entry.pausedAt)
		}
	}
	w.mu.RUnlock()
	encodeSec := (time.Since(encodeStart) - pausedDur).Seconds()
	if encodeSec < 0 {
		encodeSec = 0
	}

	if runErr != nil {
		if parentCtx.Err() != nil || errors.Is(runErr, context.Canceled) {
			return
		}
		w.reportFailWithTelemetry(jobID, runErr.Error(), encoder, sj.downloadSec, encodeSec, 0, avgFPS)
		return
	}

	// 3. Post-encode guardrail verification
	w.sendJobProgress(jobID, protocol.JobStatusVerifying, 100, 0, 0, encoder)
	if _, err := media.VerifyOutput(sj.ctx, outputPath, claim.Job.DurationSec); err != nil {
		w.reportFailWithTelemetry(jobID, "verification failed: "+err.Error(), encoder, sj.downloadSec, encodeSec, 0, avgFPS)
		return
	}

	outInfo, err := os.Stat(outputPath)
	if err != nil {
		w.reportFailWithTelemetry(jobID, "stat output.mkv: "+err.Error(), encoder, sj.downloadSec, encodeSec, 0, avgFPS)
		return
	}
	if claim.Job.StreamMap.VideoCopy {
		if claim.Job.SourceSizeBytes > 0 && outInfo.Size() > claim.Job.SourceSizeBytes {
			reason := "Cleaned output larger than source"
			log.Printf("[node %s] job %d skipped: %s", w.cfg.Name, jobID, reason)
			w.reportSkipWithTelemetry(jobID, reason, encoder, sj.downloadSec, encodeSec, avgFPS)
			return
		}
	} else if claim.Job.SourceSizeBytes > 0 && claim.MinSavingsPercent > 0 {
		savings := (1.0 - (float64(outInfo.Size()) / float64(claim.Job.SourceSizeBytes))) * 100.0
		if savings < claim.MinSavingsPercent {
			reason := fmt.Sprintf("Savings below threshold: %.1f%%", savings)
			log.Printf("[node %s] job %d skipped: %s", w.cfg.Name, jobID, reason)
			w.reportSkipWithTelemetry(jobID, reason, encoder, sj.downloadSec, encodeSec, avgFPS)
			return
		}
	}

	// Free downloaded input immediately before background upload.
	if !sj.mapped && sj.inputPath != "" {
		_ = os.Remove(sj.inputPath)
	}

	task := &uploadTask{
		jobID:         jobID,
		relativePath:  claim.Job.RelativePath,
		outputPath:    outputPath,
		outputSize:    outInfo.Size(),
		encoder:       encoder,
		scratchJobDir: sj.scratchJobDir,
		downloadSec:   sj.downloadSec,
		encodeSec:     encodeSec,
		avgFPS:        avgFPS,
		ctx:           sj.ctx,
		cancel:        sj.cancel,
	}

	w.mu.Lock()
	if entry, ok := w.activeJobs[jobID]; ok {
		entry.expectedOutputBytes = 0
	}
	w.uploadQueue = append(w.uploadQueue, task)
	w.mu.Unlock()

	handedOffToUpload = true
	w.releaseSlot(sj.isGPU)
	w.emitState()
	w.triggerClaim()
	w.triggerTransfer()
}

func (w *Worker) transferLoop(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()

	for {
		w.runTransferStep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-w.transferWakeCh:
		}
	}
}

func (w *Worker) runTransferStep(ctx context.Context) {
	// Priority 1: drain finished uploads first so disk space & completed jobs commit promptly.
	for {
		if ctx.Err() != nil {
			return
		}
		if !w.runNextUpload(ctx) {
			break
		}
	}

	// Priority 2: prefetch 1 job ahead only when upload queue is empty.
	if ctx.Err() == nil {
		w.tryPrefetchNext(ctx)
	}
}

func (w *Worker) runNextUpload(ctx context.Context) bool {
	w.mu.Lock()
	if len(w.uploadQueue) == 0 {
		w.mu.Unlock()
		return false
	}
	task := w.uploadQueue[0]
	w.uploadQueue = w.uploadQueue[1:]
	w.activeUpload = task
	w.mu.Unlock()

	defer func() {
		task.cancel()
		w.mu.Lock()
		if w.activeUpload == task {
			w.activeUpload = nil
		}
		delete(w.activeJobs, task.jobID)
		w.mu.Unlock()
		_ = os.RemoveAll(task.scratchJobDir)
		w.emitState()
		w.triggerClaim()
	}()

	if task.ctx.Err() != nil || ctx.Err() != nil {
		return true
	}

	uploadStart := time.Now()
	w.sendTransferProgress(task.jobID, protocol.JobStatusUploading, TransferProgress{TotalBytes: task.outputSize}, task.encoder)
	err := UploadResultWithTelemetry(task.ctx, w.httpClient, w.cfg.ControllerURL, w.cfg.APIKey, task.jobID, task.outputPath, task.encoder, UploadTelemetry{
		NodeID:      w.nodeID,
		DownloadSec: task.downloadSec,
		EncodeSec:   task.encodeSec,
		AvgFPS:      task.avgFPS,
	}, func(p TransferProgress) {
		w.sendTransferProgress(task.jobID, protocol.JobStatusUploading, p, task.encoder)
	})
	uploadSec := time.Since(uploadStart).Seconds()
	if err != nil {
		if task.ctx.Err() == nil && ctx.Err() == nil {
			w.reportFailWithTelemetry(task.jobID, "upload result failed: "+err.Error(), task.encoder, task.downloadSec, task.encodeSec, uploadSec, task.avgFPS)
		}
		return true
	}
	log.Printf("[node %s] job %d completed (%s)", w.cfg.Name, task.jobID, task.relativePath)
	return true
}

func (w *Worker) tryPrefetchNext(ctx context.Context) {
	w.mu.Lock()
	if !w.connected || w.isPausedLocked() || w.updating || w.routingRules.DisablePrefetch {
		w.mu.Unlock()
		return
	}
	if w.stagedJob != nil || w.prefetching || len(w.uploadQueue) > 0 || w.activeUpload != nil {
		w.mu.Unlock()
		return
	}
	var encs []string
	var isGPU bool
	switch {
	case w.caps.MaxConcurrentGPU > 0 && w.activeGPU >= w.caps.MaxConcurrentGPU:
		if gpuEncs := w.gpuCandidatesLocked(); len(gpuEncs) > 0 {
			encs = gpuEncs
			isGPU = true
		}
	case w.caps.MaxConcurrentCPU > 0 && w.activeCPU >= w.caps.MaxConcurrentCPU:
		if cpuEncs := w.cpuCandidatesLocked(); len(cpuEncs) > 0 {
			encs = cpuEncs
			isGPU = false
		}
	}
	if len(encs) == 0 {
		w.mu.Unlock()
		return
	}

	pfCtx, pfCancel := context.WithCancel(ctx)
	w.prefetching = true
	w.prefetchCancel = pfCancel
	mappings := append([]protocol.PathMapping(nil), w.pathMappings...)
	w.mu.Unlock()

	clearPrefetchFlag := func() {
		pfCancel()
		w.mu.Lock()
		w.prefetching = false
		w.prefetchCancel = nil
		w.mu.Unlock()
	}

	claim, err := w.claimJob(pfCtx, encs, true)
	if err != nil || claim == nil {
		clearPrefetchFlag()
		return
	}

	selectedEnc := claim.Encoder
	if selectedEnc == "" {
		selectedEnc = encs[0]
	}
	jobID := claim.Job.ID
	scratchJobDir := filepath.Join(w.cfg.ScratchDir, strconv.FormatInt(jobID, 10))
	jobCtx, jobCancel := context.WithCancel(ctx)

	w.mu.Lock()
	w.activeJobs[jobID] = &activeJobEntry{
		cancel:     jobCancel,
		isPrefetch: true,
	}
	w.mu.Unlock()

	shouldAbort := func() bool {
		if pfCtx.Err() != nil || jobCtx.Err() != nil || ctx.Err() != nil {
			return true
		}
		w.mu.RLock()
		updating := w.updating
		w.mu.RUnlock()
		return updating
	}

	abortPrefetch := func() {
		jobCancel()
		w.mu.Lock()
		delete(w.activeJobs, jobID)
		w.prefetching = false
		w.prefetchCancel = nil
		w.mu.Unlock()
		pfCancel()
		_ = os.RemoveAll(scratchJobDir)
		w.releaseJob(jobID)
		w.emitState()
	}

	inputPath, mapped := ResolveMappedPath(claim.SourceFullPath, mappings, claim.Job.SourceSizeBytes)
	var downloadSec float64
	if !mapped {
		dlStart := time.Now()
		w.sendTransferProgress(jobID, protocol.JobStatusTransferring, TransferProgress{TotalBytes: claim.Job.SourceSizeBytes}, selectedEnc)
		var dlErr error
		for attempt := 1; attempt <= 2; attempt++ {
			dlCtx, dlCancel := context.WithCancel(jobCtx)
			stopFwd := context.AfterFunc(pfCtx, dlCancel)
			inputPath, dlErr = DownloadSourceWithProgress(dlCtx, w.httpClient, w.cfg.ControllerURL, w.cfg.APIKey, jobID, scratchJobDir, claim.Job.SourceSizeBytes, func(p TransferProgress) {
				w.sendTransferProgress(jobID, protocol.JobStatusTransferring, p, selectedEnc)
			})
			stopFwd()
			dlCancel()
			if dlErr == nil {
				break
			}
			if shouldAbort() {
				abortPrefetch()
				return
			}
			time.Sleep(time.Second)
		}
		downloadSec = time.Since(dlStart).Seconds()
		if dlErr != nil {
			if shouldAbort() {
				abortPrefetch()
				return
			}
			jobCancel()
			w.mu.Lock()
			delete(w.activeJobs, jobID)
			w.prefetching = false
			w.prefetchCancel = nil
			w.mu.Unlock()
			pfCancel()
			_ = os.RemoveAll(scratchJobDir)
			w.reportFailWithTelemetry(jobID, "download source failed: "+dlErr.Error(), selectedEnc, downloadSec, 0, 0, 0)
			w.emitState()
			return
		}
	}

	if shouldAbort() {
		abortPrefetch()
		return
	}

	sj := &stagedJob{
		claim:         claim,
		encoder:       selectedEnc,
		isGPU:         isGPU,
		inputPath:     inputPath,
		scratchJobDir: scratchJobDir,
		mapped:        mapped,
		downloadSec:   downloadSec,
		ctx:           jobCtx,
		cancel:        jobCancel,
	}

	w.mu.Lock()
	w.stagedJob = sj
	w.prefetching = false
	w.prefetchCancel = nil
	w.mu.Unlock()
	pfCancel()

	w.sendJobProgress(jobID, protocol.JobStatusStaged, 100, 0, 0, selectedEnc)
	w.emitState()
	w.triggerClaim()
}

func (w *Worker) releaseStagedAndPrefetch() {
	w.mu.Lock()
	pfCancel := w.prefetchCancel
	sj := w.stagedJob
	w.stagedJob = nil
	if sj != nil {
		delete(w.activeJobs, sj.claim.Job.ID)
	}
	w.mu.Unlock()

	if pfCancel != nil {
		pfCancel()
	}
	if sj != nil {
		sj.cancel()
		_ = os.RemoveAll(sj.scratchJobDir)
		w.releaseJob(sj.claim.Job.ID)
		w.emitState()
	}
}

func (w *Worker) runFFmpeg(ctx context.Context, jobID int64, encoder string, durationSec float64, args []string) (float64, error) {
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	setProcessGroup(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return 0, err
	}

	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("start ffmpeg: %w", err)
	}

	pid := cmd.Process.Pid
	w.mu.Lock()
	if entry, ok := w.activeJobs[jobID]; ok {
		entry.pid = pid
		if w.isPausedLocked() {
			if err := courtesy.SuspendProcess(pid); err == nil {
				entry.suspended = true
				entry.pausedAt = time.Now()
			}
		}
	}
	w.mu.Unlock()

	defer func() {
		now := time.Now()
		w.mu.Lock()
		if entry, ok := w.activeJobs[jobID]; ok {
			if entry.suspended && entry.pid > 0 {
				_ = courtesy.ResumeProcess(entry.pid)
				if !entry.pausedAt.IsZero() {
					entry.pausedTotal += now.Sub(entry.pausedAt)
					entry.pausedAt = time.Time{}
				}
				entry.suspended = false
			}
			entry.pid = 0
		}
		w.mu.Unlock()
	}()

	// Tail stderr (last 4KB)
	stderrTail := &tailBuffer{max: 4096}
	stderrDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(stderrTail, stderr)
		close(stderrDone)
	}()

	var state media.ProgressState
	var fpsSum float64
	var fpsCount int
	lastEmit := time.Time{}
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		if media.ParseProgressLine(scanner.Text(), durationSec, &state) {
			if state.FPS > 0 {
				fpsSum += state.FPS
				fpsCount++
			}
			now := time.Now()
			if now.Sub(lastEmit) >= 500*time.Millisecond {
				lastEmit = now
				w.sendJobProgress(jobID, protocol.JobStatusEncoding, state.Percent, state.FPS, state.ETASec, encoder)
			}
		}
	}

	var avgFPS float64
	if fpsCount > 0 {
		avgFPS = fpsSum / float64(fpsCount)
	}

	<-stderrDone
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return avgFPS, ctx.Err()
		}
		msg := strings.TrimSpace(stderrTail.String())
		if msg == "" {
			msg = err.Error()
		}
		return avgFPS, fmt.Errorf("ffmpeg failed: %s", msg)
	}
	return avgFPS, nil
}

func (w *Worker) sendJobProgress(jobID int64, status protocol.JobStatus, pct, fps float64, etaSec int, encoder string) {
	w.sendWS(protocol.NodeWSMessage{
		Type:            "progress",
		NodeID:          w.nodeID,
		JobID:           jobID,
		JobStatus:       status,
		ProgressPercent: pct,
		FPS:             fps,
		ETASec:          etaSec,
		EncoderUsed:     encoder,
	})
}

func (w *Worker) sendTransferProgress(jobID int64, status protocol.JobStatus, p TransferProgress, encoder string) {
	w.sendWS(protocol.NodeWSMessage{
		Type:                "progress",
		NodeID:              w.nodeID,
		JobID:               jobID,
		JobStatus:           status,
		ProgressPercent:     p.Percent,
		ETASec:              p.ETASec,
		TransferBytes:       p.BytesDone,
		TransferTotalBytes:  p.TotalBytes,
		TransferBytesPerSec: p.BytesPerSec,
		EncoderUsed:         encoder,
	})
}

func (w *Worker) reportSkip(jobID int64, reason string) {
	w.reportSkipWithTelemetry(jobID, reason, "", 0, 0, 0)
}

func (w *Worker) reportSkipWithTelemetry(jobID int64, reason, encoder string, downloadSec, encodeSec, avgFPS float64) {
	w.postJobJSON(jobID, "skip", protocol.SkipReport{
		Reason:      reason,
		NodeID:      w.nodeID,
		EncoderUsed: encoder,
		DownloadSec: downloadSec,
		EncodeSec:   encodeSec,
		AvgFPS:      avgFPS,
	})
}

func (w *Worker) reportFail(jobID int64, errMsg string) {
	w.reportFailWithTelemetry(jobID, errMsg, "", 0, 0, 0, 0)
}

func (w *Worker) reportFailWithTelemetry(jobID int64, errMsg, encoder string, downloadSec, encodeSec, uploadSec, avgFPS float64) {
	w.postJobJSON(jobID, "fail", protocol.FailReport{
		Error:       errMsg,
		NodeID:      w.nodeID,
		EncoderUsed: encoder,
		DownloadSec: downloadSec,
		EncodeSec:   encodeSec,
		UploadSec:   uploadSec,
		AvgFPS:      avgFPS,
	})
}

func (w *Worker) releaseJob(jobID int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	data, _ := json.Marshal(protocol.ReleaseReport{NodeID: w.nodeID})
	u := fmt.Sprintf("%s/api/jobs/%d/release", strings.TrimRight(w.cfg.ControllerURL, "/"), jobID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(data))
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+w.cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.httpClient.Do(req)
	if err == nil {
		resp.Body.Close()
	}
}

func (w *Worker) postJobJSON(jobID int64, action string, payload any) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	data, _ := json.Marshal(payload)
	u := fmt.Sprintf("%s/api/jobs/%d/%s", strings.TrimRight(w.cfg.ControllerURL, "/"), jobID, action)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(data))
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+w.cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.httpClient.Do(req)
	if err == nil {
		resp.Body.Close()
	}
}

func (w *Worker) sendWS(msg protocol.NodeWSMessage) {
	w.wsMu.Lock()
	ch := w.wsSend
	w.wsMu.Unlock()
	if ch == nil {
		return
	}
	defer func() { _ = recover() }()
	select {
	case ch <- msg:
	default:
	}
}

func buildWSURL(controllerURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(controllerURL))
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http", "":
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/ws/node"
	return u.String(), nil
}

// LoadOrCreateNodeID returns the persistent UUID stored in <scratchDir>/node.id.
func LoadOrCreateNodeID(scratchDir string) (string, error) {
	if err := os.MkdirAll(scratchDir, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(scratchDir, "node.id")
	if b, err := os.ReadFile(p); err == nil {
		if id := strings.TrimSpace(string(b)); id != "" {
			return id, nil
		}
	}
	id := uuid.NewString()
	if err := os.WriteFile(p, []byte(id+"\n"), 0o644); err != nil {
		return "", err
	}
	return id, nil
}

// PairWithController requests cluster approval from the Controller's Web UI
// and polls until approved, returning the issued API key.
func PairWithController(
	ctx context.Context,
	controllerURL, nodeID, name string,
	caps protocol.Capabilities,
	onCode func(code string),
) (string, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	base := strings.TrimRight(controllerURL, "/")

	for {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}

		reqPayload, _ := json.Marshal(protocol.PairRequest{
			NodeID:       nodeID,
			Name:         name,
			OS:           runtime.GOOS,
			Arch:         runtime.GOARCH,
			Capabilities: caps,
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/pair/request", bytes.NewReader(reqPayload))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			log.Printf("[pair] request to %s failed: %v (retrying in 3s)", base, err)
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(3 * time.Second):
				continue
			}
		}

		var pr protocol.PairResponse
		decErr := json.NewDecoder(resp.Body).Decode(&pr)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || decErr != nil || pr.PairID == "" {
			log.Printf("[pair] unexpected response (%d): retrying in 3s", resp.StatusCode)
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(3 * time.Second):
				continue
			}
		}

		log.Printf("[pair] waiting for Web UI approval at %s (verification code: %s)", base, pr.Code)
		if onCode != nil {
			onCode(pr.Code)
		}

		// Poll status until approved, rejected, or expired.
		for {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(2 * time.Second):
			}

			pollURL := fmt.Sprintf("%s/api/pair/status/%s?node_id=%s", base, url.PathEscape(pr.PairID), url.QueryEscape(nodeID))
			pReq, err := http.NewRequestWithContext(ctx, http.MethodGet, pollURL, nil)
			if err != nil {
				continue
			}
			pResp, err := client.Do(pReq)
			if err != nil {
				continue
			}
			var st protocol.PairStatusResponse
			_ = json.NewDecoder(pResp.Body).Decode(&st)
			_ = pResp.Body.Close()

			switch st.Status {
			case "approved":
				if st.APIKey != "" {
					return st.APIKey, nil
				}
			case "rejected":
				return "", errors.New("pairing request was rejected in Web UI")
			case "expired":
				// Break inner loop to create a fresh pairing request.
				break
			default:
				continue
			}
			break
		}
	}
}

func loadCachedConfig(scratchDir string) (*protocol.NodeConfigUpdate, error) {
	b, err := os.ReadFile(filepath.Join(scratchDir, "config_cache.json"))
	if err != nil {
		return nil, err
	}
	var cfg protocol.NodeConfigUpdate
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func saveCachedConfig(scratchDir string, cfg protocol.NodeConfigUpdate) error {
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(scratchDir, "config_cache.json"), b, 0o644)
}

type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-t.max:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}
