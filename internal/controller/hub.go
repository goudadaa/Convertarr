package controller

import (
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"convertarr/internal/database"
	"convertarr/internal/protocol"

	"github.com/gorilla/websocket"
)

var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

type wsClient[T any] struct {
	conn *websocket.Conn
	send chan T
}

type liveTransfer struct {
	Bytes       int64
	Total       int64
	BytesPerSec float64
}

type liveNodeMeta struct {
	Version      string
	BinarySHA256 string
	InDocker     bool
	Updating     bool
}

// Hub manages real-time WebSocket connections for worker nodes (/ws/node) and browser UI (/ws/ui).
type Hub struct {
	repo     *database.Repository
	pairing  *PairingManager
	updater  *UpdateManager
	pauseMgr *PauseManager

	mu           sync.RWMutex
	nodeConns    map[string]*wsClient[protocol.NodeWSMessage]
	nodeSlots    map[string][2]int // [activeGPU, activeCPU]
	nodeStorage  map[string]protocol.NodeStorage
	nodeMeta     map[string]liveNodeMeta
	jobTransfers map[int64]liveTransfer
	uiConns      map[*wsClient[protocol.UIWSMessage]]struct{}
	lastProgress map[int64]time.Time
}

func NewHub(repo *database.Repository) *Hub {
	return &Hub{
		repo:         repo,
		nodeConns:    make(map[string]*wsClient[protocol.NodeWSMessage]),
		nodeSlots:    make(map[string][2]int),
		nodeStorage:  make(map[string]protocol.NodeStorage),
		nodeMeta:     make(map[string]liveNodeMeta),
		jobTransfers: make(map[int64]liveTransfer),
		uiConns:      make(map[*wsClient[protocol.UIWSMessage]]struct{}),
		lastProgress: make(map[int64]time.Time),
	}
}

func (h *Hub) SetPairingManager(pm *PairingManager) {
	h.pairing = pm
}

func (h *Hub) SetUpdateManager(um *UpdateManager) {
	h.updater = um
}

func (h *Hub) SetPauseManager(pm *PauseManager) {
	h.pauseMgr = pm
}

func (h *Hub) effectiveNodePause(nodeID string) (bool, string) {
	if h.pauseMgr == nil {
		return false, ""
	}
	return h.pauseMgr.EffectiveNodePause(nodeID)
}

func (h *Hub) clusterPauseState() *protocol.ClusterPauseState {
	if h.pauseMgr == nil {
		return nil
	}
	st := h.pauseMgr.ClusterState()
	return &st
}

func (h *Hub) ConnectedNodeIDs() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	ids := make([]string, 0, len(h.nodeConns))
	for id := range h.nodeConns {
		ids = append(ids, id)
	}
	return ids
}

func (h *Hub) IsNodeConnected(nodeID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.nodeConns[nodeID] != nil
}

