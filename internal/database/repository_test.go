package database

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"convertarr/internal/protocol"
)

func TestRepositoryLifecycle(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open memory db: %v", err)
	}
	defer db.Close()

	repo := NewRepository(db)

	// API key generation and persistence
	key1, created, err := repo.GetOrCreateAPIKey()
	if err != nil || !created || key1 == "" {
		t.Fatalf("expected new api key, got key=%q created=%v err=%v", key1, created, err)
	}
	key2, created2, err := repo.GetOrCreateAPIKey()
	if err != nil || created2 || key2 != key1 {
		t.Fatalf("expected persisted api key %q, got %q created=%v err=%v", key1, key2, created2, err)
	}

	// Library CRUD
	lib := &protocol.Library{
		Name:              "Movies",
		SourcePath:        "/media/movies",
		OutputMode:        protocol.OutputModeOverwrite,
		SkipIfAlreadyHEVC: true,
		MinBitrateKbps:    1500,
		MinSavingsPercent: 10.0,
		QualityTier:       protocol.QualityBalanced,
		KeepLanguages:     []string{"eng", "und"},
		KeepDefaultAudio:  true,
		KeepForcedSubs:    true,
		Enabled:           true,
	}
	if err := repo.CreateLibrary(lib); err != nil {
		t.Fatalf("CreateLibrary: %v", err)
	}

	// Node registration & preserving user settings on reconnect
	node, err := repo.UpsertNodeRegistration("node-1", "Gaming-PC", "windows", "amd64", protocol.Capabilities{NVENC: true, CPU: true})
	if err != nil {
		t.Fatalf("UpsertNodeRegistration: %v", err)
	}
	if node.Capabilities.MaxConcurrentGPU != 1 || node.Capabilities.MaxConcurrentCPU != 0 {
		t.Fatalf("unexpected default GPU node concurrency: %+v", node.Capabilities)
	}

	updatedNode, err := repo.UpdateNodeConfig("node-1",
		protocol.Capabilities{MaxConcurrentGPU: 2, MaxConcurrentCPU: 1},
		protocol.CourtesyRules{ScheduleEnabled: true, StartHour: 22, EndHour: 7, PauseOnProcesses: []string{"valorant"}, PauseWhenFullscreen: true},
		[]protocol.PathMapping{{ControllerPrefix: "/media", NodePrefix: `Z:\media`}},
		protocol.NodeRoutingRules{},
	)
	if err != nil {
		t.Fatalf("UpdateNodeConfig: %v", err)
	}
	if updatedNode.Capabilities.MaxConcurrentGPU != 2 || !updatedNode.Capabilities.NVENC {
		t.Fatalf("unexpected updated caps: %+v", updatedNode.Capabilities)
	}

	// Reconnect node with different detected hardware -> should preserve user limits & rules
	reconnected, err := repo.UpsertNodeRegistration("node-1", "Gaming-PC", "windows", "amd64", protocol.Capabilities{NVENC: true, QSV: true, CPU: true})
	if err != nil {
		t.Fatalf("reconnect UpsertNodeRegistration: %v", err)
	}
	if reconnected.Capabilities.MaxConcurrentGPU != 2 || !reconnected.Capabilities.QSV || len(reconnected.CourtesyRules.PauseOnProcesses) != 1 {
		t.Fatalf("expected user settings preserved on reconnect, got %+v", reconnected)
	}

	// Upsert 2 pending jobs and verify FIFO claim
	j1, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID:       lib.ID,
		RelativePath:    "movie1.mp4",
		SourceSizeBytes: 1000,
		SourceMtime:     100,
		SourceCodec:     "h264",
		DurationSec:     120,
		Status:          protocol.JobStatusPending,
	})
	if err != nil {
		t.Fatalf("UpsertScannedJob 1: %v", err)
	}
	j2, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID:       lib.ID,
		RelativePath:    "movie2.mp4",
		SourceSizeBytes: 2000,
		SourceMtime:     101,
		SourceCodec:     "h264",
		DurationSec:     120,
		Status:          protocol.JobStatusPending,
	})
	if err != nil {
		t.Fatalf("UpsertScannedJob 2: %v", err)
	}

	claimed1, _, _, err := repo.ClaimNextPendingJob("node-1", []string{"hevc_nvenc"}, 0, 0, nil, protocol.NodeRoutingRules{})
	if err != nil || claimed1.ID != j1.ID {
		t.Fatalf("expected FIFO claim of job %d, got %+v err=%v", j1.ID, claimed1, err)
	}
	claimed2, _, _, err := repo.ClaimNextPendingJob("node-1", []string{"hevc_nvenc"}, 0, 0, nil, protocol.NodeRoutingRules{})
	if err != nil || claimed2.ID != j2.ID {
		t.Fatalf("expected FIFO claim of job %d, got %+v err=%v", j2.ID, claimed2, err)
	}
	if _, _, _, err := repo.ClaimNextPendingJob("node-1", []string{"hevc_nvenc"}, 0, 0, nil, protocol.NodeRoutingRules{}); !errors.Is(err, ErrNoPendingJob) {
		t.Fatalf("expected ErrNoPendingJob, got %v", err)
	}

	// Updating progress on j2 should keep ListActiveJobs stably ordered by id ASC
	if _, err := repo.UpdateJobProgress(j2.ID, "node-1", protocol.JobStatusEncoding, 50.0, 60.0, 10, "hevc_nvenc"); err != nil {
		t.Fatalf("UpdateJobProgress j2: %v", err)
	}
	active, err := repo.ListActiveJobs()
	if err != nil || len(active) != 2 || active[0].ID != j1.ID || active[1].ID != j2.ID {
		t.Fatalf("expected stable active job order [%d, %d], got %+v err=%v", j1.ID, j2.ID, active, err)
	}

	// Complete job 1 and verify stats
	if _, err := repo.CompleteJob(j1.ID, 600, "movie1.mkv", 200, "hevc_nvenc"); err != nil {
		t.Fatalf("CompleteJob: %v", err)
	}
	stats, err := repo.GetDashboardStats()
	if err != nil {
		t.Fatalf("GetDashboardStats: %v", err)
	}
	if stats.TotalSavedBytes != 400 || stats.CompletedCount != 1 || stats.ActiveCount != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}

	// Requeue stale job 2 by backdating node-1 heartbeat
	if _, err := db.Exec(`UPDATE nodes SET last_heartbeat = ? WHERE id = 'node-1'`, time.Now().UTC().Add(-2*time.Minute)); err != nil {
		t.Fatalf("backdate heartbeat: %v", err)
	}
	staleNodes, affected, err := repo.RequeueStaleJobs(60*time.Second, 3)
	if err != nil || len(staleNodes) != 1 || len(affected) != 1 || affected[0] != j2.ID {
		t.Fatalf("unexpected stale requeue result: nodes=%v jobs=%v err=%v", staleNodes, affected, err)
	}
	j2After, err := repo.GetJob(j2.ID)
	if err != nil || j2After.Status != protocol.JobStatusPending || j2After.RetryCount != 1 {
		t.Fatalf("expected job 2 requeued with retry_count=1, got %+v err=%v", j2After, err)
	}
}

