package scanner

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"convertarr/internal/database"
	"convertarr/internal/media"
	"convertarr/internal/protocol"
)

var supportedExts = map[string]bool{
	".mkv": true,
	".mp4": true,
	".avi": true,
	".mov": true,
	".m4v": true,
	".ts":  true,
}

// Emitter receives scan progress and job updates for live UI broadcasting.
type Emitter interface {
	EmitScanStatus(ev protocol.ScanStatusEvent)
	EmitJobUpdate(job *protocol.Job)
	EmitStatsUpdate()
}

// Scanner discovers video files in enabled libraries, runs ffprobe, applies pre-filters,
// and queues jobs in SQLite.
type Scanner struct {
	repo     *database.Repository
	emitter  Emitter
	probeFn  func(ctx context.Context, path string) (*media.ProbeSummary, error)
	locksMu  sync.Mutex
	libLocks map[int64]*sync.Mutex
}

func NewScanner(repo *database.Repository, emitter Emitter) *Scanner {
	return &Scanner{
		repo:     repo,
		emitter:  emitter,
		probeFn:  media.Probe,
		libLocks: make(map[int64]*sync.Mutex),
	}
}

func (s *Scanner) libraryLock(id int64) *sync.Mutex {
	s.locksMu.Lock()
	defer s.locksMu.Unlock()
	m, ok := s.libLocks[id]
	if !ok {
		m = &sync.Mutex{}
		s.libLocks[id] = m
	}
	return m
}

// RunPeriodic scans all enabled libraries immediately and on the configured interval.
func (s *Scanner) RunPeriodic(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.ScanAll(ctx)
		}
	}
}

// ScanAll scans every enabled library sequentially.
func (s *Scanner) ScanAll(ctx context.Context) {
	libs, err := s.repo.ListLibraries()
	if err != nil {
		log.Printf("[scanner] list libraries error: %v", err)
		return
	}
	for _, lib := range libs {
		if ctx.Err() != nil {
			return
		}
		if !lib.Enabled {
			continue
		}
		if _, err := s.ScanLibrary(ctx, lib.ID); err != nil {
			log.Printf("[scanner] scan library %d (%s) error: %v", lib.ID, lib.Name, err)
		}
	}
}

// ScanLibrary walks a single library's source_path and upserts discovered media jobs.
func (s *Scanner) ScanLibrary(ctx context.Context, libraryID int64) (protocol.ScanStatusEvent, error) {
	mu := s.libraryLock(libraryID)
	mu.Lock()
	defer mu.Unlock()

	lib, err := s.repo.GetLibrary(libraryID)
	if err != nil {
		return protocol.ScanStatusEvent{}, err
	}

	ev := protocol.ScanStatusEvent{
		LibraryID:   lib.ID,
		LibraryName: lib.Name,
		Scanning:    true,
	}
	s.emitScan(ev)

	info, err := os.Stat(lib.SourcePath)
	if err != nil || !info.IsDir() {
		ev.Scanning = false
		if err != nil {
			ev.Error = err.Error()
		} else {
			ev.Error = "source_path is not a directory"
		}
		s.emitScan(ev)
		return ev, errors.New(ev.Error)
	}

	walkErr := filepath.WalkDir(lib.SourcePath, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if strings.HasPrefix(name, ".") && path != lib.SourcePath {
				return filepath.SkipDir
			}
			return nil
		}

		lower := strings.ToLower(name)
		if strings.HasPrefix(name, ".") || strings.HasSuffix(lower, ".convertarr.tmp") || strings.HasSuffix(lower, ".tmp") {
			return nil
		}

		ext := filepath.Ext(lower)
		if !supportedExts[ext] {
			return nil
		}

		fInfo, err := d.Info()
		if err != nil || fInfo.Size() == 0 {
			return nil
		}

		relOS, err := filepath.Rel(lib.SourcePath, path)
		if err != nil {
			return nil
		}
		relPath := filepath.ToSlash(relOS)
		outputRelPath := ReplaceExtWithMKV(relPath)

		ev.Scanned++
		queued, skipped := s.processFile(ctx, lib, path, relPath, outputRelPath, fInfo)
		if queued {
			ev.Queued++
		}
		if skipped {
			ev.Skipped++
		}
		if ev.Scanned%10 == 0 {
			s.emitScan(ev)
		}
		return nil
	})

	ev.Scanning = false
	if walkErr != nil && !errors.Is(walkErr, context.Canceled) {
		ev.Error = walkErr.Error()
	}
	s.emitScan(ev)
	if s.emitter != nil {
		s.emitter.EmitStatsUpdate()
	}
	return ev, walkErr
}

