package scanner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"convertarr/internal/database"
	"convertarr/internal/media"
	"convertarr/internal/protocol"
)

func TestScanLibraryPreFiltersAndFingerprinting(t *testing.T) {
	db, err := database.Open(":memory:")
	if err != nil {
		t.Fatalf("Open db: %v", err)
	}
	defer db.Close()

	repo := database.NewRepository(db)
	srcDir := t.TempDir()
	destDir := t.TempDir()

	// Create 4 synthetic files
	writeDummy := func(dir, rel string, size int) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writeDummy(srcDir, "movies/h264_ok.mp4", 100)
	writeDummy(srcDir, "movies/already_hevc.mkv", 100)
	writeDummy(srcDir, "movies/low_bitrate.mp4", 100)
	writeDummy(srcDir, "movies/ignore.convertarr.tmp", 100)

	lib := &protocol.Library{
		Name:              "Test",
		SourcePath:        srcDir,
		OutputMode:        protocol.OutputModeMirror,
		DestinationPath:   destDir,
		SkipIfAlreadyHEVC: true,
		MinBitrateKbps:    2000,
		MinSavingsPercent: 10,
		QualityTier:       protocol.QualityBalanced,
		KeepLanguages:     []string{"eng", "und"},
		KeepDefaultAudio:  true,
		KeepForcedSubs:    true,
		Enabled:           true,
	}
	if err := repo.CreateLibrary(lib); err != nil {
		t.Fatal(err)
	}

	probeCalls := 0
	sc := NewScanner(repo, nil)
	sc.probeFn = func(ctx context.Context, path string) (*media.ProbeSummary, error) {
		probeCalls++
		base := filepath.Base(path)
		codec := "h264"
		bitrate := 5000
		if base == "already_hevc.mkv" {
			codec = "hevc"
		} else if base == "low_bitrate.mp4" {
			bitrate = 1200
		}
		return &media.ProbeSummary{
			VideoCodec:  codec,
			BitrateKbps: bitrate,
			DurationSec: 120,
			Raw: media.FFprobeOutput{
				Streams: []media.FFprobeStream{
					{Index: 0, CodecType: "video", CodecName: codec},
					{Index: 1, CodecType: "audio", CodecName: "aac", Tags: map[string]string{"language": "eng"}},
				},
			},
		}, nil
	}

	ev, err := sc.ScanLibrary(context.Background(), lib.ID)
	if err != nil {
		t.Fatalf("ScanLibrary: %v", err)
	}
	if ev.Scanned != 3 || ev.Queued != 1 || ev.Skipped != 2 {
		t.Fatalf("unexpected scan summary: %+v", ev)
	}
	if probeCalls != 3 {
		t.Fatalf("expected 3 probe calls, got %d", probeCalls)
	}

	// Second scan with unchanged files -> 0 new probe calls due to fingerprint cache
	ev2, err := sc.ScanLibrary(context.Background(), lib.ID)
	if err != nil {
		t.Fatalf("ScanLibrary 2: %v", err)
	}
	if ev2.Queued != 0 || ev2.Skipped != 0 || probeCalls != 3 {
		t.Fatalf("expected second scan to skip unchanged files without re-probing, ev=%+v probeCalls=%d", ev2, probeCalls)
	}
}