func TestLowSpaceClaimGuardrail(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repo := NewRepository(db)
	lib := &protocol.Library{Name: "4K", SourcePath: "/media/movies", OutputMode: protocol.OutputModeOverwrite, Enabled: true}
	if err := repo.CreateLibrary(lib); err != nil {
		t.Fatal(err)
	}

	const giB = int64(1 << 30)
	bigJob, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID:       lib.ID,
		RelativePath:    "big_20gb.mkv",
		SourceSizeBytes: 20 * giB,
		Status:          protocol.JobStatusPending,
	})
	if err != nil {
		t.Fatal(err)
	}
	smallJob, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID:       lib.ID,
		RelativePath:    "small_2gb.mkv",
		SourceSizeBytes: 2 * giB,
		Status:          protocol.JobStatusPending,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Small node (10 GB free / 32 GB total) cannot fit 20 GB (needs 46 GB) -> claims 2 GB (needs 6.4 GB)
	claimedSmall, _, _, err := repo.ClaimNextPendingJob("small-node", []string{"hevc_qsv"}, 10*giB, 32*giB, nil, protocol.NodeRoutingRules{})
	if err != nil || claimedSmall.ID != smallJob.ID {
		t.Fatalf("expected small node to skip bigJob and claim smallJob (%d), got %+v err=%v", smallJob.ID, claimedSmall, err)
	}

	// Big node (100 GB free / 500 GB total) claims the remaining 20 GB job
	claimedBig, _, _, err := repo.ClaimNextPendingJob("big-node", []string{"hevc_nvenc"}, 100*giB, 500*giB, nil, protocol.NodeRoutingRules{})
	if err != nil || claimedBig.ID != bigJob.ID {
		t.Fatalf("expected big node to claim bigJob (%d), got %+v err=%v", bigJob.ID, claimedBig, err)
	}
}