func (h *Hub) HandleNodeWS(w http.ResponseWriter, r *http.Request) {
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	client := &wsClient[protocol.NodeWSMessage]{
		conn: conn,
		send: make(chan protocol.NodeWSMessage, 32),
	}

	var registeredNodeID string
	defer func() {
		close(client.send)
		conn.Close()
		if registeredNodeID != "" {
			h.mu.Lock()
			if cur, ok := h.nodeConns[registeredNodeID]; ok && cur == client {
				delete(h.nodeConns, registeredNodeID)
			}
			h.mu.Unlock()
		}
	}()

	go writePump(client)

	for {
		var msg protocol.NodeWSMessage
		if err := conn.ReadJSON(&msg); err != nil {
			return
		}

		switch msg.Type {
		case "register":
			if msg.NodeID == "" || msg.Capabilities == nil {
				continue
			}
			registeredNodeID = msg.NodeID
			node, err := h.repo.UpsertNodeRegistration(msg.NodeID, msg.Name, msg.OS, msg.Arch, *msg.Capabilities)
			if err != nil {
				log.Printf("[hub] register node %s error: %v", msg.NodeID, err)
				continue
			}
			h.mu.Lock()
			h.nodeConns[msg.NodeID] = client
			h.nodeSlots[msg.NodeID] = [2]int{msg.ActiveGPU, msg.ActiveCPU}
			if msg.Storage != nil {
				h.nodeStorage[msg.NodeID] = *msg.Storage
			}
			h.nodeMeta[msg.NodeID] = liveNodeMeta{
				Version:      msg.Version,
				BinarySHA256: msg.BinarySHA256,
				InDocker:     msg.InDocker,
				Updating:     false,
			}
			h.mu.Unlock()

			paused, pauseReason := h.effectiveNodePause(node.ID)
			if paused {
				_ = h.repo.UpdateNodeHeartbeat(node.ID, protocol.NodeStatusPausedCourtesy, pauseReason)
				node.Status = protocol.NodeStatusPausedCourtesy
				node.PauseReason = pauseReason
			}

			// Send authoritative config from Controller SQLite immediately upon registration.
			h.sendToNode(client, protocol.NodeWSMessage{
				Type: "config_update",
				Config: &protocol.NodeConfigUpdate{
					Capabilities:  node.Capabilities,
					CourtesyRules: node.CourtesyRules,
					PathMappings:  node.PathMappings,
					RoutingRules:  node.RoutingRules,
					Paused:        paused,
					PauseReason:   pauseReason,
				},
			})
			h.EmitNodeUpdate(node)
			h.EmitStatsUpdate()
			h.maybeAutoUpdateNode(node)

		case "heartbeat", "status":
			nodeID := msg.NodeID
			if nodeID == "" {
				nodeID = registeredNodeID
			}
			if nodeID == "" {
				continue
			}
			status := msg.Status
			if status == "" {
				status = protocol.NodeStatusOnline
			}
			if err := h.repo.UpdateNodeHeartbeat(nodeID, status, msg.PauseReason); err != nil {
				continue
			}
			h.mu.Lock()
			h.nodeSlots[nodeID] = [2]int{msg.ActiveGPU, msg.ActiveCPU}
			if msg.Storage != nil {
				h.nodeStorage[nodeID] = *msg.Storage
			}
			h.mu.Unlock()

			if node, err := h.repo.GetNode(nodeID); err == nil {
				h.EnrichNode(node)
				h.EmitNodeUpdate(node)
				h.maybeAutoUpdateNode(node)
			}
			if msg.Type == "status" {
				h.EmitStatsUpdate()
			}

		case "progress":
			nodeID := msg.NodeID
			if nodeID == "" {
				nodeID = registeredNodeID
			}
			if nodeID == "" || msg.JobID <= 0 {
				continue
			}
			prevJob, _ := h.repo.GetJob(msg.JobID)
			job, err := h.repo.UpdateJobProgress(msg.JobID, nodeID, msg.JobStatus, msg.ProgressPercent, msg.FPS, msg.ETASec, msg.EncoderUsed)
			if err != nil || job == nil {
				continue
			}
			h.mu.Lock()
			if msg.JobStatus == protocol.JobStatusTransferring || msg.JobStatus == protocol.JobStatusUploading {
				h.jobTransfers[msg.JobID] = liveTransfer{
					Bytes:       msg.TransferBytes,
					Total:       msg.TransferTotalBytes,
					BytesPerSec: msg.TransferBytesPerSec,
				}
			} else {
				delete(h.jobTransfers, msg.JobID)
			}
			h.mu.Unlock()
			_ = h.repo.TouchNodeHeartbeat(nodeID)

			statusChanged := prevJob == nil || prevJob.Status != job.Status
			if statusChanged || h.shouldEmitProgress(job.ID) {
				h.EmitJobUpdate(job)
				h.EmitStatsUpdate()
			}
		}
	}
}

func (h *Hub) HandleUIWS(w http.ResponseWriter, r *http.Request) {
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	client := &wsClient[protocol.UIWSMessage]{
		conn: conn,
		send: make(chan protocol.UIWSMessage, 64),
	}

	h.mu.Lock()
	h.uiConns[client] = struct{}{}
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.uiConns, client)
		h.mu.Unlock()
		close(client.send)
		conn.Close()
	}()

	go writePump(client)

	// Push initial snapshot
	h.sendSnapshot(client)

	// Drain incoming frames (ping/close detection)
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
	}
}

func (h *Hub) sendSnapshot(client *wsClient[protocol.UIWSMessage]) {
	activeJobs, _ := h.repo.ListActiveJobs()
	for i := range activeJobs {
		h.EnrichJob(&activeJobs[i])
	}
	nodes, _ := h.repo.ListNodes()
	for i := range nodes {
		h.EnrichNode(&nodes[i])
	}
	stats, _ := h.repo.GetDashboardStats()
	var pendingPairs []protocol.PendingPair
	if h.pairing != nil {
		pendingPairs = h.pairing.ListPending()
	}
	h.sendToUI(client, protocol.UIWSMessage{
		Type:           "snapshot",
		ActiveJobs:     activeJobs,
		Nodes:          nodes,
		Stats:          stats,
		PendingPairs:   pendingPairs,
		ClusterPause:   h.clusterPauseState(),
		QueueSortOrder: h.repo.GetQueueSortOrder(),
	})
}

