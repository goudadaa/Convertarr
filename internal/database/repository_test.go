package database

import (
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

	claimed1, _, err := repo.ClaimNextPendingJob("node-1", "hevc_nvenc", 0, 0, nil)
	if err != nil || claimed1.ID != j1.ID {
		t.Fatalf("expected FIFO claim of job %d, got %+v err=%v", j1.ID, claimed1, err)
	}
	claimed2, _, err := repo.ClaimNextPendingJob("node-1", "hevc_nvenc", 0, 0, nil)
	if err != nil || claimed2.ID != j2.ID {
		t.Fatalf("expected FIFO claim of job %d, got %+v err=%v", j2.ID, claimed2, err)
	}
	if _, _, err := repo.ClaimNextPendingJob("node-1", "hevc_nvenc", 0, 0, nil); !errors.Is(err, ErrNoPendingJob) {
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
	claimedSmall, _, err := repo.ClaimNextPendingJob("small-node", "hevc_qsv", 10*giB, 32*giB, nil)
	if err != nil || claimedSmall.ID != smallJob.ID {
		t.Fatalf("expected small node to skip bigJob and claim smallJob (%d), got %+v err=%v", smallJob.ID, claimedSmall, err)
	}

	// Big node (100 GB free / 500 GB total) claims the remaining 20 GB job
	claimedBig, _, err := repo.ClaimNextPendingJob("big-node", "hevc_nvenc", 100*giB, 500*giB, nil)
	if err != nil || claimedBig.ID != bigJob.ID {
		t.Fatalf("expected big node to claim bigJob (%d), got %+v err=%v", bigJob.ID, claimedBig, err)
	}
}