func TestPrioritySortOrderAV1AndNodeRouting(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repo := NewRepository(db)

	libHigh := &protocol.Library{
		Name:        "HighPri-AV1",
		SourcePath:  "/media/av1",
		OutputMode:  protocol.OutputModeOverwrite,
		TargetCodec: protocol.TargetCodecAV1,
		Priority:    protocol.PriorityHigh,
		Enabled:     true,
	}
	libNorm := &protocol.Library{
		Name:        "Normal-HEVC",
		SourcePath:  "/media/hevc",
		OutputMode:  protocol.OutputModeOverwrite,
		TargetCodec: protocol.TargetCodecHEVC,
		Priority:    protocol.PriorityNormal,
		Enabled:     true,
	}
	libLow := &protocol.Library{
		Name:        "Low-HEVC",
		SourcePath:  "/media/low",
		OutputMode:  protocol.OutputModeOverwrite,
		TargetCodec: protocol.TargetCodecHEVC,
		Priority:    protocol.PriorityLow,
		Enabled:     true,
	}
	for _, l := range []*protocol.Library{libHigh, libNorm, libLow} {
		if err := repo.CreateLibrary(l); err != nil {
			t.Fatal(err)
		}
	}

	addJob := func(libID int64, rel string, size int64, height int) *protocol.Job {
		t.Helper()
		j, err := repo.UpsertScannedJob(&protocol.Job{
			LibraryID:       libID,
			RelativePath:    rel,
			SourceSizeBytes: size,
			VideoHeight:     height,
			Status:          protocol.JobStatusPending,
		})
		if err != nil {
			t.Fatal(err)
		}
		return j
	}

	jLowBig := addJob(libLow.ID, "low-big.mkv", 9000, 1080)
	jNormSmall1080 := addJob(libNorm.ID, "norm-1080.mkv", 1000, 1080)
	jNormBig4K := addJob(libNorm.ID, "norm-4k.mkv", 5000, 2160)
	jHighAV1 := addJob(libHigh.ID, "high-av1.mkv", 3000, 2160)

	// Switch global sort order to largest-first
	if err := repo.SetQueueSortOrder(protocol.QueueOrderLargest); err != nil {
		t.Fatal(err)
	}

	// HEVC-only 1080p node: must skip HighPri-AV1 (no AV1 encoder) AND skip norm-4k (2160 > 1080),
	// so it claims norm-1080 rather than low-big (higher library priority wins).
	hevc1080Routing := protocol.NodeRoutingRules{MaxResolutionHeight: 1080}
	c1, _, enc1, err := repo.ClaimNextPendingJob("qsv-node", []string{"hevc_qsv"}, 0, 0, nil, hevc1080Routing)
	if err != nil || c1.ID != jNormSmall1080.ID || enc1 != "hevc_qsv" {
		t.Fatalf("expected norm-1080 with hevc_qsv, got job=%+v enc=%q err=%v", c1, enc1, err)
	}

	// RTX 4070 node with AV1 + HEVC claims HighPri-AV1 first and receives av1_nvenc
	c2, lib2, enc2, err := repo.ClaimNextPendingJob("rtx-node", []string{"hevc_nvenc", "av1_nvenc"}, 0, 0, nil, protocol.NodeRoutingRules{})
	if err != nil || c2.ID != jHighAV1.ID || lib2.TargetCodec != protocol.TargetCodecAV1 || enc2 != "av1_nvenc" {
		t.Fatalf("expected HighPri-AV1 with av1_nvenc, got job=%+v lib=%+v enc=%q err=%v", c2, lib2, enc2, err)
	}

	// AllowedLibraryIDs restricts node to Low-HEVC only
	lowOnly := protocol.NodeRoutingRules{AllowedLibraryIDs: []int64{libLow.ID}}
	c3, _, _, err := repo.ClaimNextPendingJob("low-node", []string{"hevc_nvenc"}, 0, 0, nil, lowOnly)
	if err != nil || c3.ID != jLowBig.ID {
		t.Fatalf("expected low-big via AllowedLibraryIDs, got %+v err=%v", c3, err)
	}

	// DisabledEncoders prevents claiming HEVC with hevc_nvenc when it is disabled
	disRouting := protocol.NodeRoutingRules{DisabledEncoders: []string{"hevc_nvenc"}}
	if _, _, _, err := repo.ClaimNextPendingJob("rtx-node", []string{"hevc_nvenc", "av1_nvenc"}, 0, 0, nil, disRouting); !errors.Is(err, ErrNoPendingJob) {
		t.Fatalf("expected ErrNoPendingJob when hevc_nvenc disabled, got %v", err)
	}

	// Unblocking claims remaining 4K HEVC job; switch to smallest/newest verified too
	c4, _, _, err := repo.ClaimNextPendingJob("rtx-node", []string{"hevc_nvenc"}, 0, 0, nil, protocol.NodeRoutingRules{})
	if err != nil || c4.ID != jNormBig4K.ID {
		t.Fatalf("expected remaining norm-4k job, got %+v err=%v", c4, err)
	}
}