func TestScanLibraryMinFileSizeThreshold(t *testing.T) {
	db, err := database.Open(":memory:")
	if err != nil {
		t.Fatalf("Open db: %v", err)
	}
	defer db.Close()

	repo := database.NewRepository(db)
	srcDir := t.TempDir()

	writeFileSize := func(rel string, sizeBytes int) {
		p := filepath.Join(srcDir, filepath.FromSlash(rel))
		if err := os.WriteFile(p, make([]byte, sizeBytes), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	const miB = 1024 * 1024
	writeFileSize("small_512k.mkv", 512*1024)
	writeFileSize("big_2m.mkv", 2*miB)
	writeFileSize("forced_512k.mkv", 512*1024)

	lib := &protocol.Library{
		Name:              "SizedLib",
		SourcePath:        srcDir,
		OutputMode:        protocol.OutputModeOverwrite,
		MinFileSizeMB:     1,
		MinSavingsPercent: 10,
		QualityTier:       protocol.QualityBalanced,
		KeepLanguages:     []string{"eng"},
		Enabled:           true,
	}
	if err := repo.CreateLibrary(lib); err != nil {
		t.Fatal(err)
	}

	sc := NewScanner(repo, nil)
	sc.probeFn = func(ctx context.Context, path string) (*media.ProbeSummary, error) {
		return &media.ProbeSummary{
			VideoCodec:  "h264",
			VideoHeight: 1080,
			BitrateKbps: 5000,
			DurationSec: 60,
			Raw: media.FFprobeOutput{
				Streams: []media.FFprobeStream{
					{Index: 0, CodecType: "video", CodecName: "h264", Height: 1080},
					{Index: 1, CodecType: "audio", CodecName: "aac", Tags: map[string]string{"language": "eng"}},
				},
			},
		}, nil
	}

	// 1. Scan with MinFileSizeMB=1 -> big_2m queued, small_512k & forced_512k skipped
	ev, err := sc.ScanLibrary(context.Background(), lib.ID)
	if err != nil {
		t.Fatalf("ScanLibrary: %v", err)
	}
	if ev.Scanned != 3 || ev.Queued != 1 || ev.Skipped != 2 {
		t.Fatalf("unexpected scan counts: %+v", ev)
	}
	smallJob, err := repo.GetJobByLibraryAndPath(lib.ID, "small_512k.mkv")
	if err != nil || smallJob.Status != protocol.JobStatusSkipped || smallJob.SkipReason != skipReasonBelowMinSize {
		t.Fatalf("expected small_512k skipped for min size, got %+v err=%v", smallJob, err)
	}

	// 2. Override forced_512k so it becomes pending with force_encode=1, then lower MinFileSizeMB to 0 and re-scan
	forcedJob, err := repo.GetJobByLibraryAndPath(lib.ID, "forced_512k.mkv")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.OverrideSkipJob(forcedJob.ID); err != nil {
		t.Fatal(err)
	}

	lib.MinFileSizeMB = 0
	if err := repo.UpdateLibrary(lib); err != nil {
		t.Fatal(err)
	}
	ev2, err := sc.ScanLibrary(context.Background(), lib.ID)
	if err != nil {
		t.Fatalf("ScanLibrary after lowering min_file_size_mb: %v", err)
	}
	if ev2.Queued != 1 {
		t.Fatalf("expected small_512k re-queued when MinFileSizeMB=0, got %+v", ev2)
	}
	smallAfter, _ := repo.GetJobByLibraryAndPath(lib.ID, "small_512k.mkv")
	if smallAfter.Status != protocol.JobStatusPending {
		t.Fatalf("expected small_512k status pending, got %+v", smallAfter)
	}

	// 3. Raise MinFileSizeMB to 5 -> skips big_2m (2MB < 5MB) and small_512k, preserves forced_512k (force_encode=1)
	skippedIDs, err := repo.SkipPendingJobsBelowMinSize(lib.ID, 5*miB)
	if err != nil {
		t.Fatalf("SkipPendingJobsBelowMinSize: %v", err)
	}
	if len(skippedIDs) != 2 {
		t.Fatalf("expected 2 non-forced jobs skipped, got %v", skippedIDs)
	}
	forcedAfter, _ := repo.GetJobByLibraryAndPath(lib.ID, "forced_512k.mkv")
	if forcedAfter.Status != protocol.JobStatusPending || !forcedAfter.ForceEncode {
		t.Fatalf("expected forced job to remain pending, got %+v", forcedAfter)
	}
}

func TestScanResolutionCapAndCleanupRemux(t *testing.T) {
	db, err := database.Open(":memory:")
	if err != nil {
		t.Fatalf("Open db: %v", err)
	}
	defer db.Close()

	repo := database.NewRepository(db)
	srcDir := t.TempDir()

	for _, name := range []string{"4k_hevc.mkv", "1080p_hevc_truehd.mkv", "1080p_hevc_clean.mkv"} {
		if err := os.WriteFile(filepath.Join(srcDir, name), make([]byte, 1024), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	lib := &protocol.Library{
		Name:                 "CapAndClean",
		SourcePath:           srcDir,
		OutputMode:           protocol.OutputModeOverwrite,
		TargetCodec:          protocol.TargetCodecHEVC,
		MaxOutputHeight:      1080,
		SkipIfAlreadyHEVC:    true,
		KeepLanguages:        []string{"eng"},
		AudioMode:            protocol.AudioModeLosslessOnly,
		AudioCodec:           protocol.AudioCodecEAC3,
		CleanupExistingCodec: true,
		Enabled:              true,
	}
	if err := repo.CreateLibrary(lib); err != nil {
		t.Fatal(err)
	}

	sc := NewScanner(repo, nil)
	sc.probeFn = func(ctx context.Context, path string) (*media.ProbeSummary, error) {
		switch filepath.Base(path) {
		case "4k_hevc.mkv":
			return &media.ProbeSummary{
				VideoCodec:  "hevc",
				VideoHeight: 2160,
				DurationSec: 120,
				Raw: media.FFprobeOutput{
					Streams: []media.FFprobeStream{
						{Index: 0, CodecType: "video", CodecName: "hevc", Height: 2160},
						{Index: 1, CodecType: "audio", CodecName: "aac", Channels: 2, Tags: map[string]string{"language": "eng"}},
					},
				},
			}, nil
		case "1080p_hevc_truehd.mkv":
			return &media.ProbeSummary{
				VideoCodec:  "hevc",
				VideoHeight: 1080,
				DurationSec: 120,
				Raw: media.FFprobeOutput{
					Streams: []media.FFprobeStream{
						{Index: 0, CodecType: "video", CodecName: "hevc", Height: 1080},
						{Index: 1, CodecType: "audio", CodecName: "truehd", Channels: 8, Tags: map[string]string{"language": "eng"}},
					},
				},
			}, nil
		default:
			return &media.ProbeSummary{
				VideoCodec:  "hevc",
				VideoHeight: 1080,
				DurationSec: 120,
				Raw: media.FFprobeOutput{
					Streams: []media.FFprobeStream{
						{Index: 0, CodecType: "video", CodecName: "hevc", Height: 1080},
						{Index: 1, CodecType: "audio", CodecName: "eac3", Channels: 6, Tags: map[string]string{"language": "eng"}},
					},
				},
			}, nil
		}
	}

	ev, err := sc.ScanLibrary(context.Background(), lib.ID)
	if err != nil {
		t.Fatalf("ScanLibrary: %v", err)
	}
	if ev.Scanned != 3 || ev.Queued != 2 || ev.Skipped != 1 {
		t.Fatalf("unexpected scan summary: %+v", ev)
	}

	j4k, _ := repo.GetJobByLibraryAndPath(lib.ID, "4k_hevc.mkv")
	if j4k.Status != protocol.JobStatusPending || j4k.StreamMap.VideoCopy {
		t.Fatalf("expected 4k_hevc queued for full downscale transcode (VideoCopy=false), got %+v", j4k)
	}

	jTrueHD, _ := repo.GetJobByLibraryAndPath(lib.ID, "1080p_hevc_truehd.mkv")
	if jTrueHD.Status != protocol.JobStatusPending || !jTrueHD.StreamMap.VideoCopy {
		t.Fatalf("expected 1080p_hevc_truehd queued with VideoCopy=true, got %+v", jTrueHD)
	}

	jClean, _ := repo.GetJobByLibraryAndPath(lib.ID, "1080p_hevc_clean.mkv")
	if jClean.Status != protocol.JobStatusSkipped {
		t.Fatalf("expected 1080p_hevc_clean skipped, got %+v", jClean)
	}
}