func (h *Hub) EnrichJob(job *protocol.Job) {
	if job == nil {
		return
	}
	if job.Status != protocol.JobStatusTransferring && job.Status != protocol.JobStatusUploading {
		return
	}
	h.mu.RLock()
	tr, ok := h.jobTransfers[job.ID]
	h.mu.RUnlock()
	if ok {
		job.TransferBytes = tr.Bytes
		job.TransferTotalBytes = tr.Total
		job.TransferBytesPerSec = tr.BytesPerSec
	}
}

func (h *Hub) EnrichNode(node *protocol.Node) {
	if node == nil {
		return
	}
	h.mu.RLock()
	slots, ok := h.nodeSlots[node.ID]
	st, hasSt := h.nodeStorage[node.ID]
	meta, hasMeta := h.nodeMeta[node.ID]
	h.mu.RUnlock()
	if ok {
		node.ActiveGPU = slots[0]
		node.ActiveCPU = slots[1]
	}
	if hasSt {
		copySt := st
		node.Storage = &copySt
	}
	if hasMeta {
		node.Version = meta.Version
		node.BinarySHA256 = meta.BinarySHA256
		node.InDocker = meta.InDocker
		node.Updating = meta.Updating
	}
	if h.updater != nil {
		needs, _ := h.updater.NodeNeedsUpdate(node)
		node.UpdateAvailable = needs
	}
	if h.pauseMgr != nil {
		node.ManualPaused = h.pauseMgr.IsNodeManuallyPaused(node.ID)
	}
}

func (h *Hub) maybeAutoUpdateNode(node *protocol.Node) {
	if h.updater == nil || node == nil || node.InDocker || node.Updating {
		return
	}
	if !h.updater.AutoUpdateNodes() {
		return
	}
	if needs, expectedSHA := h.updater.NodeNeedsUpdate(node); needs {
		h.SendNodeSelfUpdate(node.ID, expectedSHA)
	}
}

func (h *Hub) SendNodeSelfUpdate(nodeID, expectedSHA string) bool {
	h.mu.Lock()
	client := h.nodeConns[nodeID]
	if client == nil {
		h.mu.Unlock()
		return false
	}
	meta := h.nodeMeta[nodeID]
	if meta.Updating {
		h.mu.Unlock()
		return false
	}
	meta.Updating = true
	h.nodeMeta[nodeID] = meta
	h.mu.Unlock()

	h.sendToNode(client, protocol.NodeWSMessage{
		Type:           "self_update",
		ExpectedSHA256: expectedSHA,
	})
	if node, err := h.repo.GetNode(nodeID); err == nil {
		h.EmitNodeUpdate(node)
	}
	return true
}

// SendWakeClaim nudges a connected worker node to check the queue immediately.
func (h *Hub) SendWakeClaim(nodeID string) bool {
	h.mu.RLock()
	client := h.nodeConns[nodeID]
	h.mu.RUnlock()
	if client == nil {
		return false
	}
	h.sendToNode(client, protocol.NodeWSMessage{
		Type: "wake_claim",
	})
	return true
}

func (h *Hub) EmitUpdateStatus(st protocol.UpdateStatus) {
	h.broadcastUI(protocol.UIWSMessage{
		Type:         "update_status",
		UpdateStatus: &st,
	})
}

func (h *Hub) EmitClusterPause(st protocol.ClusterPauseState) {
	h.broadcastUI(protocol.UIWSMessage{
		Type:         "cluster_pause",
		ClusterPause: &st,
	})
}

func (h *Hub) EmitQueueOrder(order protocol.QueueSortOrder) {
	h.broadcastUI(protocol.UIWSMessage{
		Type:           "queue_order",
		QueueSortOrder: order,
	})
}

func (h *Hub) UpdateNodeStorage(nodeID string, st *protocol.NodeStorage) {
	if nodeID == "" || st == nil {
		return
	}
	h.mu.Lock()
	h.nodeStorage[nodeID] = *st
	h.mu.Unlock()
}

func (h *Hub) GetNodeStorage(nodeID string) (protocol.NodeStorage, bool) {
	h.mu.RLock()
	st, ok := h.nodeStorage[nodeID]
	h.mu.RUnlock()
	return st, ok
}