func TestLegacySchemaMigration(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Create v1.0 legacy tables lacking Slice A columns
	legacy := []string{
		`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);`,
		`CREATE TABLE libraries (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			source_path TEXT NOT NULL,
			output_mode TEXT NOT NULL DEFAULT 'overwrite',
			destination_path TEXT NOT NULL DEFAULT '',
			archive_path TEXT NOT NULL DEFAULT '',
			skip_if_already_hevc INTEGER NOT NULL DEFAULT 1,
			min_bitrate_kbps INTEGER NOT NULL DEFAULT 0,
			min_savings_percent REAL NOT NULL DEFAULT 10.0,
			quality_tier TEXT NOT NULL DEFAULT 'balanced',
			keep_languages TEXT NOT NULL DEFAULT '["eng","und"]',
			keep_default_audio INTEGER NOT NULL DEFAULT 1,
			keep_forced_subs INTEGER NOT NULL DEFAULT 1,
			extra_ffmpeg_args TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE TABLE nodes (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			os TEXT NOT NULL DEFAULT '',
			arch TEXT NOT NULL DEFAULT '',
			capabilities_json TEXT NOT NULL,
			courtesy_rules_json TEXT NOT NULL,
			path_mappings_json TEXT NOT NULL DEFAULT '[]',
			status TEXT NOT NULL DEFAULT 'online',
			pause_reason TEXT NOT NULL DEFAULT '',
			last_heartbeat DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE TABLE jobs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			library_id INTEGER NOT NULL,
			relative_path TEXT NOT NULL,
			output_relative_path TEXT NOT NULL DEFAULT '',
			source_size_bytes INTEGER NOT NULL DEFAULT 0,
			source_mtime INTEGER NOT NULL DEFAULT 0,
			output_mtime INTEGER NOT NULL DEFAULT 0,
			source_codec TEXT NOT NULL DEFAULT '',
			source_bitrate_kbps INTEGER NOT NULL DEFAULT 0,
			duration_sec REAL NOT NULL DEFAULT 0,
			stream_map_json TEXT NOT NULL DEFAULT '{}',
			status TEXT NOT NULL DEFAULT 'pending',
			skip_reason TEXT NOT NULL DEFAULT '',
			force_encode INTEGER NOT NULL DEFAULT 0,
			assigned_node_id TEXT NOT NULL DEFAULT '',
			output_size_bytes INTEGER NOT NULL DEFAULT 0,
			encoder_used TEXT NOT NULL DEFAULT '',
			progress_percent REAL NOT NULL DEFAULT 0,
			fps REAL NOT NULL DEFAULT 0,
			eta_sec INTEGER NOT NULL DEFAULT 0,
			retry_count INTEGER NOT NULL DEFAULT 0,
			error_message TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			completed_at DATETIME,
			UNIQUE(library_id, relative_path)
		);`,
		`INSERT INTO libraries(name, source_path) VALUES('LegacyMovies', '/media/legacy');`,
	}
	for _, q := range legacy {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("seed legacy schema: %v", err)
		}
	}

	if err := migrate(db); err != nil {
		t.Fatalf("migrate legacy schema: %v", err)
	}
	// Running migrate a second time must remain idempotent
	if err := migrate(db); err != nil {
		t.Fatalf("second migrate failed: %v", err)
	}

	repo := NewRepository(db)
	libs, err := repo.ListLibraries()
	if err != nil || len(libs) != 1 || libs[0].TargetCodec != protocol.TargetCodecHEVC || libs[0].Priority != protocol.PriorityNormal {
		t.Fatalf("unexpected migrated library: %+v err=%v", libs, err)
	}
	if libs[0].MaxOutputHeight != 0 || libs[0].CropBlackBars || libs[0].CustomQuality != 24 || libs[0].CustomSpeed != 3 ||
		libs[0].AudioMode != protocol.AudioModeCopy || libs[0].AudioCodec != protocol.AudioCodecEAC3 {
		t.Fatalf("unexpected migrated wizard defaults: %+v", libs[0])
	}

	// Verify VideoCopy job claims with encoder="copy" even on an HEVC-only node for an AV1 library
	av1Lib := &protocol.Library{
		Name:           "AV1Cleanup",
		SourcePath:     "/media/av1",
		OutputMode:     protocol.OutputModeOverwrite,
		TargetCodec:    protocol.TargetCodecAV1,
		CropBlackBars:  true,
		AllowedNodeIDs: []string{"node-a", "node-b"},
		Enabled:        true,
	}
	if err := repo.CreateLibrary(av1Lib); err != nil {
		t.Fatal(err)
	}
	gotAV1Lib, err := repo.GetLibrary(av1Lib.ID)
	if err != nil || !gotAV1Lib.CropBlackBars || len(gotAV1Lib.AllowedNodeIDs) != 2 {
		t.Fatalf("expected CropBlackBars=true & AllowedNodeIDs=[node-a,node-b], got lib=%+v err=%v", gotAV1Lib, err)
	}
	av1Lib.CropBlackBars = false
	av1Lib.AllowedNodeIDs = []string{}
	if err := repo.UpdateLibrary(av1Lib); err != nil {
		t.Fatal(err)
	}
	gotAV1Lib2, err := repo.GetLibrary(av1Lib.ID)
	if err != nil || gotAV1Lib2.CropBlackBars || len(gotAV1Lib2.AllowedNodeIDs) != 0 {
		t.Fatalf("expected CropBlackBars=false & empty AllowedNodeIDs after update, got lib=%+v err=%v", gotAV1Lib2, err)
	}
	if _, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID:    av1Lib.ID,
		RelativePath: "remux_only.mkv",
		StreamMap:    protocol.StreamMap{VideoIndex: 0, VideoCopy: true},
		Status:       protocol.JobStatusPending,
	}); err != nil {
		t.Fatal(err)
	}
	claimed, _, enc, err := repo.ClaimNextPendingJob("hevc-only-node", []string{"hevc_qsv"}, 0, 0, nil, protocol.NodeRoutingRules{})
	if err != nil || enc != "copy" || !claimed.StreamMap.VideoCopy {
		t.Fatalf("expected VideoCopy job to claim with encoder='copy', got job=%+v enc=%q err=%v", claimed, enc, err)
	}
}

