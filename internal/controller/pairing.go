package controller

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"sync"
	"time"

	"convertarr/internal/protocol"

	"github.com/google/uuid"
)

const pairTTL = 10 * time.Minute

type pairEntry struct {
	pair     protocol.PendingPair
	status   string // pending, approved, rejected
	apiKey   string
	consumed bool
}

// PairingManager coordinates LAN node pairing requests waiting for Web UI approval.
type PairingManager struct {
	mu      sync.Mutex
	entries map[string]*pairEntry
}

func NewPairingManager() *PairingManager {
	return &PairingManager{
		entries: make(map[string]*pairEntry),
	}
}

// CreateOrRefresh creates a pairing request or refreshes an existing pending one for the same node_id.
func (pm *PairingManager) CreateOrRefresh(req protocol.PairRequest, remoteAddr string) protocol.PendingPair {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.pruneExpiredLocked()

	for _, e := range pm.entries {
		if e.pair.NodeID == req.NodeID && e.status == "pending" {
			e.pair.Name = req.Name
			e.pair.OS = req.OS
			e.pair.Arch = req.Arch
			e.pair.Capabilities = req.Capabilities
			e.pair.RemoteAddr = remoteAddr
			return e.pair
		}
	}

	pair := protocol.PendingPair{
		ID:           uuid.NewString(),
		NodeID:       req.NodeID,
		Name:         req.Name,
		OS:           req.OS,
		Arch:         req.Arch,
		Capabilities: req.Capabilities,
		Code:         generatePairCode(),
		RemoteAddr:   remoteAddr,
		CreatedAt:    time.Now().UTC(),
	}
	pm.entries[pair.ID] = &pairEntry{
		pair:   pair,
		status: "pending",
	}
	return pair
}

func (pm *PairingManager) ListPending() []protocol.PendingPair {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.pruneExpiredLocked()

	out := make([]protocol.PendingPair, 0)
	for _, e := range pm.entries {
		if e.status == "pending" {
			out = append(out, e.pair)
		}
	}
	return out
}

func (pm *PairingManager) Approve(pairID, apiKey string) (protocol.PendingPair, bool) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.pruneExpiredLocked()

	e, ok := pm.entries[pairID]
	if !ok || e.status != "pending" {
		return protocol.PendingPair{}, false
	}
	e.status = "approved"
	e.apiKey = apiKey
	return e.pair, true
}

func (pm *PairingManager) Reject(pairID string) (protocol.PendingPair, bool) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.pruneExpiredLocked()

	e, ok := pm.entries[pairID]
	if !ok || e.status != "pending" {
		return protocol.PendingPair{}, false
	}
	e.status = "rejected"
	return e.pair, true
}

func (pm *PairingManager) PollStatus(pairID, nodeID string) protocol.PairStatusResponse {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.pruneExpiredLocked()

	e, ok := pm.entries[pairID]
	if !ok || (nodeID != "" && e.pair.NodeID != nodeID) {
		return protocol.PairStatusResponse{Status: "expired"}
	}
	if e.status == "approved" {
		if e.consumed {
			return protocol.PairStatusResponse{Status: "expired"}
		}
		key := e.apiKey
		e.consumed = true
		e.apiKey = ""
		return protocol.PairStatusResponse{Status: "approved", APIKey: key}
	}
	return protocol.PairStatusResponse{Status: e.status}
}

func (pm *PairingManager) pruneExpiredLocked() {
	cutoff := time.Now().UTC().Add(-pairTTL)
	for id, e := range pm.entries {
		if e.pair.CreatedAt.Before(cutoff) {
			delete(pm.entries, id)
		}
	}
}

func generatePairCode() string {
	const digits = "0123456789"
	var b [6]byte
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(digits))))
		if err != nil {
			b[i] = '0'
			continue
		}
		b[i] = digits[n.Int64()]
	}
	return fmt.Sprintf("%s-%s", string(b[:3]), string(b[3:]))
}