func (h *Hub) PushNodeConfig(node *protocol.Node) {
	if node == nil {
		return
	}
	h.mu.RLock()
	client := h.nodeConns[node.ID]
	h.mu.RUnlock()
	if client == nil {
		return
	}
	paused, pauseReason := h.effectiveNodePause(node.ID)
	h.sendToNode(client, protocol.NodeWSMessage{
		Type: "config_update",
		Config: &protocol.NodeConfigUpdate{
			Capabilities:  node.Capabilities,
			CourtesyRules: node.CourtesyRules,
			PathMappings:  node.PathMappings,
			RoutingRules:  node.RoutingRules,
			Paused:        paused,
			PauseReason:   pauseReason,
		},
	})
}

func (h *Hub) SendJobCancel(nodeID string, jobID int64) {
	if nodeID == "" {
		return
	}
	h.mu.RLock()
	client := h.nodeConns[nodeID]
	h.mu.RUnlock()
	if client == nil {
		return
	}
	h.sendToNode(client, protocol.NodeWSMessage{
		Type:  "job_cancel",
		JobID: jobID,
	})
}

func (h *Hub) EmitJobUpdate(job *protocol.Job) {
	if job == nil {
		return
	}
	if job.Status != protocol.JobStatusTransferring && job.Status != protocol.JobStatusUploading {
		h.mu.Lock()
		delete(h.jobTransfers, job.ID)
		h.mu.Unlock()
	}
	h.EnrichJob(job)
	h.broadcastUI(protocol.UIWSMessage{
		Type: "job_update",
		Job:  job,
	})
}

func (h *Hub) EmitNodeUpdate(node *protocol.Node) {
	if node == nil {
		return
	}
	h.EnrichNode(node)
	h.broadcastUI(protocol.UIWSMessage{
		Type: "node_update",
		Node: node,
	})
}

func (h *Hub) EmitNodeDeleted(nodeID string) {
	h.mu.Lock()
	delete(h.nodeSlots, nodeID)
	delete(h.nodeStorage, nodeID)
	delete(h.nodeMeta, nodeID)
	h.mu.Unlock()
	h.broadcastUI(protocol.UIWSMessage{
		Type:   "node_deleted",
		NodeID: nodeID,
	})
}

func (h *Hub) EmitJobDeleted(jobID int64) {
	h.broadcastUI(protocol.UIWSMessage{
		Type:  "job_deleted",
		JobID: jobID,
	})
}

func (h *Hub) EmitScanStatus(ev protocol.ScanStatusEvent) {
	h.broadcastUI(protocol.UIWSMessage{
		Type:       "scan_status",
		ScanStatus: &ev,
	})
}

func (h *Hub) EmitStatsUpdate() {
	stats, err := h.repo.GetDashboardStats()
	if err != nil {
		return
	}
	h.broadcastUI(protocol.UIWSMessage{
		Type:  "stats_update",
		Stats: stats,
	})
}

func (h *Hub) EmitPairRequest(pair protocol.PendingPair) {
	h.broadcastUI(protocol.UIWSMessage{
		Type: "pair_request",
		Pair: &pair,
	})
}

func (h *Hub) EmitPairResolved(pairID string) {
	h.broadcastUI(protocol.UIWSMessage{
		Type:   "pair_resolved",
		PairID: pairID,
	})
}

func (h *Hub) shouldEmitProgress(jobID int64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	if last, ok := h.lastProgress[jobID]; ok && now.Sub(last) < 400*time.Millisecond {
		return false
	}
	h.lastProgress[jobID] = now
	return true
}

func (h *Hub) broadcastUI(msg protocol.UIWSMessage) {
	h.mu.RLock()
	clients := make([]*wsClient[protocol.UIWSMessage], 0, len(h.uiConns))
	for c := range h.uiConns {
		clients = append(clients, c)
	}
	h.mu.RUnlock()

	for _, c := range clients {
		h.sendToUI(c, msg)
	}
}

func (h *Hub) sendToUI(c *wsClient[protocol.UIWSMessage], msg protocol.UIWSMessage) {
	select {
	case c.send <- msg:
	default:
	}
}

func (h *Hub) sendToNode(c *wsClient[protocol.NodeWSMessage], msg protocol.NodeWSMessage) {
	select {
	case c.send <- msg:
	default:
	}
}

func writePump[T any](c *wsClient[T]) {
	for msg := range c.send {
		_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		data, err := json.Marshal(msg)
		if err != nil {
			continue
		}
		if err := c.conn.WriteMessage(websocket.TextMessage, data); err != nil {
			return
		}
	}
}