func TestStagedStatusAndReleaseJob(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repo := NewRepository(db)
	lib := &protocol.Library{
		Name:       "TV",
		SourcePath: "/media/tv",
		OutputMode: protocol.OutputModeOverwrite,
		Enabled:    true,
	}
	if err := repo.CreateLibrary(lib); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertNodeRegistration("node-a", "NodeA", "linux", "amd64", protocol.Capabilities{CPU: true, MaxConcurrentCPU: 1}); err != nil {
		t.Fatal(err)
	}

	j1, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID:    lib.ID,
		RelativePath: "ep1.mkv",
		StreamMap:    protocol.StreamMap{VideoIndex: 0},
		Status:       protocol.JobStatusPending,
	})
	if err != nil {
		t.Fatal(err)
	}
	j2, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID:    lib.ID,
		RelativePath: "ep2.mkv",
		StreamMap:    protocol.StreamMap{VideoIndex: 0},
		Status:       protocol.JobStatusPending,
	})
	if err != nil {
		t.Fatal(err)
	}

	c1, _, _, err := repo.ClaimNextPendingJob("node-a", []string{"libx265"}, 0, 0, nil, protocol.NodeRoutingRules{})
	if err != nil || c1.ID != j1.ID {
		t.Fatalf("expected claim j1, got %+v err=%v", c1, err)
	}
	if _, err := repo.UpdateJobProgress(j1.ID, "node-a", protocol.JobStatusEncoding, 40, 30, 12, "libx265"); err != nil {
		t.Fatal(err)
	}

	c2, _, _, err := repo.ClaimNextPendingJob("node-a", []string{"libx265"}, 0, 0, nil, protocol.NodeRoutingRules{})
	if err != nil || c2.ID != j2.ID {
		t.Fatalf("expected claim j2, got %+v err=%v", c2, err)
	}
	if _, err := repo.UpdateJobProgress(j2.ID, "node-a", protocol.JobStatusStaged, 100, 0, 0, "libx265"); err != nil {
		t.Fatal(err)
	}

	active, err := repo.ListActiveJobs()
	if err != nil || len(active) != 2 {
		t.Fatalf("expected 2 active jobs including staged, got %+v err=%v", active, err)
	}
	stats, err := repo.GetDashboardStats()
	if err != nil || stats.ActiveCount != 2 {
		t.Fatalf("expected stats.ActiveCount=2, got %+v err=%v", stats, err)
	}

	// Releasing j2 resets it cleanly to pending with retry_count=0
	released, err := repo.ReleaseJob(j2.ID, "node-a")
	if err != nil || released.Status != protocol.JobStatusPending || released.AssignedNodeID != "" || released.RetryCount != 0 {
		t.Fatalf("unexpected released job: %+v err=%v", released, err)
	}
	// Releasing an actively encoding job must be a no-op
	unchanged, err := repo.ReleaseJob(j1.ID, "node-a")
	if err != nil || unchanged.Status != protocol.JobStatusEncoding {
		t.Fatalf("expected encoding job not to be released, got %+v err=%v", unchanged, err)
	}
}

