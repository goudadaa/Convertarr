package controller

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"convertarr/internal/database"
	"convertarr/internal/protocol"
	"convertarr/internal/scanner"
	"convertarr/web"
)

type Server struct {
	repo          *database.Repository
	hub           *Hub
	scanner       *scanner.Scanner
	auth          *AuthManager
	pairing       *PairingManager
	updater       *UpdateManager
	pauseMgr      *PauseManager
	apiKey        string
	lanURL        string
	discoveryPort int
	binariesDir   string
	handler       http.Handler
}

func NewServer(repo *database.Repository, hub *Hub, sc *scanner.Scanner, apiKey, uiPassword string) *Server {
	pm := NewPairingManager()
	hub.SetPairingManager(pm)
	pauseMgr := NewPauseManager(repo, hub)
	hub.SetPauseManager(pauseMgr)
	s := &Server{
		repo:     repo,
		hub:      hub,
		scanner:  sc,
		auth:     NewAuthManager(apiKey, uiPassword),
		pairing:  pm,
		pauseMgr: pauseMgr,
		apiKey:   apiKey,
	}
	s.handler = s.routes()
	return s
}

func (s *Server) SetOnboardingOptions(lanURL string, discoveryPort int, binariesDir string) {
	s.lanURL = strings.TrimRight(lanURL, "/")
	s.discoveryPort = discoveryPort
	s.binariesDir = binariesDir
	if s.updater != nil {
		s.updater.SetBinariesDir(binariesDir)
	}
}

func (s *Server) SetUpdateManager(um *UpdateManager) {
	s.updater = um
	s.hub.SetUpdateManager(um)
}

func (s *Server) Handler() http.Handler {
	return s.handler
}

