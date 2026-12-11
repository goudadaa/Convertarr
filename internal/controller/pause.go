package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"convertarr/internal/database"
	"convertarr/internal/protocol"
)

const (
	settingClusterPaused   = "cluster_paused"
	settingClusterPausedAt = "cluster_paused_at"
	settingClusterResumeAt = "cluster_resume_at"
	settingPausedNodes     = "paused_nodes"
)

// PauseManager manages persistent cluster-wide and per-node pause state,
// including optional timed auto-resume for global pauses.
type PauseManager struct {
	repo *database.Repository
	hub  *Hub

	mu          sync.Mutex
	paused      bool
	pausedAt    *time.Time
	resumeAt    *time.Time
	timer       *time.Timer
	timerGen    uint64
	pausedNodes map[string]bool
}

func NewPauseManager(repo *database.Repository, hub *Hub) *PauseManager {
	pm := &PauseManager{
		repo:        repo,
		hub:         hub,
		pausedNodes: make(map[string]bool),
	}
	pm.loadFromDB()
	return pm
}

func (pm *PauseManager) loadFromDB() {
	if raw, err := pm.repo.GetSetting(settingPausedNodes); err == nil && raw != "" {
		var m map[string]bool
		if err := json.Unmarshal([]byte(raw), &m); err == nil {
			for k, v := range m {
				if v {
					pm.pausedNodes[k] = true
				}
			}
		}
	}

	rawPaused, err := pm.repo.GetSetting(settingClusterPaused)
	if err != nil || (rawPaused != "1" && rawPaused != "true") {
		return
	}

	var pausedAtPtr *time.Time
	if rawAt, err := pm.repo.GetSetting(settingClusterPausedAt); err == nil && rawAt != "" {
		if t, err := time.Parse(time.RFC3339Nano, rawAt); err == nil {
			u := t.UTC()
			pausedAtPtr = &u
		}
	}

	var resumeAtPtr *time.Time
	if rawRes, err := pm.repo.GetSetting(settingClusterResumeAt); err == nil && rawRes != "" {
		if t, err := time.Parse(time.RFC3339Nano, rawRes); err == nil {
			u := t.UTC()
			resumeAtPtr = &u
		}
	}

	now := time.Now().UTC()
	if resumeAtPtr != nil && !resumeAtPtr.After(now) {
		// Timed pause expired while Controller was offline.
		_ = pm.persistClusterStateLocked(false, nil, nil)
		return
	}

	pm.paused = true
	pm.pausedAt = pausedAtPtr
	pm.resumeAt = resumeAtPtr
	if resumeAtPtr != nil {
		pm.armTimerLocked(time.Until(*resumeAtPtr))
	}
}

func (pm *PauseManager) Stop() {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	if pm.timer != nil {
		pm.timer.Stop()
		pm.timer = nil
	}
	pm.timerGen++
}

func (pm *PauseManager) armTimerLocked(d time.Duration) {
	if pm.timer != nil {
		pm.timer.Stop()
		pm.timer = nil
	}
	if d <= 0 {
		return
	}
	pm.timerGen++
	gen := pm.timerGen
	pm.timer = time.AfterFunc(d, func() {
		pm.mu.Lock()
		if pm.timerGen != gen || !pm.paused {
			pm.mu.Unlock()
			return
		}
		pm.mu.Unlock()
		log.Printf("[pause] scheduled auto-resume timer expired; resuming cluster")
		if _, err := pm.SetClusterPause(false, 0); err != nil {
			log.Printf("[pause] auto-resume error: %v", err)
		}
	})
}

func (pm *PauseManager) persistClusterStateLocked(paused bool, pausedAt, resumeAt *time.Time) error {
	val := "0"
	if paused {
		val = "1"
	}
	if err := pm.repo.SetSetting(settingClusterPaused, val); err != nil {
		return err
	}
	pausedAtStr := ""
	if paused && pausedAt != nil {
		pausedAtStr = pausedAt.UTC().Format(time.RFC3339Nano)
	}
	if err := pm.repo.SetSetting(settingClusterPausedAt, pausedAtStr); err != nil {
		return err
	}
	resumeAtStr := ""
	if paused && resumeAt != nil {
		resumeAtStr = resumeAt.UTC().Format(time.RFC3339Nano)
	}
	return pm.repo.SetSetting(settingClusterResumeAt, resumeAtStr)
}

func (pm *PauseManager) persistPausedNodesLocked() error {
	b, err := json.Marshal(pm.pausedNodes)
	if err != nil {
		return err
	}
	return pm.repo.SetSetting(settingPausedNodes, string(b))
}

func (pm *PauseManager) snapshotLocked() protocol.ClusterPauseState {
	st := protocol.ClusterPauseState{Paused: pm.paused}
	if pm.pausedAt != nil {
		t := *pm.pausedAt
		st.PausedAt = &t
	}
	if pm.resumeAt != nil {
		t := *pm.resumeAt
		st.ResumeAt = &t
	}
	return st
}

// ClusterState returns the current global pause state, defensively clearing expired timers.
func (pm *PauseManager) ClusterState() protocol.ClusterPauseState {
	pm.mu.Lock()
	expired := pm.paused && pm.resumeAt != nil && !pm.resumeAt.After(time.Now().UTC())
	if !expired {
		st := pm.snapshotLocked()
		pm.mu.Unlock()
		return st
	}
	pm.mu.Unlock()

	if st, err := pm.SetClusterPause(false, 0); err == nil {
		return st
	}
	return protocol.ClusterPauseState{Paused: false}
}