func TestNodePriorityOverflowAndLibraryAllowedNodes(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repo := NewRepository(db)
	if err := repo.SetQueueSortOrder(protocol.QueueOrderFIFO); err != nil {
		t.Fatal(err)
	}

	libAll := &protocol.Library{Name: "AllNodes", SourcePath: "/media/all", OutputMode: protocol.OutputModeOverwrite, Enabled: true}
	libRTXOnly := &protocol.Library{Name: "RTXOnly", SourcePath: "/media/rtx", OutputMode: protocol.OutputModeOverwrite, AllowedNodeIDs: []string{"rtx-node"}, Enabled: true}
	libQSVOnly := &protocol.Library{Name: "QSVOnly", SourcePath: "/media/qsv", OutputMode: protocol.OutputModeOverwrite, AllowedNodeIDs: []string{"qsv-node"}, Enabled: true}
	for _, l := range []*protocol.Library{libAll, libRTXOnly, libQSVOnly} {
		if err := repo.CreateLibrary(l); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Library.AllowedNodeIDs + Node.AllowedLibraryIDs AND enforcement
	if _, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID: libRTXOnly.ID, RelativePath: "rtx1.mkv", StreamMap: protocol.StreamMap{VideoIndex: 0}, Status: protocol.JobStatusPending,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := repo.ClaimNextPendingJobWithOptions(ClaimOptions{
		NodeID: "qsv-node", OfferedEncoders: []string{"hevc_qsv"}, Routing: protocol.NodeRoutingRules{Priority: 50},
	}); err != ErrNoPendingJob {
		t.Fatalf("expected ErrNoPendingJob when library restricts to rtx-node, got %v", err)
	}
	// If rtx-node restricts its AllowedLibraryIDs to libAll, it must NOT claim libRTXOnly either (AND logic)
	if _, _, _, _, err := repo.ClaimNextPendingJobWithOptions(ClaimOptions{
		NodeID: "rtx-node", OfferedEncoders: []string{"hevc_nvenc"}, Routing: protocol.NodeRoutingRules{Priority: 100, AllowedLibraryIDs: []int64{libAll.ID}},
	}); err != ErrNoPendingJob {
		t.Fatalf("expected AND logic to block rtx-node when node omits libRTXOnly, got %v", err)
	}
	// Matching node claims libRTXOnly cleanly
	cRTX, _, _, _, err := repo.ClaimNextPendingJobWithOptions(ClaimOptions{
		NodeID: "rtx-node", OfferedEncoders: []string{"hevc_nvenc"}, Routing: protocol.NodeRoutingRules{Priority: 100},
	})
	if err != nil || cRTX.RelativePath != "rtx1.mkv" {
		t.Fatalf("expected rtx-node to claim rtx1.mkv, got %+v err=%v", cRTX, err)
	}

	// 2. Per-job affinity isolation: idle high-priority node restricted to libAll must NOT block qsv-node on libQSVOnly
	if _, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID: libQSVOnly.ID, RelativePath: "qsv1.mkv", StreamMap: protocol.StreamMap{VideoIndex: 0}, Status: protocol.JobStatusPending,
	}); err != nil {
		t.Fatal(err)
	}
	rtxRestrictedPeer := PeerCandidate{
		NodeID: "rtx-node", Priority: 100, FreeGPUSlots: 1, GPUEncoders: []string{"hevc_nvenc"},
		Routing: protocol.NodeRoutingRules{Priority: 100, AllowedLibraryIDs: []int64{libAll.ID}},
	}
	cQSV, _, _, wakes, err := repo.ClaimNextPendingJobWithOptions(ClaimOptions{
		NodeID: "qsv-node", OfferedEncoders: []string{"hevc_qsv"}, Routing: protocol.NodeRoutingRules{Priority: 50},
		Peers: []PeerCandidate{rtxRestrictedPeer},
	})
	if err != nil || cQSV.RelativePath != "qsv1.mkv" || len(wakes) != 0 {
		t.Fatalf("expected qsv-node to claim qsv1.mkv unblocked with no wakes, got job=%+v wakes=%v err=%v", cQSV, wakes, err)
	}

	// 3. Priority gating (1 pending job in libAll): qsv-node yields to idle rtx-node and wakes it
	j1, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID: libAll.ID, RelativePath: "shared1.mkv", StreamMap: protocol.StreamMap{VideoIndex: 0}, Status: protocol.JobStatusPending,
	})
	if err != nil {
		t.Fatal(err)
	}
	rtxOpenPeer := PeerCandidate{
		NodeID: "rtx-node", Priority: 100, FreeGPUSlots: 1, GPUEncoders: []string{"hevc_nvenc"},
		Routing: protocol.NodeRoutingRules{Priority: 100},
	}
	_, _, _, wakes, err = repo.ClaimNextPendingJobWithOptions(ClaimOptions{
		NodeID: "qsv-node", OfferedEncoders: []string{"hevc_qsv"}, Routing: protocol.NodeRoutingRules{Priority: 50},
		Peers: []PeerCandidate{rtxOpenPeer},
	})
	if err != ErrNoPendingJob || len(wakes) != 1 || wakes[0] != "rtx-node" {
		t.Fatalf("expected qsv-node to yield shared1.mkv and wake rtx-node, got wakes=%v err=%v", wakes, err)
	}

	// 4. Simulated multi-slot overflow (2 pending jobs, rtx-node has 1 free slot): qsv-node yields j1 and claims j2!
	j2, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID: libAll.ID, RelativePath: "shared2.mkv", StreamMap: protocol.StreamMap{VideoIndex: 0}, Status: protocol.JobStatusPending,
	})
	if err != nil {
		t.Fatal(err)
	}
	c2, _, _, wakes, err := repo.ClaimNextPendingJobWithOptions(ClaimOptions{
		NodeID: "qsv-node", OfferedEncoders: []string{"hevc_qsv"}, Routing: protocol.NodeRoutingRules{Priority: 50},
		Peers: []PeerCandidate{rtxOpenPeer},
	})
	if err != nil || c2.ID != j2.ID || len(wakes) != 1 || wakes[0] != "rtx-node" {
		t.Fatalf("expected qsv-node to yield j1 (%d) and claim j2 (%d), got job=%+v wakes=%v err=%v", j1.ID, j2.ID, c2, wakes, err)
	}

	// rtx-node claims its yielded job j1 cleanly
	c1, _, _, _, err := repo.ClaimNextPendingJobWithOptions(ClaimOptions{
		NodeID: "rtx-node", OfferedEncoders: []string{"hevc_nvenc"}, Routing: protocol.NodeRoutingRules{Priority: 100},
	})
	if err != nil || c1.ID != j1.ID {
		t.Fatalf("expected rtx-node to claim j1 (%d), got %+v err=%v", j1.ID, c1, err)
	}

	// 5. Prefetch claim from high-priority rtx-node yields when only 1 job exists and qsv-node has an idle slot
	j3, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID: libAll.ID, RelativePath: "shared3.mkv", StreamMap: protocol.StreamMap{VideoIndex: 0}, Status: protocol.JobStatusPending,
	})
	if err != nil {
		t.Fatal(err)
	}
	qsvIdlePeer := PeerCandidate{
		NodeID: "qsv-node", Priority: 50, FreeGPUSlots: 1, GPUEncoders: []string{"hevc_qsv"},
		Routing: protocol.NodeRoutingRules{Priority: 50},
	}
	_, _, _, wakes, err = repo.ClaimNextPendingJobWithOptions(ClaimOptions{
		NodeID: "rtx-node", OfferedEncoders: []string{"hevc_nvenc"}, Routing: protocol.NodeRoutingRules{Priority: 100},
		IsPrefetch: true, Peers: []PeerCandidate{qsvIdlePeer},
	})
	if err != ErrNoPendingJob || len(wakes) != 1 || wakes[0] != "qsv-node" {
		t.Fatalf("expected prefetch on rtx-node to yield shared3 to idle qsv-node, got wakes=%v err=%v", wakes, err)
	}

	// 6. MinQueueDepth: cpu-node with MinQueueDepth=3 rejects when 2 compatible jobs remain, accepts when 3 exist
	if _, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID: libAll.ID, RelativePath: "shared4.mkv", StreamMap: protocol.StreamMap{VideoIndex: 0}, Status: protocol.JobStatusPending,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := repo.ClaimNextPendingJobWithOptions(ClaimOptions{
		NodeID: "cpu-node", OfferedEncoders: []string{"libx265"}, Routing: protocol.NodeRoutingRules{Priority: 10, MinQueueDepth: 3},
	}); err != ErrNoPendingJob {
		t.Fatalf("expected MinQueueDepth=3 to reject with only 2 pending jobs, got %v", err)
	}
	if _, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID: libAll.ID, RelativePath: "shared5.mkv", StreamMap: protocol.StreamMap{VideoIndex: 0}, Status: protocol.JobStatusPending,
	}); err != nil {
		t.Fatal(err)
	}
	cMinQ, _, _, _, err := repo.ClaimNextPendingJobWithOptions(ClaimOptions{
		NodeID: "cpu-node", OfferedEncoders: []string{"libx265"}, Routing: protocol.NodeRoutingRules{Priority: 10, MinQueueDepth: 3},
	})
	if err != nil || cMinQ.ID != j3.ID {
		t.Fatalf("expected MinQueueDepth=3 to claim earliest remaining job %d once 3 pending jobs exist, got %+v err=%v", j3.ID, cMinQ, err)
	}
}