// StartLeaseReaper checks every 15s for nodes whose heartbeat is older than 60s
// and requeues their active jobs (up to 3 retries).
func (s *Server) StartLeaseReaper(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			staleNodes, affectedJobs, err := s.repo.RequeueStaleJobs(60*time.Second, 3)
			if err != nil {
				log.Printf("[reaper] error: %v", err)
				continue
			}
			for _, nid := range staleNodes {
				if n, err := s.repo.GetNode(nid); err == nil {
					s.hub.EmitNodeUpdate(n)
				}
			}
			for _, jid := range affectedJobs {
				if j, err := s.repo.GetJob(jid); err == nil {
					s.hub.EmitJobUpdate(j)
				}
			}
			if len(staleNodes) > 0 || len(affectedJobs) > 0 {
				s.hub.EmitStatsUpdate()
			}
		}
	}
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	// Public / Auth endpoints
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /api/auth/status", s.auth.HandleAuthStatus)
	mux.HandleFunc("POST /api/auth/login", s.auth.HandleLogin)
	mux.HandleFunc("POST /api/auth/logout", s.auth.HandleLogout)

	// UI & Cluster APIs
	mux.HandleFunc("GET /api/settings", s.auth.RequireUIAuth(s.handleGetSettings))
	mux.HandleFunc("GET /api/stats", s.auth.RequireUIAuth(s.handleGetStats))
	mux.HandleFunc("GET /api/reports/performance", s.auth.RequireUIAuth(s.handleGetPerformanceReport))
	mux.HandleFunc("GET /api/reports/export.csv", s.auth.RequireUIAuth(s.handleExportPerformanceCSV))
	mux.HandleFunc("GET /api/fs/browse", s.auth.RequireUIAuth(s.handleBrowseFS))

	mux.HandleFunc("GET /api/libraries", s.auth.RequireUIAuth(s.handleListLibraries))
	mux.HandleFunc("POST /api/libraries", s.auth.RequireUIAuth(s.handleCreateLibrary))
	mux.HandleFunc("PUT /api/libraries/{id}", s.auth.RequireUIAuth(s.handleUpdateLibrary))
	mux.HandleFunc("DELETE /api/libraries/{id}", s.auth.RequireUIAuth(s.handleDeleteLibrary))
	mux.HandleFunc("POST /api/libraries/{id}/scan", s.auth.RequireUIAuth(s.handleScanLibrary))
	mux.HandleFunc("POST /api/scan", s.auth.RequireUIAuth(s.handleScanAll))

	mux.HandleFunc("GET /api/nodes", s.auth.RequireUIAuth(s.handleListNodes))
	mux.HandleFunc("PUT /api/nodes/{id}", s.auth.RequireUIAuth(s.handleUpdateNode))
	mux.HandleFunc("DELETE /api/nodes/{id}", s.auth.RequireUIAuth(s.handleDeleteNode))
	mux.HandleFunc("POST /api/nodes/{id}/pause", s.auth.RequireUIAuth(s.handleSetNodePause))
	mux.HandleFunc("POST /api/nodes/{id}/update", s.auth.RequireUIAuth(s.handleUpdateSingleNode))

	mux.HandleFunc("GET /api/cluster/pause", s.auth.RequireUIAuth(s.handleGetClusterPause))
	mux.HandleFunc("PUT /api/cluster/pause", s.auth.RequireUIAuth(s.handleSetClusterPause))

	mux.HandleFunc("GET /api/updates", s.auth.RequireUIAuth(s.handleGetUpdates))
	mux.HandleFunc("POST /api/updates/check", s.auth.RequireUIAuth(s.handleCheckUpdates))
	mux.HandleFunc("PUT /api/updates/settings", s.auth.RequireUIAuth(s.handleSetUpdateSettings))
	mux.HandleFunc("POST /api/updates/controller", s.auth.RequireUIAuth(s.handleUpdateController))
	mux.HandleFunc("POST /api/updates/nodes", s.auth.RequireUIAuth(s.handleUpdateAllNodes))

	mux.HandleFunc("GET /api/jobs", s.auth.RequireUIAuth(s.handleListJobs))
	mux.HandleFunc("GET /api/jobs/{id}", s.auth.RequireUIAuth(s.handleGetJob))
	mux.HandleFunc("POST /api/jobs/{id}/retry", s.auth.RequireUIAuth(s.handleRetryJob))
	mux.HandleFunc("POST /api/jobs/{id}/override-skip", s.auth.RequireUIAuth(s.handleOverrideSkipJob))
	mux.HandleFunc("DELETE /api/jobs/{id}", s.auth.RequireUIAuth(s.handleDeleteJob))

	mux.HandleFunc("GET /api/queue/order", s.auth.RequireUIAuth(s.handleGetQueueOrder))
	mux.HandleFunc("PUT /api/queue/order", s.auth.RequireUIAuth(s.handleSetQueueOrder))

	// Worker Node APIs (API key required)
	mux.HandleFunc("POST /api/nodes/{id}/claim", s.auth.RequireNodeAuth(s.handleClaimJob))
	mux.HandleFunc("GET /api/jobs/{id}/source", s.auth.RequireNodeAuth(s.handleDownloadSource))
	mux.HandleFunc("POST /api/jobs/{id}/result", s.auth.RequireNodeAuth(s.handleUploadResult))
	mux.HandleFunc("POST /api/jobs/{id}/skip", s.auth.RequireNodeAuth(s.handleNodeSkipJob))
	mux.HandleFunc("POST /api/jobs/{id}/fail", s.auth.RequireNodeAuth(s.handleNodeFailJob))
	mux.HandleFunc("POST /api/jobs/{id}/release", s.auth.RequireNodeAuth(s.handleNodeReleaseJob))

	// LAN Pairing & 1-Click Bootstrap
	mux.HandleFunc("POST /api/pair/request", s.handlePairRequest)
	mux.HandleFunc("GET /api/pair/status/{id}", s.handlePairStatus)
	mux.HandleFunc("GET /api/pair/pending", s.auth.RequireUIAuth(s.handleListPendingPairs))
	mux.HandleFunc("POST /api/pair/{id}/approve", s.auth.RequireUIAuth(s.handleApprovePair))
	mux.HandleFunc("POST /api/pair/{id}/reject", s.auth.RequireUIAuth(s.handleRejectPair))

	mux.HandleFunc("GET /api/bootstrap/node.json", s.auth.RequireUIAuth(s.handleBootstrapNodeJSON))
	mux.HandleFunc("GET /api/bootstrap/binary/{target}", s.auth.RequireUIAuth(s.handleBootstrapBinary))
	mux.HandleFunc("GET /api/bootstrap/windows.ps1", s.auth.RequireUIAuth(s.handleBootstrapWindowsPS1))
	mux.HandleFunc("GET /api/bootstrap/linux.sh", s.auth.RequireUIAuth(s.handleBootstrapLinuxSH))

	// WebSockets
	mux.HandleFunc("GET /ws/node", s.auth.RequireNodeAuth(s.hub.HandleNodeWS))
	mux.HandleFunc("GET /ws/ui", s.auth.RequireUIAuth(s.hub.HandleUIWS))

	// Embedded SPA fallback
	mux.Handle("/", s.spaHandler())

	return mux
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	_, _, hasWin := FindNodeBinary(s.binariesDir, "windows")
	_, _, hasLin := FindNodeBinary(s.binariesDir, "linux")
	writeJSON(w, http.StatusOK, map[string]any{
		"api_key":        s.apiKey,
		"auth_enabled":   s.auth.UIAuthEnabled(),
		"lan_url":        s.effectiveBaseURL(r),
		"discovery_port": s.discoveryPort,
		"binaries_available": map[string]bool{
			"windows": hasWin,
			"linux":   hasLin,
		},
	})
}