// SetClusterPause pauses or resumes all cluster transcoding, optionally with a timed auto-resume.
func (pm *PauseManager) SetClusterPause(paused bool, duration time.Duration) (protocol.ClusterPauseState, error) {
	pm.mu.Lock()
	if pm.timer != nil {
		pm.timer.Stop()
		pm.timer = nil
	}
	pm.timerGen++

	var pausedAtPtr *time.Time
	var resumeAtPtr *time.Time
	if paused {
		now := time.Now().UTC()
		pausedAtPtr = &now
		if duration > 0 {
			res := now.Add(duration)
			resumeAtPtr = &res
			pm.armTimerLocked(duration)
		}
	}

	if err := pm.persistClusterStateLocked(paused, pausedAtPtr, resumeAtPtr); err != nil {
		pm.mu.Unlock()
		return protocol.ClusterPauseState{}, err
	}

	pm.paused = paused
	pm.pausedAt = pausedAtPtr
	pm.resumeAt = resumeAtPtr
	state := pm.snapshotLocked()
	pm.mu.Unlock()

	if pm.hub != nil {
		pm.hub.EmitClusterPause(state)
		for _, nodeID := range pm.hub.ConnectedNodeIDs() {
			pm.syncConnectedNode(nodeID)
		}
		pm.hub.EmitStatsUpdate()
	}

	if paused {
		if duration > 0 {
			log.Printf("[pause] cluster globally paused for %s", duration)
		} else {
			log.Printf("[pause] cluster globally paused indefinitely")
		}
	} else {
		log.Printf("[pause] cluster globally resumed")
	}

	return state, nil
}

// SetNodePause toggles a per-node Web UI pause and syncs config immediately.
func (pm *PauseManager) SetNodePause(nodeID string, paused bool) (*protocol.Node, error) {
	if _, err := pm.repo.GetNode(nodeID); err != nil {
		return nil, err
	}

	pm.mu.Lock()
	if paused {
		pm.pausedNodes[nodeID] = true
	} else {
		delete(pm.pausedNodes, nodeID)
	}
	if err := pm.persistPausedNodesLocked(); err != nil {
		pm.mu.Unlock()
		return nil, err
	}
	pm.mu.Unlock()

	if pm.hub != nil && pm.hub.IsNodeConnected(nodeID) {
		pm.syncConnectedNode(nodeID)
		pm.hub.EmitStatsUpdate()
	} else if pm.hub != nil {
		if node, err := pm.repo.GetNode(nodeID); err == nil {
			pm.hub.EmitNodeUpdate(node)
		}
	}

	node, err := pm.repo.GetNode(nodeID)
	if err != nil {
		return nil, err
	}
	if pm.hub != nil {
		pm.hub.EnrichNode(node)
	}
	return node, nil
}

// ClearNodePause forgets any persisted per-node pause entry when a node is removed.
func (pm *PauseManager) ClearNodePause(nodeID string) {
	pm.mu.Lock()
	if !pm.pausedNodes[nodeID] {
		pm.mu.Unlock()
		return
	}
	delete(pm.pausedNodes, nodeID)
	_ = pm.persistPausedNodesLocked()
	pm.mu.Unlock()
}

func (pm *PauseManager) IsNodeManuallyPaused(nodeID string) bool {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	return pm.pausedNodes[nodeID]
}

func (pm *PauseManager) IsNodePaused(nodeID string) bool {
	paused, _ := pm.EffectiveNodePause(nodeID)
	return paused
}

// EffectiveNodePause resolves whether a node should be paused by Controller policy
// (global cluster pause first, then per-node Web UI pause) and its human-readable reason.
func (pm *PauseManager) EffectiveNodePause(nodeID string) (bool, string) {
	pm.mu.Lock()
	expired := pm.paused && pm.resumeAt != nil && !pm.resumeAt.After(time.Now().UTC())
	if !expired {
		if pm.paused {
			reason := "Cluster paused"
			if pm.resumeAt != nil {
				reason = fmt.Sprintf("Cluster paused until %s", pm.resumeAt.Local().Format("15:04"))
			}
			pm.mu.Unlock()
			return true, reason
		}
		nodePaused := pm.pausedNodes[nodeID]
		pm.mu.Unlock()
		if nodePaused {
			return true, "Paused from Web UI"
		}
		return false, ""
	}
	pm.mu.Unlock()

	_, _ = pm.SetClusterPause(false, 0)
	pm.mu.Lock()
	nodePaused := pm.pausedNodes[nodeID]
	pm.mu.Unlock()
	if nodePaused {
		return true, "Paused from Web UI"
	}
	return false, ""
}

func (pm *PauseManager) syncConnectedNode(nodeID string) {
	effPaused, reason := pm.EffectiveNodePause(nodeID)
	if effPaused {
		if err := pm.repo.UpdateNodeHeartbeat(nodeID, protocol.NodeStatusPausedCourtesy, reason); err != nil && !errors.Is(err, database.ErrNotFound) {
			log.Printf("[pause] update node %s paused heartbeat error: %v", nodeID, err)
		}
	} else {
		// Mark online provisionally; nodes still locally paused via courtesy/tray reassert on their status reply.
		if err := pm.repo.UpdateNodeHeartbeat(nodeID, protocol.NodeStatusOnline, ""); err != nil && !errors.Is(err, database.ErrNotFound) {
			log.Printf("[pause] update node %s online heartbeat error: %v", nodeID, err)
		}
	}

	if node, err := pm.repo.GetNode(nodeID); err == nil {
		pm.hub.PushNodeConfig(node)
		pm.hub.EmitNodeUpdate(node)
	}
}