const skipReasonBelowMinSize = "Below minimum file size threshold"

func (s *Scanner) processFile(
	ctx context.Context,
	lib *protocol.Library,
	fullPath, relPath, outputRelPath string,
	fInfo os.FileInfo,
) (queued bool, skipped bool) {
	size := fInfo.Size()
	mtime := fInfo.ModTime().Unix()
	minBytes := int64(lib.MinFileSizeMB) * 1024 * 1024

	existing, err := s.repo.GetJobByLibraryAndPath(lib.ID, relPath)
	if err != nil && !errors.Is(err, database.ErrNotFound) {
		log.Printf("[scanner] db lookup error for %s: %v", relPath, err)
		return false, false
	}

	if existing != nil {
		switch existing.Status {
		case protocol.JobStatusPending:
			if !existing.ForceEncode && minBytes > 0 && size < minBytes {
				if saved, err := s.repo.SkipJob(existing.ID, skipReasonBelowMinSize); err == nil && s.emitter != nil {
					s.emitter.EmitJobUpdate(saved)
				}
				return false, true
			}
			return false, false
		case protocol.JobStatusAssigned, protocol.JobStatusTransferring, protocol.JobStatusStaged,
			protocol.JobStatusEncoding, protocol.JobStatusVerifying, protocol.JobStatusUploading:
			return false, false
		case protocol.JobStatusCompleted, protocol.JobStatusSkipped:
			recheckMinSize := existing.Status == protocol.JobStatusSkipped &&
				existing.SkipReason == skipReasonBelowMinSize &&
				(minBytes == 0 || size >= minBytes)
			recheckCap := existing.Status == protocol.JobStatusSkipped &&
				(existing.SkipReason == "Already HEVC/AV1" || existing.SkipReason == "Already AV1") &&
				lib.MaxOutputHeight > 0 && existing.VideoHeight > lib.MaxOutputHeight+16
			if !recheckMinSize && !recheckCap && existing.SourceSizeBytes == size && existing.SourceMtime == mtime && !existing.ForceEncode {
				return false, false
			}
		}
	}

	// In overwrite/archive mode, an .mp4 becomes .mkv. Avoid re-scanning our own output.
	if lib.OutputMode != protocol.OutputModeMirror {
		if outJob, err := s.repo.GetJobByOutputPath(lib.ID, relPath); err == nil && outJob != nil {
			if outJob.OutputSizeBytes == size && outJob.OutputMtime == mtime {
				return false, false
			}
		}
	}

	// In mirror mode, skip if destination .mkv already exists and is at least as new as source.
	if lib.OutputMode == protocol.OutputModeMirror && lib.DestinationPath != "" {
		destPath := filepath.Join(lib.DestinationPath, filepath.FromSlash(outputRelPath))
		if destInfo, err := os.Stat(destPath); err == nil && destInfo.Size() > 0 && destInfo.ModTime().Unix() >= mtime {
			return false, false
		}
	}

	probe, err := s.probeFn(ctx, fullPath)
	if err != nil {
		log.Printf("[scanner] ffprobe failed for %s: %v", fullPath, err)
		return false, false
	}

	forceEncode := existing != nil && existing.ForceEncode
	job := &protocol.Job{
		LibraryID:          lib.ID,
		RelativePath:       relPath,
		OutputRelativePath: outputRelPath,
		SourceSizeBytes:    size,
		SourceMtime:        mtime,
		SourceCodec:        probe.VideoCodec,
		SourceBitrateKbps:  probe.BitrateKbps,
		VideoHeight:        probe.VideoHeight,
		DurationSec:        probe.DurationSec,
		ForceEncode:        forceEncode,
	}

	sm, err := media.BuildStreamMap(probe, lib.KeepLanguages, lib.KeepDefaultAudio, lib.KeepForcedSubs)
	if err != nil {
		job.Status = protocol.JobStatusSkipped
		job.SkipReason = err.Error()
		saved, err := s.repo.UpsertScannedJob(job)
		if err == nil && s.emitter != nil {
			s.emitter.EmitJobUpdate(saved)
		}
		return false, true
	}

	if !forceEncode && minBytes > 0 && size < minBytes {
		job.Status = protocol.JobStatusSkipped
		job.SkipReason = skipReasonBelowMinSize
		saved, err := s.repo.UpsertScannedJob(job)
		if err == nil && s.emitter != nil {
			s.emitter.EmitJobUpdate(saved)
		}
		return false, true
	}

	if !forceEncode && lib.MinBitrateKbps > 0 && probe.BitrateKbps > 0 && probe.BitrateKbps < lib.MinBitrateKbps {
		job.Status = protocol.JobStatusSkipped
		job.SkipReason = "Below minimum bitrate threshold"
		saved, err := s.repo.UpsertScannedJob(job)
		if err == nil && s.emitter != nil {
			s.emitter.EmitJobUpdate(saved)
		}
		return false, true
	}

	if !forceEncode && lib.SkipIfAlreadyHEVC {
		var alreadyTarget bool
		var skipCodecReason string
		if lib.TargetCodec == protocol.TargetCodecAV1 {
			if probe.VideoCodec == "av1" {
				alreadyTarget = true
				skipCodecReason = "Already AV1"
			}
		} else if probe.VideoCodec == "hevc" || probe.VideoCodec == "h265" || probe.VideoCodec == "av1" {
			alreadyTarget = true
			skipCodecReason = "Already HEVC/AV1"
		}

		if alreadyTarget {
			needsDownscale := lib.MaxOutputHeight > 0 && probe.VideoHeight > lib.MaxOutputHeight+16
			needsCleanup := lib.CleanupExistingCodec && (sm.DroppedAudioCount > 0 || sm.DroppedSubCount > 0 ||
				media.AudioNeedsTranscode(sm.AudioStreams, lib.AudioMode, lib.AudioCodec, lib.AudioDownmixStereo))

			if !needsDownscale && !needsCleanup {
				job.StreamMap = sm
				job.Status = protocol.JobStatusSkipped
				job.SkipReason = skipCodecReason
				saved, err := s.repo.UpsertScannedJob(job)
				if err == nil && s.emitter != nil {
					s.emitter.EmitJobUpdate(saved)
				}
				return false, true
			}
			if !needsDownscale && needsCleanup {
				sm.VideoCopy = true
			}
		}
	}

	job.StreamMap = sm
	job.Status = protocol.JobStatusPending
	saved, err := s.repo.UpsertScannedJob(job)
	if err != nil {
		log.Printf("[scanner] upsert job failed for %s: %v", relPath, err)
		return false, false
	}
	if s.emitter != nil {
		s.emitter.EmitJobUpdate(saved)
	}
	return true, false
}

func (s *Scanner) emitScan(ev protocol.ScanStatusEvent) {
	if s.emitter != nil {
		s.emitter.EmitScanStatus(ev)
	}
}

// ReplaceExtWithMKV converts a relative file path to its .mkv output equivalent.
func ReplaceExtWithMKV(relPath string) string {
	ext := filepath.Ext(relPath)
	if ext == "" {
		return relPath + ".mkv"
	}
	return strings.TrimSuffix(relPath, ext) + ".mkv"
}