func TestPerformanceReportsAndLegacyFallback(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repo := NewRepository(db)
	lib1 := &protocol.Library{Name: "Movies", SourcePath: "/media/movies", OutputMode: protocol.OutputModeOverwrite, Enabled: true}
	lib2 := &protocol.Library{Name: "Shows", SourcePath: "/media/shows", OutputMode: protocol.OutputModeOverwrite, Enabled: true}
	if err := repo.CreateLibrary(lib1); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateLibrary(lib2); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertNodeRegistration("rtx", "RTX-4070", "windows", "amd64", protocol.Capabilities{NVENC: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertNodeRegistration("qsv", "Proxmox-QSV", "linux", "amd64", protocol.Capabilities{QSV: true}); err != nil {
		t.Fatal(err)
	}

	// 1. Seed 1 legacy completed job (no job_runs row) from 48 hours ago
	legacyJob, err := repo.UpsertScannedJob(&protocol.Job{
		LibraryID: lib1.ID, RelativePath: "legacy_movie.mkv", SourceSizeBytes: 2000, VideoHeight: 1080, DurationSec: 600,
		StreamMap: protocol.StreamMap{VideoIndex: 0}, Status: protocol.JobStatusPending,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := repo.ClaimNextPendingJob("qsv", []string{"hevc_qsv"}, 0, 0, nil, protocol.NodeRoutingRules{}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CompleteJob(legacyJob.ID, 1000, "legacy_movie.mkv", 100, "hevc_qsv"); err != nil {
		t.Fatal(err)
	}
	oldTS := time.Now().UTC().Add(-48 * time.Hour)
	if _, err := db.Exec(`UPDATE jobs SET completed_at = ? WHERE id = ?`, oldTS, legacyJob.ID); err != nil {
		t.Fatal(err)
	}

	// 2. Record rich timed runs in job_runs
	now := time.Now().UTC()
	runs := []protocol.JobRunRecord{
		{
			JobID: 101, LibraryID: lib1.ID, NodeID: "rtx", RelativePath: "4k_film.mkv",
			EncoderUsed: "hevc_nvenc", SourceCodec: "h264", VideoHeight: 2160, DurationSec: 300,
			SourceSizeBytes: 4000, OutputSizeBytes: 2000,
			DownloadSec: 20, EncodeSec: 60, UploadSec: 15, AvgFPS: 120, Outcome: "completed", CompletedAt: now,
		},
		{
			JobID: 102, LibraryID: lib2.ID, NodeID: "qsv", RelativePath: "ep01.mkv",
			EncoderUsed: "hevc_qsv", SourceCodec: "h264", VideoHeight: 1080, DurationSec: 120,
			SourceSizeBytes: 1000, OutputSizeBytes: 600,
			DownloadSec: 5, EncodeSec: 40, UploadSec: 5, AvgFPS: 72, Outcome: "completed", CompletedAt: now,
		},
		{
			JobID: 103, LibraryID: lib2.ID, NodeID: "qsv", RelativePath: "ep02.mkv",
			EncoderUsed: "hevc_qsv", SourceCodec: "h264", VideoHeight: 1080, DurationSec: 120,
			SourceSizeBytes: 1000,
			DownloadSec: 5, EncodeSec: 10, Outcome: "failed", Reason: "ffmpeg exited 1", CompletedAt: now,
		},
		{
			JobID: 104, LibraryID: lib1.ID, NodeID: "rtx", RelativePath: "small.mkv",
			EncoderUsed: "hevc_nvenc", VideoHeight: 720, DurationSec: 60, SourceSizeBytes: 500,
			EncodeSec: 12, AvgFPS: 150, Outcome: "skipped", Reason: "Savings below threshold", CompletedAt: now,
		},
	}
	for _, r := range runs {
		if err := repo.RecordJobRun(r); err != nil {
			t.Fatal(err)
		}
	}

	// All-time report includes legacy job + new runs, while timing averages only timed completed runs
	rep, err := repo.GetPerformanceReport(ReportFilter{Range: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Summary.CompletedCount != 3 || rep.Summary.FailedCount != 1 || rep.Summary.SkippedCount != 1 {
		t.Fatalf("unexpected counts: %+v", rep.Summary)
	}
	// Total saved = (2000-1000) + (4000-2000) + (1000-600) = 3400 bytes
	if rep.Summary.TotalSavedBytes != 3400 {
		t.Fatalf("expected 3400 saved bytes, got %d", rep.Summary.TotalSavedBytes)
	}
	// Timed media = 300 + 120 = 420s; timed encode = 60 + 40 = 100s -> 4.2x realtime (legacy 600s job must NOT distort!)
	if rep.Summary.AvgRealtimeSpeed < 4.19 || rep.Summary.AvgRealtimeSpeed > 4.21 {
		t.Fatalf("expected AvgRealtimeSpeed ~4.20x, got %.3f", rep.Summary.AvgRealtimeSpeed)
	}
	// Weighted FPS = (120*60 + 72*40) / 100 = 100.8
	if rep.Summary.WeightedAvgFPS < 100.7 || rep.Summary.WeightedAvgFPS > 100.9 {
		t.Fatalf("expected WeightedAvgFPS ~100.8, got %.2f", rep.Summary.WeightedAvgFPS)
	}

	// 24h range excludes legacy 48h job
	rep24, err := repo.GetPerformanceReport(ReportFilter{Range: "24h"})
	if err != nil {
		t.Fatal(err)
	}
	if rep24.Summary.CompletedCount != 2 || rep24.Summary.TotalSavedBytes != 2400 {
		t.Fatalf("expected 24h range to exclude 48h legacy job, got %+v", rep24.Summary)
	}

	// Node filter isolates rtx
	repRTX, err := repo.GetPerformanceReport(ReportFilter{Range: "all", NodeID: "rtx"})
	if err != nil {
		t.Fatal(err)
	}
	if repRTX.Summary.CompletedCount != 1 || repRTX.Summary.SkippedCount != 1 || len(repRTX.Nodes) != 1 || repRTX.Nodes[0].NodeName != "RTX-4070" {
		t.Fatalf("unexpected RTX-filtered report: %+v", repRTX)
	}
	if len(repRTX.Encoders) != 1 || repRTX.Encoders[0].ResolutionTier != "4K" || repRTX.Encoders[0].RealtimeSpeed != 5.0 {
		t.Fatalf("expected 4K NVENC at 5.0x realtime, got %+v", repRTX.Encoders)
	}
}