func (s *Server) handlePairRequest(w http.ResponseWriter, r *http.Request) {
	var req protocol.PairRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if strings.TrimSpace(req.NodeID) == "" || strings.TrimSpace(req.Name) == "" {
		writeJSONError(w, http.StatusBadRequest, "node_id and name are required")
		return
	}
	pair := s.pairing.CreateOrRefresh(req, r.RemoteAddr)
	s.hub.EmitPairRequest(pair)
	writeJSON(w, http.StatusOK, protocol.PairResponse{
		PairID: pair.ID,
		Code:   pair.Code,
	})
}

func (s *Server) handlePairStatus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	nodeID := r.URL.Query().Get("node_id")
	status := s.pairing.PollStatus(id, nodeID)
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleListPendingPairs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.pairing.ListPending())
}

func (s *Server) handleApprovePair(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	pair, ok := s.pairing.Approve(id, s.apiKey)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "pairing request not found or already resolved")
		return
	}
	s.hub.EmitPairResolved(pair.ID)
	writeJSON(w, http.StatusOK, map[string]any{"approved": true, "pair_id": pair.ID})
}

func (s *Server) handleRejectPair(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	pair, ok := s.pairing.Reject(id)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "pairing request not found or already resolved")
		return
	}
	s.hub.EmitPairResolved(pair.ID)
	writeJSON(w, http.StatusOK, map[string]any{"rejected": true, "pair_id": pair.ID})
}

func (s *Server) handleGetStats(w http.ResponseWriter, r *http.Request) {
	stats, err := s.repo.GetDashboardStats()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) handleListLibraries(w http.ResponseWriter, r *http.Request) {
	libs, err := s.repo.ListLibraries()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, libs)
}

func (s *Server) handleCreateLibrary(w http.ResponseWriter, r *http.Request) {
	var lib protocol.Library
	if err := json.NewDecoder(r.Body).Decode(&lib); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := validateLibraryInput(&lib); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.repo.CreateLibrary(&lib); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if lib.Enabled {
		go func(id int64) {
			_, _ = s.scanner.ScanLibrary(context.Background(), id)
		}(lib.ID)
	}
	writeJSON(w, http.StatusCreated, lib)
}

func (s *Server) handleUpdateLibrary(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid library id")
		return
	}
	var lib protocol.Library
	if err := json.NewDecoder(r.Body).Decode(&lib); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	lib.ID = id
	if err := validateLibraryInput(&lib); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.repo.UpdateLibrary(&lib); err != nil {
		if errors.Is(err, database.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "library not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if lib.MinFileSizeMB > 0 {
		if skippedIDs, err := s.repo.SkipPendingJobsBelowMinSize(id, int64(lib.MinFileSizeMB)*1024*1024); err == nil && len(skippedIDs) > 0 {
			for _, jid := range skippedIDs {
				if j, err := s.repo.GetJob(jid); err == nil {
					s.hub.EmitJobUpdate(j)
				}
			}
			s.hub.EmitStatsUpdate()
		}
	}
	updated, _ := s.repo.GetLibrary(id)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteLibrary(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid library id")
		return
	}
	if err := s.repo.DeleteLibrary(id); err != nil {
		if errors.Is(err, database.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "library not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.hub.EmitStatsUpdate()
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleScanLibrary(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid library id")
		return
	}
	if _, err := s.repo.GetLibrary(id); err != nil {
		if errors.Is(err, database.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "library not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	go func() {
		_, _ = s.scanner.ScanLibrary(context.Background(), id)
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"scanning": true, "library_id": id})
}

func (s *Server) handleScanAll(w http.ResponseWriter, r *http.Request) {
	go func() {
		s.scanner.ScanAll(context.Background())
	}()
	writeJSON(w, http.StatusAccepted, map[string]bool{"scanning": true})
}

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	nodes, err := s.repo.ListNodes()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for i := range nodes {
		s.hub.EnrichNode(&nodes[i])
	}
	writeJSON(w, http.StatusOK, nodes)
}

func (s *Server) handleUpdateNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Capabilities  protocol.Capabilities     `json:"capabilities"`
		CourtesyRules protocol.CourtesyRules    `json:"courtesy_rules"`
		PathMappings  []protocol.PathMapping    `json:"path_mappings"`
		RoutingRules  protocol.NodeRoutingRules `json:"routing_rules"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	node, err := s.repo.UpdateNodeConfig(id, req.Capabilities, req.CourtesyRules, req.PathMappings, req.RoutingRules)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "node not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.hub.PushNodeConfig(node)
	s.hub.EmitNodeUpdate(node)
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) handleDeleteNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.repo.DeleteNode(id); err != nil {
		if errors.Is(err, database.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "node not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.pauseMgr != nil {
		s.pauseMgr.ClearNodePause(id)
	}
	s.hub.EmitNodeDeleted(id)
	s.hub.EmitStatsUpdate()
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleGetClusterPause(w http.ResponseWriter, r *http.Request) {
	if s.pauseMgr == nil {
		writeJSON(w, http.StatusOK, protocol.ClusterPauseState{})
		return
	}
	writeJSON(w, http.StatusOK, s.pauseMgr.ClusterState())
}

func (s *Server) handleSetClusterPause(w http.ResponseWriter, r *http.Request) {
	if s.pauseMgr == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "pause manager not initialized")
		return
	}
	var req struct {
		Paused          bool `json:"paused"`
		DurationMinutes int  `json:"duration_minutes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.DurationMinutes < 0 {
		writeJSONError(w, http.StatusBadRequest, "duration_minutes must not be negative")
		return
	}
	var duration time.Duration
	if req.Paused && req.DurationMinutes > 0 {
		duration = time.Duration(req.DurationMinutes) * time.Minute
	}
	state, err := s.pauseMgr.SetClusterPause(req.Paused, duration)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) handleSetNodePause(w http.ResponseWriter, r *http.Request) {
	if s.pauseMgr == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "pause manager not initialized")
		return
	}
	id := r.PathValue("id")
	var req struct {
		Paused bool `json:"paused"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	node, err := s.pauseMgr.SetNodePause(id, req.Paused)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "node not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) handleGetUpdates(w http.ResponseWriter, r *http.Request) {
	if s.updater == nil {
		writeJSON(w, http.StatusOK, protocol.UpdateStatus{})
		return
	}
	writeJSON(w, http.StatusOK, s.updater.Status())
}

func (s *Server) handleCheckUpdates(w http.ResponseWriter, r *http.Request) {
	if s.updater == nil {
		writeJSON(w, http.StatusOK, protocol.UpdateStatus{})
		return
	}
	writeJSON(w, http.StatusOK, s.updater.CheckNow(r.Context()))
}

func (s *Server) handleSetUpdateSettings(w http.ResponseWriter, r *http.Request) {
	if s.updater == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "updater not initialized")
		return
	}
	var req struct {
		AutoUpdateNodes bool `json:"auto_update_nodes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := s.updater.SetAutoUpdateNodes(req.AutoUpdateNodes); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.updater.Status())
}

func (s *Server) handleUpdateController(w http.ResponseWriter, r *http.Request) {
	if s.updater == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "updater not initialized")
		return
	}
	if err := s.updater.TriggerControllerSelfUpdate(r.Context()); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"restarting": true})
}

func (s *Server) handleUpdateSingleNode(w http.ResponseWriter, r *http.Request) {
	if s.updater == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "updater not initialized")
		return
	}
	id := r.PathValue("id")
	if err := s.updater.TriggerNodeUpdate(id); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"updating": true})
}

func (s *Server) handleUpdateAllNodes(w http.ResponseWriter, r *http.Request) {
	if s.updater == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "updater not initialized")
		return
	}
	count := s.updater.TriggerAllOutdatedNodes()
	writeJSON(w, http.StatusOK, map[string]int{"triggered": count})
}

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var libID int64
	if raw := q.Get("library_id"); raw != "" {
		libID, _ = strconv.ParseInt(raw, 10, 64)
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))

	jobs, total, err := s.repo.ListJobs(database.JobFilter{
		Status:    q.Get("status"),
		LibraryID: libID,
		Search:    q.Get("search"),
		Limit:     limit,
		Offset:    offset,
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for i := range jobs {
		s.hub.EnrichJob(&jobs[i])
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"jobs":  jobs,
		"total": total,
	})
}

func (s *Server) handleGetJob(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid job id")
		return
	}
	job, err := s.repo.GetJob(id)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "job not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.hub.EnrichJob(job)
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleRetryJob(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid job id")
		return
	}
	prev, _ := s.repo.GetJob(id)
	if prev != nil && prev.AssignedNodeID != "" {
		s.hub.SendJobCancel(prev.AssignedNodeID, prev.ID)
	}
	job, err := s.repo.RetryJob(id)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "job not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.hub.EmitJobUpdate(job)
	s.hub.EmitStatsUpdate()
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleOverrideSkipJob(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid job id")
		return
	}
	job, err := s.repo.OverrideSkipJob(id)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "job not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.hub.EmitJobUpdate(job)
	s.hub.EmitStatsUpdate()
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleDeleteJob(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid job id")
		return
	}
	prev, _ := s.repo.GetJob(id)
	if prev != nil && prev.AssignedNodeID != "" {
		s.hub.SendJobCancel(prev.AssignedNodeID, prev.ID)
	}
	if err := s.repo.DeleteJob(id); err != nil {
		if errors.Is(err, database.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "job not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.hub.EmitJobDeleted(id)
	s.hub.EmitStatsUpdate()
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func filterDisabledPeerEncoders(candidates, disabled []string) []string {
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

func (s *Server) buildPeerCandidates(excludeNodeID string) []database.PeerCandidate {
	nodes, err := s.repo.ListNodes()
	if err != nil {
		return nil
	}
	peers := make([]database.PeerCandidate, 0, len(nodes))
	for i := range nodes {
		n := nodes[i]
		if n.ID == excludeNodeID {
			continue
		}
		s.hub.EnrichNode(&n)
		if n.Status != protocol.NodeStatusOnline || !s.hub.IsNodeConnected(n.ID) || n.Updating {
			continue
		}
		if s.pauseMgr != nil && s.pauseMgr.IsNodePaused(n.ID) {
			continue
		}

		freeGPU := max(0, n.Capabilities.MaxConcurrentGPU-n.ActiveGPU)
		freeCPU := max(0, n.Capabilities.MaxConcurrentCPU-n.ActiveCPU)
		if freeGPU == 0 && freeCPU == 0 {
			continue
		}

		var gpuEncs []string
		if freeGPU > 0 {
			if n.Capabilities.NVENC {
				gpuEncs = append(gpuEncs, "hevc_nvenc")
			}
			if n.Capabilities.AV1NVENC {
				gpuEncs = append(gpuEncs, "av1_nvenc")
			}
			if n.Capabilities.QSV {
				gpuEncs = append(gpuEncs, "hevc_qsv")
			}
			if n.Capabilities.AV1QSV {
				gpuEncs = append(gpuEncs, "av1_qsv")
			}
			gpuEncs = filterDisabledPeerEncoders(gpuEncs, n.RoutingRules.DisabledEncoders)
		}

		var cpuEncs []string
		if freeCPU > 0 {
			if n.Capabilities.CPU {
				cpuEncs = append(cpuEncs, "libx265")
			}
			if n.Capabilities.AV1CPU {
				cpuEncs = append(cpuEncs, "libsvtav1")
			}
			cpuEncs = filterDisabledPeerEncoders(cpuEncs, n.RoutingRules.DisabledEncoders)
		}

		if len(gpuEncs) == 0 && len(cpuEncs) == 0 {
			continue
		}

		var freeBytes, totalBytes int64
		if st, ok := s.hub.GetNodeStorage(n.ID); ok {
			freeBytes = st.FreeBytes
			totalBytes = st.TotalBytes
		}

		peers = append(peers, database.PeerCandidate{
			NodeID:       n.ID,
			Priority:     n.RoutingRules.Priority,
			MinQueue:     n.RoutingRules.MinQueueDepth,
			FreeGPUSlots: freeGPU,
			FreeCPUSlots: freeCPU,
			GPUEncoders:  gpuEncs,
			CPUEncoders:  cpuEncs,
			FreeBytes:    freeBytes,
			TotalBytes:   totalBytes,
			PathMappings: n.PathMappings,
			Routing:      n.RoutingRules,
		})
	}
	return peers
}

func (s *Server) handleClaimJob(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("id")
	var req protocol.ClaimRequest
	_ = json.NewDecoder(r.Body).Decode(&req)

	node, err := s.repo.GetNode(nodeID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "node not registered")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.pauseMgr != nil && s.pauseMgr.IsNodePaused(nodeID) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if node.Status == protocol.NodeStatusPausedCourtesy {
		writeJSONError(w, http.StatusConflict, "node is paused by courtesy rules")
		return
	}

	if req.Storage != nil {
		s.hub.UpdateNodeStorage(nodeID, req.Storage)
	}
	var freeBytes, totalBytes int64
	if req.Storage != nil {
		freeBytes = req.Storage.FreeBytes
		totalBytes = req.Storage.TotalBytes
	} else if st, ok := s.hub.GetNodeStorage(nodeID); ok {
		freeBytes = st.FreeBytes
		totalBytes = st.TotalBytes
	}

	offered := req.Encoders
	if len(offered) == 0 && strings.TrimSpace(req.Encoder) != "" {
		offered = []string{strings.TrimSpace(req.Encoder)}
	}

	peers := s.buildPeerCandidates(nodeID)
	job, lib, selectedEnc, wakeNodeIDs, err := s.repo.ClaimNextPendingJobWithOptions(database.ClaimOptions{
		NodeID:          nodeID,
		OfferedEncoders: offered,
		FreeBytes:       freeBytes,
		TotalBytes:      totalBytes,
		PathMappings:    node.PathMappings,
		Routing:         node.RoutingRules,
		IsPrefetch:      req.IsPrefetch,
		Peers:           peers,
	})
	for _, wid := range wakeNodeIDs {
		s.hub.SendWakeClaim(wid)
	}
	if err != nil {
		if errors.Is(err, database.ErrNoPendingJob) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	sourceFullPath := filepath.Join(lib.SourcePath, filepath.FromSlash(job.RelativePath))
	s.hub.EmitJobUpdate(job)
	s.hub.EmitStatsUpdate()

	writeJSON(w, http.StatusOK, protocol.ClaimResponse{
		Job:                *job,
		SourceFullPath:     sourceFullPath,
		Encoder:            selectedEnc,
		TargetCodec:        lib.TargetCodec,
		MaxOutputHeight:    lib.MaxOutputHeight,
		CropBlackBars:      lib.CropBlackBars,
		QualityTier:        lib.QualityTier,
		CustomQuality:      lib.CustomQuality,
		CustomSpeed:        lib.CustomSpeed,
		AudioMode:          lib.AudioMode,
		AudioCodec:         lib.AudioCodec,
		AudioDownmixStereo: lib.AudioDownmixStereo,
		MinSavingsPercent:  lib.MinSavingsPercent,
		ExtraFFmpegArgs:    lib.ExtraFFmpegArgs,
	})
}

func (s *Server) handleGetQueueOrder(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"order": s.repo.GetQueueSortOrder()})
}

func (s *Server) handleSetQueueOrder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Order protocol.QueueSortOrder `json:"order"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	order := protocol.QueueSortOrder(strings.TrimSpace(strings.ToLower(string(req.Order))))
	if !database.IsValidQueueSortOrder(order) {
		writeJSONError(w, http.StatusBadRequest, "invalid queue order")
		return
	}
	if err := s.repo.SetQueueSortOrder(order); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.hub.EmitQueueOrder(order)
	writeJSON(w, http.StatusOK, map[string]any{"order": order})
}

func (s *Server) handleDownloadSource(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid job id")
		return
	}
	job, err := s.repo.GetJob(id)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "job not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	lib, err := s.repo.GetLibrary(job.LibraryID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "library not found")
		return
	}

	fullPath := filepath.Join(lib.SourcePath, filepath.FromSlash(job.RelativePath))
	f, err := os.Open(fullPath)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "source file missing on controller")
		return
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// http.ServeContent handles HTTP/1.1 Range requests automatically.
	http.ServeContent(w, r, filepath.Base(fullPath), st.ModTime(), f)
}

func (s *Server) handleUploadResult(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid job id")
		return
	}
	job, err := s.repo.GetJob(id)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "job not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	lib, err := s.repo.GetLibrary(job.LibraryID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "library not found")
		return
	}

	uploadStart := time.Now()
	expectedSize, _ := strconv.ParseInt(r.Header.Get("X-Output-Size"), 10, 64)
	encoder := r.Header.Get("X-Encoder-Used")
	if encoder == "" {
		encoder = job.EncoderUsed
	}
	nodeID := strings.TrimSpace(r.Header.Get("X-Node-ID"))
	if nodeID == "" {
		nodeID = job.AssignedNodeID
	}
	downloadSec, _ := strconv.ParseFloat(r.Header.Get("X-Download-Sec"), 64)
	encodeSec, _ := strconv.ParseFloat(r.Header.Get("X-Encode-Sec"), 64)
	avgFPS, _ := strconv.ParseFloat(r.Header.Get("X-Avg-FPS"), 64)

	res, err := CommitTranscode(job, lib, r.Body, expectedSize)
	uploadSec := time.Since(uploadStart).Seconds()
	if err != nil {
		failed, _ := s.repo.FailJob(job.ID, "commit error: "+err.Error())
		_ = s.repo.RecordJobRun(protocol.JobRunRecord{
			JobID:           job.ID,
			LibraryID:       job.LibraryID,
			NodeID:          nodeID,
			RelativePath:    job.RelativePath,
			EncoderUsed:     encoder,
			SourceCodec:     job.SourceCodec,
			VideoHeight:     job.VideoHeight,
			DurationSec:     job.DurationSec,
			SourceSizeBytes: job.SourceSizeBytes,
			DownloadSec:     downloadSec,
			EncodeSec:       encodeSec,
			UploadSec:       uploadSec,
			AvgFPS:          avgFPS,
			Outcome:         "failed",
			Reason:          "commit error: " + err.Error(),
		})
		s.hub.EmitJobUpdate(failed)
		s.hub.EmitStatsUpdate()
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	completed, err := s.repo.CompleteJob(job.ID, res.OutputSizeBytes, res.OutputRelPath, res.OutputMtime, encoder)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.repo.RecordJobRun(protocol.JobRunRecord{
		JobID:           completed.ID,
		LibraryID:       completed.LibraryID,
		NodeID:          nodeID,
		RelativePath:    completed.RelativePath,
		EncoderUsed:     encoder,
		SourceCodec:     completed.SourceCodec,
		VideoHeight:     completed.VideoHeight,
		DurationSec:     completed.DurationSec,
		SourceSizeBytes: completed.SourceSizeBytes,
		OutputSizeBytes: completed.OutputSizeBytes,
		DownloadSec:     downloadSec,
		EncodeSec:       encodeSec,
		UploadSec:       uploadSec,
		AvgFPS:          avgFPS,
		Outcome:         "completed",
	})
	s.hub.EmitJobUpdate(completed)
	s.hub.EmitStatsUpdate()
	writeJSON(w, http.StatusOK, completed)
}

func (s *Server) handleNodeSkipJob(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid job id")
		return
	}
	var req protocol.SkipReport
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.Reason == "" {
		req.Reason = "Skipped by worker"
	}
	prevJob, _ := s.repo.GetJob(id)
	job, err := s.repo.SkipJob(id, req.Reason)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if prevJob != nil {
		nodeID := strings.TrimSpace(req.NodeID)
		if nodeID == "" {
			nodeID = prevJob.AssignedNodeID
		}
		enc := req.EncoderUsed
		if enc == "" {
			enc = prevJob.EncoderUsed
		}
		if nodeID != "" {
			_ = s.repo.RecordJobRun(protocol.JobRunRecord{
				JobID:           prevJob.ID,
				LibraryID:       prevJob.LibraryID,
				NodeID:          nodeID,
				RelativePath:    prevJob.RelativePath,
				EncoderUsed:     enc,
				SourceCodec:     prevJob.SourceCodec,
				VideoHeight:     prevJob.VideoHeight,
				DurationSec:     prevJob.DurationSec,
				SourceSizeBytes: prevJob.SourceSizeBytes,
				DownloadSec:     req.DownloadSec,
				EncodeSec:       req.EncodeSec,
				AvgFPS:          req.AvgFPS,
				Outcome:         "skipped",
				Reason:          req.Reason,
			})
		}
	}
	s.hub.EmitJobUpdate(job)
	s.hub.EmitStatsUpdate()
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleNodeFailJob(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid job id")
		return
	}
	var req protocol.FailReport
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.Error == "" {
		req.Error = "Unknown worker error"
	}
	prevJob, _ := s.repo.GetJob(id)
	job, err := s.repo.FailJob(id, req.Error)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if prevJob != nil {
		nodeID := strings.TrimSpace(req.NodeID)
		if nodeID == "" {
			nodeID = prevJob.AssignedNodeID
		}
		enc := req.EncoderUsed
		if enc == "" {
			enc = prevJob.EncoderUsed
		}
		if nodeID != "" || req.EncodeSec > 0 || req.DownloadSec > 0 {
			_ = s.repo.RecordJobRun(protocol.JobRunRecord{
				JobID:           prevJob.ID,
				LibraryID:       prevJob.LibraryID,
				NodeID:          nodeID,
				RelativePath:    prevJob.RelativePath,
				EncoderUsed:     enc,
				SourceCodec:     prevJob.SourceCodec,
				VideoHeight:     prevJob.VideoHeight,
				DurationSec:     prevJob.DurationSec,
				SourceSizeBytes: prevJob.SourceSizeBytes,
				DownloadSec:     req.DownloadSec,
				EncodeSec:       req.EncodeSec,
				UploadSec:       req.UploadSec,
				AvgFPS:          req.AvgFPS,
				Outcome:         "failed",
				Reason:          req.Error,
			})
		}
	}
	s.hub.EmitJobUpdate(job)
	s.hub.EmitStatsUpdate()
	writeJSON(w, http.StatusOK, job)
}

func parseReportFilter(r *http.Request) database.ReportFilter {
	q := r.URL.Query()
	libID, _ := strconv.ParseInt(q.Get("library_id"), 10, 64)
	return database.ReportFilter{
		Range:     q.Get("range"),
		NodeID:    strings.TrimSpace(q.Get("node_id")),
		LibraryID: libID,
	}
}

func (s *Server) handleGetPerformanceReport(w http.ResponseWriter, r *http.Request) {
	report, err := s.repo.GetPerformanceReport(parseReportFilter(r))
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleExportPerformanceCSV(w http.ResponseWriter, r *http.Request) {
	runs, err := s.repo.ListReportRuns(parseReportFilter(r))
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="convertarr-performance-report.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{
		"completed_at",
		"outcome",
		"node_name",
		"node_id",
		"library_name",
		"relative_path",
		"encoder_used",
		"source_codec",
		"resolution",
		"duration_sec",
		"source_size_bytes",
		"output_size_bytes",
		"saved_bytes",
		"savings_percent",
		"download_sec",
		"encode_sec",
		"upload_sec",
		"avg_fps",
		"realtime_speed",
		"reason",
	})
	for _, rec := range runs {
		_ = cw.Write([]string{
			rec.CompletedAt.UTC().Format(time.RFC3339),
			rec.Outcome,
			rec.NodeName,
			rec.NodeID,
			rec.LibraryName,
			rec.RelativePath,
			rec.EncoderUsed,
			rec.SourceCodec,
			rec.ResolutionTier,
			fmt.Sprintf("%.2f", rec.DurationSec),
			strconv.FormatInt(rec.SourceSizeBytes, 10),
			strconv.FormatInt(rec.OutputSizeBytes, 10),
			strconv.FormatInt(rec.SavedBytes, 10),
			fmt.Sprintf("%.2f", rec.SavingsPercent),
			fmt.Sprintf("%.2f", rec.DownloadSec),
			fmt.Sprintf("%.2f", rec.EncodeSec),
			fmt.Sprintf("%.2f", rec.UploadSec),
			fmt.Sprintf("%.2f", rec.AvgFPS),
			fmt.Sprintf("%.2f", rec.RealtimeSpeed),
			rec.Reason,
		})
	}
	cw.Flush()
}

func (s *Server) handleNodeReleaseJob(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid job id")
		return
	}
	var req protocol.ReleaseReport
	_ = json.NewDecoder(r.Body).Decode(&req)
	job, err := s.repo.ReleaseJob(id, req.NodeID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "job not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.hub.EmitJobUpdate(job)
	s.hub.EmitStatsUpdate()
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) spaHandler() http.Handler {
	sub, err := fs.Sub(web.DistFS, "dist")
	if err != nil {
		return http.NotFoundHandler()
	}
	fileServer := http.FileServer(http.FS(sub))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/ws/") {
			writeJSONError(w, http.StatusNotFound, "not found")
			return
		}
		clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(r.URL.Path)), "/")
		if clean == "" || clean == "." {
			clean = "index.html"
		}
		if f, err := sub.Open(clean); err == nil {
			_ = f.Close()
			if clean == "index.html" {
				w.Header().Set("Cache-Control", "no-cache")
			} else if strings.HasPrefix(clean, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		// SPA history fallback -> index.html
		data, err := fs.ReadFile(sub, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(data)
	})
}

func validateLibraryInput(lib *protocol.Library) error {
	if strings.TrimSpace(lib.Name) == "" {
		return errors.New("library name is required")
	}
	if strings.TrimSpace(lib.SourcePath) == "" {
		return errors.New("source_path is required")
	}
	switch lib.OutputMode {
	case "", protocol.OutputModeOverwrite:
		lib.OutputMode = protocol.OutputModeOverwrite
	case protocol.OutputModeMirror:
		if strings.TrimSpace(lib.DestinationPath) == "" {
			return errors.New("destination_path is required for mirror mode")
		}
	case protocol.OutputModeArchive:
		if strings.TrimSpace(lib.ArchivePath) == "" {
			return errors.New("archive_path is required for archive mode")
		}
	default:
		return errors.New("invalid output_mode")
	}
	switch lib.TargetCodec {
	case "", protocol.TargetCodecHEVC, protocol.TargetCodecAV1:
		if lib.TargetCodec == "" {
			lib.TargetCodec = protocol.TargetCodecHEVC
		}
	default:
		return errors.New("invalid target_codec")
	}
	switch lib.Priority {
	case "", protocol.PriorityHigh, protocol.PriorityNormal, protocol.PriorityLow:
		if lib.Priority == "" {
			lib.Priority = protocol.PriorityNormal
		}
	default:
		return errors.New("invalid priority")
	}
	switch lib.QualityTier {
	case "", protocol.QualityBalanced, protocol.QualityHighFidelity, protocol.QualityCompact, protocol.QualityCustom:
		if lib.QualityTier == "" {
			lib.QualityTier = protocol.QualityBalanced
		}
	default:
		return errors.New("invalid quality_tier")
	}
	switch lib.AudioMode {
	case "", protocol.AudioModeCopy, protocol.AudioModeLosslessOnly, protocol.AudioModeConvertAll:
		if lib.AudioMode == "" {
			lib.AudioMode = protocol.AudioModeCopy
		}
	default:
		return errors.New("invalid audio_mode")
	}
	switch lib.AudioCodec {
	case "", protocol.AudioCodecEAC3, protocol.AudioCodecAAC, protocol.AudioCodecOpus:
		if lib.AudioCodec == "" {
			lib.AudioCodec = protocol.AudioCodecEAC3
		}
	default:
		return errors.New("invalid audio_codec")
	}
	if lib.MaxOutputHeight < 0 {
		lib.MaxOutputHeight = 0
	}
	if lib.CustomQuality == 0 {
		lib.CustomQuality = 24
	} else if lib.CustomQuality < 16 || lib.CustomQuality > 38 {
		return errors.New("custom_quality must be between 16 and 38")
	}
	if lib.CustomSpeed == 0 {
		lib.CustomSpeed = 3
	} else if lib.CustomSpeed < 1 || lib.CustomSpeed > 5 {
		return errors.New("custom_speed must be between 1 and 5")
	}
	if lib.MinBitrateKbps < 0 {
		lib.MinBitrateKbps = 0
	}
	if lib.MinFileSizeMB < 0 {
		lib.MinFileSizeMB = 0
	}
	return nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
