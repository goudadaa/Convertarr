package database

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"convertarr/internal/protocol"
)

var (
	ErrNotFound     = errors.New("record not found")
	ErrNoPendingJob = errors.New("no pending jobs available")
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

// --- Settings ---

func (r *Repository) GetSetting(key string) (string, error) {
	var val string
	err := r.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return val, err
}

func (r *Repository) SetSetting(key, value string) error {
	_, err := r.db.Exec(
		`INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value,
	)
	return err
}

func (r *Repository) GetOrCreateAPIKey() (string, bool, error) {
	val, err := r.GetSetting("api_key")
	if err == nil && val != "" {
		return val, false, nil
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		return "", false, err
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", false, err
	}
	key := "conv_" + hex.EncodeToString(buf)
	if err := r.SetSetting("api_key", key); err != nil {
		return "", false, err
	}
	return key, true, nil
}

func IsValidQueueSortOrder(order protocol.QueueSortOrder) bool {
	switch order {
	case protocol.QueueOrderFIFO, protocol.QueueOrderLargest, protocol.QueueOrderSmallest, protocol.QueueOrderNewest:
		return true
	default:
		return false
	}
}

func (r *Repository) GetQueueSortOrder() protocol.QueueSortOrder {
	val, err := r.GetSetting("queue_sort_order")
	if err != nil {
		return protocol.QueueOrderFIFO
	}
	order := protocol.QueueSortOrder(strings.TrimSpace(strings.ToLower(val)))
	if !IsValidQueueSortOrder(order) {
		return protocol.QueueOrderFIFO
	}
	return order
}

func (r *Repository) SetQueueSortOrder(order protocol.QueueSortOrder) error {
	if !IsValidQueueSortOrder(order) {
		order = protocol.QueueOrderFIFO
	}
	return r.SetSetting("queue_sort_order", string(order))
}

// --- Libraries ---

func (r *Repository) CreateLibrary(lib *protocol.Library) error {
	now := time.Now().UTC()
	normalizeLibraryDefaults(lib)
	langsJSON, err := json.Marshal(lib.KeepLanguages)
	if err != nil {
		return err
	}
	allowedNodesJSON, err := json.Marshal(lib.AllowedNodeIDs)
	if err != nil {
		return err
	}

	res, err := r.db.Exec(`
		INSERT INTO libraries (
			name, source_path, output_mode, destination_path, archive_path,
			target_codec, priority, max_output_height, crop_black_bars,
			skip_if_already_hevc, min_bitrate_kbps, min_file_size_mb, min_savings_percent,
			quality_tier, custom_quality, custom_speed,
			keep_languages, keep_default_audio, keep_forced_subs,
			audio_mode, audio_codec, audio_downmix_stereo, cleanup_existing_codec,
			extra_ffmpeg_args, allowed_node_ids, enabled, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		lib.Name, lib.SourcePath, string(lib.OutputMode), lib.DestinationPath, lib.ArchivePath,
		string(lib.TargetCodec), string(lib.Priority), lib.MaxOutputHeight, boolToInt(lib.CropBlackBars),
		boolToInt(lib.SkipIfAlreadyHEVC), lib.MinBitrateKbps, lib.MinFileSizeMB, lib.MinSavingsPercent,
		string(lib.QualityTier), lib.CustomQuality, lib.CustomSpeed,
		string(langsJSON), boolToInt(lib.KeepDefaultAudio), boolToInt(lib.KeepForcedSubs),
		string(lib.AudioMode), string(lib.AudioCodec), boolToInt(lib.AudioDownmixStereo), boolToInt(lib.CleanupExistingCodec),
		lib.ExtraFFmpegArgs, string(allowedNodesJSON), boolToInt(lib.Enabled), now, now,
	)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	lib.ID = id
	lib.CreatedAt = now
	lib.UpdatedAt = now
	return nil
}

func (r *Repository) UpdateLibrary(lib *protocol.Library) error {
	now := time.Now().UTC()
	normalizeLibraryDefaults(lib)
	langsJSON, err := json.Marshal(lib.KeepLanguages)
	if err != nil {
		return err
	}
	allowedNodesJSON, err := json.Marshal(lib.AllowedNodeIDs)
	if err != nil {
		return err
	}

	res, err := r.db.Exec(`
		UPDATE libraries SET
			name = ?, source_path = ?, output_mode = ?, destination_path = ?, archive_path = ?,
			target_codec = ?, priority = ?, max_output_height = ?, crop_black_bars = ?,
			skip_if_already_hevc = ?, min_bitrate_kbps = ?, min_file_size_mb = ?, min_savings_percent = ?,
			quality_tier = ?, custom_quality = ?, custom_speed = ?,
			keep_languages = ?, keep_default_audio = ?, keep_forced_subs = ?,
			audio_mode = ?, audio_codec = ?, audio_downmix_stereo = ?, cleanup_existing_codec = ?,
			extra_ffmpeg_args = ?, allowed_node_ids = ?, enabled = ?, updated_at = ?
		WHERE id = ?`,
		lib.Name, lib.SourcePath, string(lib.OutputMode), lib.DestinationPath, lib.ArchivePath,
		string(lib.TargetCodec), string(lib.Priority), lib.MaxOutputHeight, boolToInt(lib.CropBlackBars),
		boolToInt(lib.SkipIfAlreadyHEVC), lib.MinBitrateKbps, lib.MinFileSizeMB, lib.MinSavingsPercent,
		string(lib.QualityTier), lib.CustomQuality, lib.CustomSpeed,
		string(langsJSON), boolToInt(lib.KeepDefaultAudio), boolToInt(lib.KeepForcedSubs),
		string(lib.AudioMode), string(lib.AudioCodec), boolToInt(lib.AudioDownmixStereo), boolToInt(lib.CleanupExistingCodec),
		lib.ExtraFFmpegArgs, string(allowedNodesJSON), boolToInt(lib.Enabled), now, lib.ID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	lib.UpdatedAt = now
	return nil
}

func (r *Repository) DeleteLibrary(id int64) error {
	res, err := r.db.Exec(`DELETE FROM libraries WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repository) GetLibrary(id int64) (*protocol.Library, error) {
	row := r.db.QueryRow(`
		SELECT id, name, source_path, output_mode, destination_path, archive_path,
			target_codec, priority, max_output_height, crop_black_bars,
			skip_if_already_hevc, min_bitrate_kbps, min_file_size_mb, min_savings_percent,
			quality_tier, custom_quality, custom_speed,
			keep_languages, keep_default_audio, keep_forced_subs,
			audio_mode, audio_codec, audio_downmix_stereo, cleanup_existing_codec,
			extra_ffmpeg_args, allowed_node_ids, enabled, created_at, updated_at
		FROM libraries WHERE id = ?`, id)
	lib, err := scanLibrary(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return lib, err
}

func (r *Repository) ListLibraries() ([]protocol.Library, error) {
	rows, err := r.db.Query(`
		SELECT id, name, source_path, output_mode, destination_path, archive_path,
			target_codec, priority, max_output_height, crop_black_bars,
			skip_if_already_hevc, min_bitrate_kbps, min_file_size_mb, min_savings_percent,
			quality_tier, custom_quality, custom_speed,
			keep_languages, keep_default_audio, keep_forced_subs,
			audio_mode, audio_codec, audio_downmix_stereo, cleanup_existing_codec,
			extra_ffmpeg_args, allowed_node_ids, enabled, created_at, updated_at
		FROM libraries ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var libs []protocol.Library
	for rows.Next() {
		lib, err := scanLibrary(rows)
		if err != nil {
			return nil, err
		}
		libs = append(libs, *lib)
	}
	if libs == nil {
		libs = []protocol.Library{}
	}
	return libs, rows.Err()
}

func normalizeLibraryDefaults(lib *protocol.Library) {
	if lib.OutputMode == "" {
		lib.OutputMode = protocol.OutputModeOverwrite
	}
	if lib.TargetCodec == "" {
		lib.TargetCodec = protocol.TargetCodecHEVC
	}
	if lib.Priority == "" {
		lib.Priority = protocol.PriorityNormal
	}
	if lib.MaxOutputHeight < 0 {
		lib.MaxOutputHeight = 0
	}
	if lib.QualityTier == "" {
		lib.QualityTier = protocol.QualityBalanced
	}
	if lib.CustomQuality == 0 {
		lib.CustomQuality = 24
	} else if lib.CustomQuality < 16 {
		lib.CustomQuality = 16
	} else if lib.CustomQuality > 38 {
		lib.CustomQuality = 38
	}
	if lib.CustomSpeed == 0 {
		lib.CustomSpeed = 3
	} else if lib.CustomSpeed < 1 {
		lib.CustomSpeed = 1
	} else if lib.CustomSpeed > 5 {
		lib.CustomSpeed = 5
	}
	if lib.AudioMode == "" {
		lib.AudioMode = protocol.AudioModeCopy
	}
	if lib.AudioCodec == "" {
		lib.AudioCodec = protocol.AudioCodecEAC3
	}
	if lib.MinBitrateKbps < 0 {
		lib.MinBitrateKbps = 0
	}
	if lib.MinFileSizeMB < 0 {
		lib.MinFileSizeMB = 0
	}
	if lib.MinSavingsPercent < 0 {
		lib.MinSavingsPercent = 0
	}
	if lib.KeepLanguages == nil {
		lib.KeepLanguages = []string{"eng", "und"}
	}
	if lib.AllowedNodeIDs == nil {
		lib.AllowedNodeIDs = []string{}
	} else {
		seen := make(map[string]bool, len(lib.AllowedNodeIDs))
		cleaned := make([]string, 0, len(lib.AllowedNodeIDs))
		for _, nid := range lib.AllowedNodeIDs {
			n := strings.TrimSpace(nid)
			if n != "" && !seen[n] {
				seen[n] = true
				cleaned = append(cleaned, n)
			}
		}
		lib.AllowedNodeIDs = cleaned
	}
}

// NormalizeNodePriority clamps node scheduling priority into [1, 100] with 50 as default.
func NormalizeNodePriority(p int) int {
	if p <= 0 {
		return 50
	}
	if p > 100 {
		return 100
	}
	return p
}

// --- Nodes ---

// UpsertNodeRegistration registers or reconnects a worker node.
// Existing user-edited concurrency limits, courtesy rules, and path mappings are preserved,
// while detected hardware flags (NVENC, QSV, CPU), OS/arch, name, and heartbeat are updated.
func (r *Repository) UpsertNodeRegistration(id, name, osName, arch string, detected protocol.Capabilities) (*protocol.Node, error) {
	now := time.Now().UTC()
	existing, err := r.GetNode(id)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}

	if existing == nil {
		caps := detected
		if caps.MaxConcurrentGPU == 0 && caps.MaxConcurrentCPU == 0 {
			if caps.NVENC || caps.QSV || caps.AV1NVENC || caps.AV1QSV {
				caps.MaxConcurrentGPU = 1
				caps.MaxConcurrentCPU = 0
			} else {
				caps.MaxConcurrentGPU = 0
				caps.MaxConcurrentCPU = 1
			}
		}
		rules := protocol.CourtesyRules{
			ScheduleEnabled:     false,
			StartHour:           22,
			EndHour:             7,
			PauseOnProcesses:    []string{},
			PauseWhenFullscreen: false,
		}
		mappings := []protocol.PathMapping{}
		routing := protocol.NodeRoutingRules{
			AllowedLibraryIDs: []int64{},
			DisabledEncoders:  []string{},
			Priority:          50,
		}

		capsJSON, _ := json.Marshal(caps)
		rulesJSON, _ := json.Marshal(rules)
		mapJSON, _ := json.Marshal(mappings)
		routingJSON, _ := json.Marshal(routing)

		_, err = r.db.Exec(`
			INSERT INTO nodes (
				id, name, os, arch, capabilities_json, courtesy_rules_json, path_mappings_json, routing_rules_json,
				status, pause_reason, last_heartbeat, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?, ?)`,
			id, name, osName, arch, string(capsJSON), string(rulesJSON), string(mapJSON), string(routingJSON),
			string(protocol.NodeStatusOnline), now, now, now,
		)
		if err != nil {
			return nil, err
		}
		return r.GetNode(id)
	}

	// Update detected hardware flags without clobbering user concurrency settings.
	caps := existing.Capabilities
	caps.NVENC = detected.NVENC
	caps.QSV = detected.QSV
	caps.CPU = detected.CPU
	caps.AV1NVENC = detected.AV1NVENC
	caps.AV1QSV = detected.AV1QSV
	caps.AV1CPU = detected.AV1CPU
	capsJSON, _ := json.Marshal(caps)

	_, err = r.db.Exec(`
		UPDATE nodes SET
			name = ?, os = ?, arch = ?, capabilities_json = ?,
			status = ?, pause_reason = '', last_heartbeat = ?, updated_at = ?
		WHERE id = ?`,
		name, osName, arch, string(capsJSON),
		string(protocol.NodeStatusOnline), now, now, id,
	)
	if err != nil {
		return nil, err
	}
	return r.GetNode(id)
}

func (r *Repository) UpdateNodeConfig(id string, caps protocol.Capabilities, rules protocol.CourtesyRules, mappings []protocol.PathMapping, routing protocol.NodeRoutingRules) (*protocol.Node, error) {
	existing, err := r.GetNode(id)
	if err != nil {
		return nil, err
	}

	// Preserve detected encoder availability flags; apply concurrency limits from edit.
	mergedCaps := existing.Capabilities
	mergedCaps.MaxConcurrentGPU = max(0, caps.MaxConcurrentGPU)
	mergedCaps.MaxConcurrentCPU = max(0, caps.MaxConcurrentCPU)

	if rules.PauseOnProcesses == nil {
		rules.PauseOnProcesses = []string{}
	}
	if mappings == nil {
		mappings = []protocol.PathMapping{}
	}
	if routing.AllowedLibraryIDs == nil {
		routing.AllowedLibraryIDs = []int64{}
	}
	if routing.DisabledEncoders == nil {
		routing.DisabledEncoders = []string{}
	}
	if routing.MaxResolutionHeight < 0 {
		routing.MaxResolutionHeight = 0
	}
	routing.Priority = NormalizeNodePriority(routing.Priority)
	if routing.MinQueueDepth < 0 {
		routing.MinQueueDepth = 0
	}

	capsJSON, _ := json.Marshal(mergedCaps)
	rulesJSON, _ := json.Marshal(rules)
	mapJSON, _ := json.Marshal(mappings)
	routingJSON, _ := json.Marshal(routing)
	now := time.Now().UTC()

	_, err = r.db.Exec(`
		UPDATE nodes SET
			capabilities_json = ?, courtesy_rules_json = ?, path_mappings_json = ?, routing_rules_json = ?, updated_at = ?
		WHERE id = ?`,
		string(capsJSON), string(rulesJSON), string(mapJSON), string(routingJSON), now, id,
	)
	if err != nil {
		return nil, err
	}
	return r.GetNode(id)
}

func (r *Repository) UpdateNodeHeartbeat(id string, status protocol.NodeStatus, pauseReason string) error {
	if status == "" {
		status = protocol.NodeStatusOnline
	}
	now := time.Now().UTC()
	res, err := r.db.Exec(`
		UPDATE nodes SET status = ?, pause_reason = ?, last_heartbeat = ?, updated_at = ?
		WHERE id = ?`,
		string(status), pauseReason, now, now, id,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// TouchNodeHeartbeat refreshes last_heartbeat without clobbering status/pause_reason.
func (r *Repository) TouchNodeHeartbeat(id string) error {
	now := time.Now().UTC()
	res, err := r.db.Exec(`
		UPDATE nodes SET last_heartbeat = ?, updated_at = ?
		WHERE id = ?`,
		now, now, id,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repository) DeleteNode(id string) error {
	res, err := r.db.Exec(`DELETE FROM nodes WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repository) GetNode(id string) (*protocol.Node, error) {
	row := r.db.QueryRow(`
		SELECT id, name, os, arch, capabilities_json, courtesy_rules_json, path_mappings_json, routing_rules_json,
			status, pause_reason, last_heartbeat, created_at, updated_at
		FROM nodes WHERE id = ?`, id)
	node, err := scanNode(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return node, err
}

func (r *Repository) ListNodes() ([]protocol.Node, error) {
	rows, err := r.db.Query(`
		SELECT id, name, os, arch, capabilities_json, courtesy_rules_json, path_mappings_json, routing_rules_json,
			status, pause_reason, last_heartbeat, created_at, updated_at
		FROM nodes ORDER BY name ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var nodes []protocol.Node
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, *n)
	}
	if nodes == nil {
		nodes = []protocol.Node{}
	}
	return nodes, rows.Err()
}

// --- Jobs ---

type JobFilter struct {
	Status    string
	LibraryID int64
	Search    string
	Limit     int
	Offset    int
}

func (r *Repository) GetJobByLibraryAndPath(libraryID int64, relPath string) (*protocol.Job, error) {
	row := r.db.QueryRow(jobSelectSQL+` WHERE j.library_id = ? AND j.relative_path = ?`, libraryID, relPath)
	job, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return job, err
}

// GetJobByOutputPath checks if a scanned file matches an already-committed output file
// (e.g. an .mkv produced from a previous .mp4 in overwrite/archive mode).
func (r *Repository) GetJobByOutputPath(libraryID int64, outputRelPath string) (*protocol.Job, error) {
	row := r.db.QueryRow(jobSelectSQL+` WHERE j.library_id = ? AND j.output_relative_path = ? AND j.status = 'completed'`, libraryID, outputRelPath)
	job, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return job, err
}

func (r *Repository) UpsertScannedJob(job *protocol.Job) (*protocol.Job, error) {
	now := time.Now().UTC()
	smJSON, err := json.Marshal(job.StreamMap)
	if err != nil {
		return nil, err
	}

	_, err = r.db.Exec(`
		INSERT INTO jobs (
			library_id, relative_path, output_relative_path, source_size_bytes, source_mtime,
			source_codec, source_bitrate_kbps, video_height, duration_sec, stream_map_json,
			status, skip_reason, force_encode, assigned_node_id, output_size_bytes,
			encoder_used, progress_percent, fps, eta_sec, retry_count, error_message,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', 0, '', 0, 0, 0, 0, '', ?, ?)
		ON CONFLICT(library_id, relative_path) DO UPDATE SET
			output_relative_path = excluded.output_relative_path,
			source_size_bytes = excluded.source_size_bytes,
			source_mtime = excluded.source_mtime,
			source_codec = excluded.source_codec,
			source_bitrate_kbps = excluded.source_bitrate_kbps,
			video_height = excluded.video_height,
			duration_sec = excluded.duration_sec,
			stream_map_json = excluded.stream_map_json,
			status = excluded.status,
			skip_reason = excluded.skip_reason,
			assigned_node_id = '',
			output_size_bytes = 0,
			encoder_used = '',
			progress_percent = 0,
			fps = 0,
			eta_sec = 0,
			retry_count = 0,
			error_message = '',
			completed_at = NULL,
			updated_at = excluded.updated_at`,
		job.LibraryID, job.RelativePath, job.OutputRelativePath, job.SourceSizeBytes, job.SourceMtime,
		job.SourceCodec, job.SourceBitrateKbps, job.VideoHeight, job.DurationSec, string(smJSON),
		string(job.Status), job.SkipReason, boolToInt(job.ForceEncode), now, now,
	)
	if err != nil {
		return nil, err
	}
	return r.GetJobByLibraryAndPath(job.LibraryID, job.RelativePath)
}

func (r *Repository) GetJob(id int64) (*protocol.Job, error) {
	row := r.db.QueryRow(jobSelectSQL+` WHERE j.id = ?`, id)
	job, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return job, err
}

func (r *Repository) ListJobs(filter JobFilter) ([]protocol.Job, int, error) {
	where := []string{"1=1"}
	var args []any

	if filter.Status != "" && filter.Status != "all" {
		if filter.Status == "active" {
			where = append(where, `j.status IN ('assigned','transferring','staged','encoding','verifying','uploading')`)
		} else {
			where = append(where, `j.status = ?`)
			args = append(args, filter.Status)
		}
	}
	if filter.LibraryID > 0 {
		where = append(where, `j.library_id = ?`)
		args = append(args, filter.LibraryID)
	}
	if s := strings.TrimSpace(filter.Search); s != "" {
		where = append(where, `(LOWER(j.relative_path) LIKE ? OR LOWER(COALESCE(j.error_message,'')) LIKE ? OR LOWER(COALESCE(j.skip_reason,'')) LIKE ?)`)
		pat := "%" + strings.ToLower(s) + "%"
		args = append(args, pat, pat, pat)
	}

	whereClause := strings.Join(where, " AND ")

	var total int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM jobs j WHERE `+whereClause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	offset := max(0, filter.Offset)

	sortOrder := r.GetQueueSortOrder()
	var pendingOrderExpr string
	switch sortOrder {
	case protocol.QueueOrderLargest:
		pendingOrderExpr = `CASE WHEN j.status = 'pending' THEN -j.source_size_bytes ELSE 0 END ASC, CASE WHEN j.status = 'pending' THEN j.id ELSE 0 END ASC`
	case protocol.QueueOrderSmallest:
		pendingOrderExpr = `CASE WHEN j.status = 'pending' THEN j.source_size_bytes ELSE 0 END ASC, CASE WHEN j.status = 'pending' THEN j.id ELSE 0 END ASC`
	case protocol.QueueOrderNewest:
		pendingOrderExpr = `CASE WHEN j.status = 'pending' THEN j.created_at END DESC, CASE WHEN j.status = 'pending' THEN -j.id ELSE 0 END ASC`
	default:
		pendingOrderExpr = `CASE WHEN j.status = 'pending' THEN j.created_at END ASC, CASE WHEN j.status = 'pending' THEN j.id ELSE 0 END ASC`
	}

	query := jobSelectSQL + ` WHERE ` + whereClause + ` ORDER BY
		CASE j.status
			WHEN 'encoding' THEN 0
			WHEN 'transferring' THEN 0
			WHEN 'staged' THEN 0
			WHEN 'verifying' THEN 0
			WHEN 'uploading' THEN 0
			WHEN 'assigned' THEN 0
			WHEN 'pending' THEN 1
			WHEN 'failed' THEN 2
			WHEN 'completed' THEN 3
			ELSE 4
		END,
		CASE WHEN j.status IN ('assigned','transferring','staged','encoding','verifying','uploading') THEN j.id ELSE 0 END ASC,
		CASE WHEN j.status = 'pending' THEN CASE COALESCE(l.priority,'normal') WHEN 'high' THEN 0 WHEN 'low' THEN 2 ELSE 1 END ELSE 0 END ASC,
		` + pendingOrderExpr + `,
		COALESCE(j.completed_at, j.updated_at) DESC, j.id DESC
		LIMIT ? OFFSET ?`
	queryArgs := append(append([]any{}, args...), limit, offset)

	rows, err := r.db.Query(query, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var jobs []protocol.Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, 0, err
		}
		jobs = append(jobs, *j)
	}
	if jobs == nil {
		jobs = []protocol.Job{}
	}
	return jobs, total, rows.Err()
}

func (r *Repository) ListActiveJobs() ([]protocol.Job, error) {
	rows, err := r.db.Query(jobSelectSQL + ` WHERE j.status IN ('assigned','transferring','staged','encoding','verifying','uploading') ORDER BY j.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var jobs []protocol.Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, *j)
	}
	if jobs == nil {
		jobs = []protocol.Job{}
	}
	return jobs, rows.Err()
}

const scratchSafetyBufferBytes int64 = 2 << 30 // 2 GiB

// RequiredScratchBytes computes the minimum free scratch bytes needed for a job:
// 2.2x source size + 2 GB buffer (or 1.2x + 2 GB when a path mapping matches the library source).
func RequiredScratchBytes(sourceSizeBytes int64, libSourcePath string, mappings []protocol.PathMapping) int64 {
	if sourceSizeBytes <= 0 {
		return 0
	}
	mult := 2.2
	if hasPathMappingForSource(libSourcePath, mappings) {
		mult = 1.2
	}
	return int64(float64(sourceSizeBytes)*mult) + scratchSafetyBufferBytes
}

func hasPathMappingForSource(libSourcePath string, mappings []protocol.PathMapping) bool {
	if libSourcePath == "" || len(mappings) == 0 {
		return false
	}
	normSrc := strings.TrimRight(strings.ReplaceAll(libSourcePath, "\\", "/"), "/")
	for _, m := range mappings {
		prefix := strings.TrimRight(strings.ReplaceAll(m.ControllerPrefix, "\\", "/"), "/")
		if prefix == "" || m.NodePrefix == "" {
			continue
		}
		if strings.EqualFold(normSrc, prefix) || (len(normSrc) > len(prefix) && strings.EqualFold(normSrc[:len(prefix)], prefix) && normSrc[len(prefix)] == '/') {
			return true
		}
	}
	return false
}

func matchEncoderForTargetCodec(target protocol.TargetCodec, offered []string, disabled []string) string {
	disabledSet := make(map[string]bool, len(disabled))
	for _, enc := range disabled {
		e := strings.ToLower(strings.TrimSpace(enc))
		if e != "" {
			disabledSet[e] = true
		}
	}

	isAV1 := strings.EqualFold(string(target), string(protocol.TargetCodecAV1))
	for _, raw := range offered {
		enc := strings.ToLower(strings.TrimSpace(raw))
		if enc == "" || disabledSet[enc] {
			continue
		}
		if isAV1 {
			switch enc {
			case "av1_nvenc", "av1_qsv", "libsvtav1":
				return enc
			}
		} else {
			switch enc {
			case "hevc_nvenc", "hevc_qsv", "libx265":
				return enc
			}
		}
	}
	return ""
}

// PeerCandidate describes another connected idle node considered during claim prioritization.
type PeerCandidate struct {
	NodeID       string
	Priority     int
	MinQueue     int
	FreeGPUSlots int
	FreeCPUSlots int
	GPUEncoders  []string
	CPUEncoders  []string
	FreeBytes    int64
	TotalBytes   int64
	PathMappings []protocol.PathMapping
	Routing      protocol.NodeRoutingRules
}

// ClaimOptions holds requester and cluster peer metadata for smart priority-aware job claiming.
type ClaimOptions struct {
	NodeID          string
	OfferedEncoders []string
	FreeBytes       int64
	TotalBytes      int64
	PathMappings    []protocol.PathMapping
	Routing         protocol.NodeRoutingRules
	IsPrefetch      bool
	Peers           []PeerCandidate
}

type pendingCandidate struct {
	jobID        int64
	libID        int64
	srcSize      int64
	srcPath      string
	targetCodec  protocol.TargetCodec
	videoHeight  int
	sm           protocol.StreamMap
	allowedNodes map[string]bool
}

func matchCandidateForNode(
	c pendingCandidate,
	nodeID string,
	offeredEncoders []string,
	freeBytes, totalBytes int64,
	mappings []protocol.PathMapping,
	routing protocol.NodeRoutingRules,
) string {
	if len(c.allowedNodes) > 0 && !c.allowedNodes[nodeID] {
		return ""
	}
	if len(routing.AllowedLibraryIDs) > 0 {
		ok := false
		for _, id := range routing.AllowedLibraryIDs {
			if id == c.libID {
				ok = true
				break
			}
		}
		if !ok {
			return ""
		}
	}
	if routing.MaxResolutionHeight > 0 && c.videoHeight > routing.MaxResolutionHeight+16 {
		return ""
	}
	var matched string
	if c.sm.VideoCopy {
		if len(offeredEncoders) > 0 {
			matched = "copy"
		}
	} else {
		matched = matchEncoderForTargetCodec(c.targetCodec, offeredEncoders, routing.DisabledEncoders)
	}
	if matched == "" {
		return ""
	}
	if totalBytes > 0 {
		req := RequiredScratchBytes(c.srcSize, c.srcPath, mappings)
		if freeBytes < req {
			return ""
		}
	}
	return matched
}

// ClaimNextPendingJob atomically claims the next eligible pending job in an enabled library
// respecting library priority, global queue sort order, node routing rules, target codec support,
// and scratch free-space limits.
func (r *Repository) ClaimNextPendingJob(
	nodeID string,
	offeredEncoders []string,
	freeBytes, totalBytes int64,
	mappings []protocol.PathMapping,
	routing protocol.NodeRoutingRules,
) (*protocol.Job, *protocol.Library, string, error) {
	job, lib, enc, _, err := r.ClaimNextPendingJobWithOptions(ClaimOptions{
		NodeID:          nodeID,
		OfferedEncoders: offeredEncoders,
		FreeBytes:       freeBytes,
		TotalBytes:      totalBytes,
		PathMappings:    mappings,
		Routing:         routing,
	})
	return job, lib, enc, err
}

// ClaimNextPendingJobWithOptions atomically claims the next eligible pending job while yielding
// jobs to higher-priority idle peers (or any idle eligible peer when IsPrefetch is true).
func (r *Repository) ClaimNextPendingJobWithOptions(opts ClaimOptions) (*protocol.Job, *protocol.Library, string, []string, error) {
	if len(opts.OfferedEncoders) == 0 {
		return nil, nil, "", nil, ErrNoPendingJob
	}

	var orderClause string
	switch r.GetQueueSortOrder() {
	case protocol.QueueOrderLargest:
		orderClause = "j.source_size_bytes DESC, j.id ASC"
	case protocol.QueueOrderSmallest:
		orderClause = "j.source_size_bytes ASC, j.id ASC"
	case protocol.QueueOrderNewest:
		orderClause = "j.created_at DESC, j.id DESC"
	default:
		orderClause = "j.created_at ASC, j.id ASC"
	}

	tx, err := r.db.Begin()
	if err != nil {
		return nil, nil, "", nil, err
	}
	defer tx.Rollback()

	rows, err := tx.Query(`
		SELECT j.id, j.library_id, j.source_size_bytes, l.source_path, l.target_codec, COALESCE(l.allowed_node_ids, '[]'), j.video_height, j.stream_map_json
		FROM jobs j
		JOIN libraries l ON l.id = j.library_id
		WHERE j.status = 'pending' AND l.enabled = 1
		ORDER BY CASE COALESCE(l.priority,'normal') WHEN 'high' THEN 0 WHEN 'low' THEN 2 ELSE 1 END ASC, ` + orderClause)
	if err != nil {
		return nil, nil, "", nil, err
	}

	var candidates []pendingCandidate
	for rows.Next() {
		var cid, libID, srcSize int64
		var srcPath, targetCodec, allowedNodesJSON, smJSON string
		var videoHeight int
		if err := rows.Scan(&cid, &libID, &srcSize, &srcPath, &targetCodec, &allowedNodesJSON, &videoHeight, &smJSON); err != nil {
			rows.Close()
			return nil, nil, "", nil, err
		}
		var allowedList []string
		_ = json.Unmarshal([]byte(allowedNodesJSON), &allowedList)
		var allowedSet map[string]bool
		if len(allowedList) > 0 {
			allowedSet = make(map[string]bool, len(allowedList))
			for _, nid := range allowedList {
				nid = strings.TrimSpace(nid)
				if nid != "" {
					allowedSet[nid] = true
				}
			}
		}
		var sm protocol.StreamMap
		_ = json.Unmarshal([]byte(smJSON), &sm)
		candidates = append(candidates, pendingCandidate{
			jobID:        cid,
			libID:        libID,
			srcSize:      srcSize,
			srcPath:      srcPath,
			targetCodec:  protocol.TargetCodec(targetCodec),
			videoHeight:  videoHeight,
			sm:           sm,
			allowedNodes: allowedSet,
		})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, "", nil, err
	}
	rows.Close()

	if len(candidates) == 0 {
		return nil, nil, "", nil, ErrNoPendingJob
	}

	// Enforce requester's minimum queue depth threshold across its own eligible jobs.
	if opts.Routing.MinQueueDepth > 0 {
		eligibleCount := 0
		for _, c := range candidates {
			if matchCandidateForNode(c, opts.NodeID, opts.OfferedEncoders, opts.FreeBytes, opts.TotalBytes, opts.PathMappings, opts.Routing) != "" {
				eligibleCount++
			}
		}
		if eligibleCount < opts.Routing.MinQueueDepth {
			return nil, nil, "", nil, ErrNoPendingJob
		}
	}

	// Build active peer slot trackers sorted by priority descending.
	type activePeer struct {
		peer   PeerCandidate
		prio   int
		remGPU int
		remCPU int
	}
	reqPrio := NormalizeNodePriority(opts.Routing.Priority)
	var activePeers []activePeer
	for _, p := range opts.Peers {
		if p.NodeID == "" || p.NodeID == opts.NodeID {
			continue
		}
		if p.FreeGPUSlots <= 0 && p.FreeCPUSlots <= 0 {
			continue
		}
		pPrio := NormalizeNodePriority(p.Priority)
		if !opts.IsPrefetch && pPrio <= reqPrio {
			continue
		}
		if p.MinQueue > 0 {
			var peerEncs []string
			if p.FreeGPUSlots > 0 {
				peerEncs = append(peerEncs, p.GPUEncoders...)
			}
			if p.FreeCPUSlots > 0 {
				peerEncs = append(peerEncs, p.CPUEncoders...)
			}
			cnt := 0
			for _, c := range candidates {
				if matchCandidateForNode(c, p.NodeID, peerEncs, p.FreeBytes, p.TotalBytes, p.PathMappings, p.Routing) != "" {
					cnt++
				}
			}
			if cnt < p.MinQueue {
				continue
			}
		}
		activePeers = append(activePeers, activePeer{
			peer:   p,
			prio:   pPrio,
			remGPU: p.FreeGPUSlots,
			remCPU: p.FreeCPUSlots,
		})
	}
	sort.Slice(activePeers, func(i, j int) bool {
		if activePeers[i].prio != activePeers[j].prio {
			return activePeers[i].prio > activePeers[j].prio
		}
		return activePeers[i].peer.NodeID < activePeers[j].peer.NodeID
	})

	wakeSet := make(map[string]bool)
	var wakeNodeIDs []string
	var jobID int64
	var selectedEncoder string

	for _, c := range candidates {
		matched := matchCandidateForNode(c, opts.NodeID, opts.OfferedEncoders, opts.FreeBytes, opts.TotalBytes, opts.PathMappings, opts.Routing)
		if matched == "" {
			continue
		}
		yielded := false
		for idx := range activePeers {
			ap := &activePeers[idx]
			if ap.remGPU > 0 && len(ap.peer.GPUEncoders) > 0 {
				if matchCandidateForNode(c, ap.peer.NodeID, ap.peer.GPUEncoders, ap.peer.FreeBytes, ap.peer.TotalBytes, ap.peer.PathMappings, ap.peer.Routing) != "" {
					ap.remGPU--
					if !wakeSet[ap.peer.NodeID] {
						wakeSet[ap.peer.NodeID] = true
						wakeNodeIDs = append(wakeNodeIDs, ap.peer.NodeID)
					}
					yielded = true
					break
				}
			}
			if ap.remCPU > 0 && len(ap.peer.CPUEncoders) > 0 {
				if matchCandidateForNode(c, ap.peer.NodeID, ap.peer.CPUEncoders, ap.peer.FreeBytes, ap.peer.TotalBytes, ap.peer.PathMappings, ap.peer.Routing) != "" {
					ap.remCPU--
					if !wakeSet[ap.peer.NodeID] {
						wakeSet[ap.peer.NodeID] = true
						wakeNodeIDs = append(wakeNodeIDs, ap.peer.NodeID)
					}
					yielded = true
					break
				}
			}
		}
		if yielded {
			continue
		}
		jobID = c.jobID
		selectedEncoder = matched
		break
	}

	if jobID == 0 || selectedEncoder == "" {
		return nil, nil, "", wakeNodeIDs, ErrNoPendingJob
	}

	now := time.Now().UTC()
	res, err := tx.Exec(`
		UPDATE jobs
		SET status = 'assigned', assigned_node_id = ?, encoder_used = ?,
			progress_percent = 0, fps = 0, eta_sec = 0, error_message = '', updated_at = ?
		WHERE id = ? AND status = 'pending'`,
		opts.NodeID, selectedEncoder, now, jobID,
	)
	if err != nil {
		return nil, nil, "", wakeNodeIDs, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, nil, "", wakeNodeIDs, ErrNoPendingJob
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, "", wakeNodeIDs, err
	}

	job, err := r.GetJob(jobID)
	if err != nil {
		return nil, nil, "", wakeNodeIDs, err
	}
	lib, err := r.GetLibrary(job.LibraryID)
	if err != nil {
		return nil, nil, "", wakeNodeIDs, err
	}
	return job, lib, selectedEncoder, wakeNodeIDs, nil
}

func (r *Repository) UpdateJobProgress(jobID int64, nodeID string, status protocol.JobStatus, pct, fps float64, etaSec int, encoder string) (*protocol.Job, error) {
	now := time.Now().UTC()
	if status == "" {
		status = protocol.JobStatusEncoding
	}
	_, err := r.db.Exec(`
		UPDATE jobs
		SET status = ?, progress_percent = ?, fps = ?, eta_sec = ?,
			encoder_used = CASE WHEN ? != '' THEN ? ELSE encoder_used END,
			updated_at = ?
		WHERE id = ? AND assigned_node_id = ? AND status IN ('assigned','transferring','staged','encoding','verifying','uploading')`,
		string(status), pct, fps, etaSec, encoder, encoder, now, jobID, nodeID,
	)
	if err != nil {
		return nil, err
	}
	return r.GetJob(jobID)
}

func (r *Repository) CompleteJob(jobID int64, outputSizeBytes int64, outputRelPath string, outputMtime int64, encoder string) (*protocol.Job, error) {
	now := time.Now().UTC()
	_, err := r.db.Exec(`
		UPDATE jobs
		SET status = 'completed', output_size_bytes = ?, output_relative_path = ?,
			output_mtime = ?, encoder_used = CASE WHEN ? != '' THEN ? ELSE encoder_used END,
			progress_percent = 100, eta_sec = 0, error_message = '',
			completed_at = ?, updated_at = ?
		WHERE id = ?`,
		outputSizeBytes, outputRelPath, outputMtime, encoder, encoder, now, now, jobID,
	)
	if err != nil {
		return nil, err
	}
	return r.GetJob(jobID)
}

// ReleaseJob returns an unstarted staged/downloading/assigned job back to pending without counting a retry.
func (r *Repository) ReleaseJob(jobID int64, nodeID string) (*protocol.Job, error) {
	now := time.Now().UTC()
	_, err := r.db.Exec(`
		UPDATE jobs
		SET status = 'pending', assigned_node_id = '', encoder_used = '',
			progress_percent = 0, fps = 0, eta_sec = 0, updated_at = ?
		WHERE id = ? AND status IN ('assigned','transferring','staged')
		  AND (? = '' OR assigned_node_id = ?)`,
		now, jobID, nodeID, nodeID,
	)
	if err != nil {
		return nil, err
	}
	return r.GetJob(jobID)
}

func (r *Repository) SkipJob(jobID int64, reason string) (*protocol.Job, error) {
	now := time.Now().UTC()
	_, err := r.db.Exec(`
		UPDATE jobs
		SET status = 'skipped', skip_reason = ?, assigned_node_id = '',
			progress_percent = 0, fps = 0, eta_sec = 0, updated_at = ?
		WHERE id = ?`,
		reason, now, jobID,
	)
	if err != nil {
		return nil, err
	}
	return r.GetJob(jobID)
}

func (r *Repository) FailJob(jobID int64, errMsg string) (*protocol.Job, error) {
	now := time.Now().UTC()
	_, err := r.db.Exec(`
		UPDATE jobs
		SET status = 'failed', error_message = ?, assigned_node_id = '',
			progress_percent = 0, fps = 0, eta_sec = 0, updated_at = ?
		WHERE id = ?`,
		errMsg, now, jobID,
	)
	if err != nil {
		return nil, err
	}
	return r.GetJob(jobID)
}

func (r *Repository) RetryJob(jobID int64) (*protocol.Job, error) {
	now := time.Now().UTC()
	res, err := r.db.Exec(`
		UPDATE jobs
		SET status = 'pending', skip_reason = '', error_message = '',
			assigned_node_id = '', progress_percent = 0, fps = 0, eta_sec = 0,
			retry_count = 0, updated_at = ?
		WHERE id = ?`,
		now, jobID,
	)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}
	return r.GetJob(jobID)
}

func (r *Repository) OverrideSkipJob(jobID int64) (*protocol.Job, error) {
	now := time.Now().UTC()
	res, err := r.db.Exec(`
		UPDATE jobs
		SET status = 'pending', skip_reason = '', error_message = '',
			force_encode = 1, assigned_node_id = '', progress_percent = 0, fps = 0, eta_sec = 0,
			retry_count = 0, updated_at = ?
		WHERE id = ?`,
		now, jobID,
	)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}
	return r.GetJob(jobID)
}

// SkipPendingJobsBelowMinSize marks existing pending (non-forced) jobs in libraryID
// smaller than minBytes as skipped so raising min_file_size_mb takes effect immediately.
func (r *Repository) SkipPendingJobsBelowMinSize(libraryID int64, minBytes int64) ([]int64, error) {
	if minBytes <= 0 {
		return nil, nil
	}
	tx, err := r.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	rows, err := tx.Query(`
		SELECT id FROM jobs
		WHERE library_id = ? AND status = 'pending' AND force_encode = 0 AND source_size_bytes < ?`,
		libraryID, minBytes,
	)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	if len(ids) == 0 {
		return nil, nil
	}

	now := time.Now().UTC()
	if _, err := tx.Exec(`
		UPDATE jobs
		SET status = 'skipped', skip_reason = 'Below minimum file size threshold',
			assigned_node_id = '', progress_percent = 0, fps = 0, eta_sec = 0, updated_at = ?
		WHERE library_id = ? AND status = 'pending' AND force_encode = 0 AND source_size_bytes < ?`,
		now, libraryID, minBytes,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ids, nil
}

func (r *Repository) DeleteJob(jobID int64) error {
	res, err := r.db.Exec(`DELETE FROM jobs WHERE id = ?`, jobID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// RequeueStaleJobs marks nodes whose heartbeat is older than timeout as offline,
// and requeues their active jobs back to pending (up to maxRetries before failing).
func (r *Repository) RequeueStaleJobs(timeout time.Duration, maxRetries int) ([]string, []int64, error) {
	cutoff := time.Now().UTC().Add(-timeout)
	now := time.Now().UTC()

	rows, err := r.db.Query(`SELECT id FROM nodes WHERE status != 'offline' AND last_heartbeat < ?`, cutoff)
	if err != nil {
		return nil, nil, err
	}
	var staleNodes []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, nil, err
		}
		staleNodes = append(staleNodes, id)
	}
	rows.Close()

	if len(staleNodes) == 0 {
		return nil, nil, nil
	}

	var affectedJobs []int64
	for _, nodeID := range staleNodes {
		if _, err := r.db.Exec(`UPDATE nodes SET status = 'offline', pause_reason = '', updated_at = ? WHERE id = ?`, now, nodeID); err != nil {
			return staleNodes, affectedJobs, err
		}

		jRows, err := r.db.Query(`
			SELECT id, retry_count FROM jobs
			WHERE assigned_node_id = ? AND status IN ('assigned','transferring','staged','encoding','verifying','uploading')`,
			nodeID,
		)
		if err != nil {
			return staleNodes, affectedJobs, err
		}
		type jobRetry struct {
			id      int64
			retries int
		}
		var list []jobRetry
		for jRows.Next() {
			var jr jobRetry
			if err := jRows.Scan(&jr.id, &jr.retries); err != nil {
				jRows.Close()
				return staleNodes, affectedJobs, err
			}
			list = append(list, jr)
		}
		jRows.Close()

		for _, jr := range list {
			affectedJobs = append(affectedJobs, jr.id)
			if jr.retries+1 < maxRetries {
				_, _ = r.db.Exec(`
					UPDATE jobs
					SET status = 'pending', assigned_node_id = '', progress_percent = 0, fps = 0, eta_sec = 0,
						retry_count = retry_count + 1, error_message = 'Node disconnected; requeued', updated_at = ?
					WHERE id = ?`, now, jr.id)
			} else {
				_, _ = r.db.Exec(`
					UPDATE jobs
					SET status = 'failed', assigned_node_id = '', progress_percent = 0, fps = 0, eta_sec = 0,
						retry_count = retry_count + 1, error_message = 'Node disconnected repeatedly (max retries exceeded)', updated_at = ?
					WHERE id = ?`, now, jr.id)
			}
		}
	}

	return staleNodes, affectedJobs, nil
}

func (r *Repository) GetDashboardStats() (*protocol.DashboardStats, error) {
	var stats protocol.DashboardStats

	err := r.db.QueryRow(`
		SELECT
			COALESCE(SUM(CASE WHEN status = 'completed' THEN source_size_bytes ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'completed' THEN output_size_bytes ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'pending' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status IN ('assigned','transferring','staged','encoding','verifying','uploading') THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'completed' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'skipped' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END), 0),
			COUNT(*),
			COALESCE(SUM(CASE WHEN status = 'encoding' THEN fps ELSE 0 END), 0)
		FROM jobs`).Scan(
		&stats.TotalSourceBytesCompleted,
		&stats.TotalOutputBytesCompleted,
		&stats.PendingCount,
		&stats.ActiveCount,
		&stats.CompletedCount,
		&stats.SkippedCount,
		&stats.FailedCount,
		&stats.TotalJobs,
		&stats.AggregateFPS,
	)
	if err != nil {
		return nil, err
	}

	if stats.TotalSourceBytesCompleted > 0 {
		stats.TotalSavedBytes = stats.TotalSourceBytesCompleted - stats.TotalOutputBytesCompleted
		stats.OverallSavingsPercent = (float64(stats.TotalSavedBytes) / float64(stats.TotalSourceBytesCompleted)) * 100.0
	}

	err = r.db.QueryRow(`
		SELECT
			COALESCE(SUM(CASE WHEN status = 'online' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'paused_courtesy' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'offline' THEN 1 ELSE 0 END), 0)
		FROM nodes`).Scan(&stats.OnlineNodes, &stats.PausedNodes, &stats.OfflineNodes)
	if err != nil {
		return nil, err
	}

	return &stats, nil
}

// --- Helpers & Scanners ---

const jobSelectSQL = `
	SELECT
		j.id, j.library_id, COALESCE(l.name, ''), j.relative_path, j.output_relative_path,
		j.source_size_bytes, j.source_mtime, j.output_mtime, j.source_codec, j.source_bitrate_kbps,
		j.video_height, j.duration_sec, j.stream_map_json, j.status, j.skip_reason, j.force_encode,
		j.assigned_node_id, COALESCE(n.name, ''), j.output_size_bytes, j.encoder_used,
		j.progress_percent, j.fps, j.eta_sec, j.retry_count, j.error_message,
		j.created_at, j.updated_at, j.completed_at
	FROM jobs j
	LEFT JOIN libraries l ON l.id = j.library_id
	LEFT JOIN nodes n ON n.id = j.assigned_node_id`

type scanner interface {
	Scan(dest ...any) error
}

func scanLibrary(s scanner) (*protocol.Library, error) {
	var lib protocol.Library
	var mode, targetCodec, priority, tier, langsJSON, audioMode, audioCodec, allowedNodesJSON string
	var cropBlackBars, skipHEVC, keepDef, keepForced, audioDownmix, cleanupExisting, enabled int
	err := s.Scan(
		&lib.ID, &lib.Name, &lib.SourcePath, &mode, &lib.DestinationPath, &lib.ArchivePath,
		&targetCodec, &priority, &lib.MaxOutputHeight, &cropBlackBars,
		&skipHEVC, &lib.MinBitrateKbps, &lib.MinFileSizeMB, &lib.MinSavingsPercent,
		&tier, &lib.CustomQuality, &lib.CustomSpeed,
		&langsJSON, &keepDef, &keepForced,
		&audioMode, &audioCodec, &audioDownmix, &cleanupExisting,
		&lib.ExtraFFmpegArgs, &allowedNodesJSON, &enabled, &lib.CreatedAt, &lib.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	lib.OutputMode = protocol.OutputMode(mode)
	lib.TargetCodec = protocol.TargetCodec(targetCodec)
	lib.Priority = protocol.LibraryPriority(priority)
	lib.QualityTier = protocol.QualityTier(tier)
	lib.CropBlackBars = cropBlackBars != 0
	lib.SkipIfAlreadyHEVC = skipHEVC != 0
	lib.KeepDefaultAudio = keepDef != 0
	lib.KeepForcedSubs = keepForced != 0
	lib.AudioMode = protocol.AudioMode(audioMode)
	lib.AudioCodec = protocol.AudioCodec(audioCodec)
	lib.AudioDownmixStereo = audioDownmix != 0
	lib.CleanupExistingCodec = cleanupExisting != 0
	lib.Enabled = enabled != 0
	if err := json.Unmarshal([]byte(langsJSON), &lib.KeepLanguages); err != nil {
		lib.KeepLanguages = []string{"eng", "und"}
	}
	if err := json.Unmarshal([]byte(allowedNodesJSON), &lib.AllowedNodeIDs); err != nil {
		lib.AllowedNodeIDs = []string{}
	}
	normalizeLibraryDefaults(&lib)
	return &lib, nil
}

func scanNode(s scanner) (*protocol.Node, error) {
	var node protocol.Node
	var capsJSON, rulesJSON, mapJSON, routingJSON, status string
	err := s.Scan(
		&node.ID, &node.Name, &node.OS, &node.Arch,
		&capsJSON, &rulesJSON, &mapJSON, &routingJSON, &status, &node.PauseReason,
		&node.LastHeartbeat, &node.CreatedAt, &node.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	node.Status = protocol.NodeStatus(status)
	_ = json.Unmarshal([]byte(capsJSON), &node.Capabilities)
	_ = json.Unmarshal([]byte(rulesJSON), &node.CourtesyRules)
	_ = json.Unmarshal([]byte(mapJSON), &node.PathMappings)
	_ = json.Unmarshal([]byte(routingJSON), &node.RoutingRules)
	if node.CourtesyRules.PauseOnProcesses == nil {
		node.CourtesyRules.PauseOnProcesses = []string{}
	}
	if node.PathMappings == nil {
		node.PathMappings = []protocol.PathMapping{}
	}
	if node.RoutingRules.AllowedLibraryIDs == nil {
		node.RoutingRules.AllowedLibraryIDs = []int64{}
	}
	if node.RoutingRules.DisabledEncoders == nil {
		node.RoutingRules.DisabledEncoders = []string{}
	}
	node.RoutingRules.Priority = NormalizeNodePriority(node.RoutingRules.Priority)
	if node.RoutingRules.MinQueueDepth < 0 {
		node.RoutingRules.MinQueueDepth = 0
	}
	return &node, nil
}

func scanJob(s scanner) (*protocol.Job, error) {
	var job protocol.Job
	var smJSON, status string
	var forceEnc int
	var completedAt sql.NullTime
	err := s.Scan(
		&job.ID, &job.LibraryID, &job.LibraryName, &job.RelativePath, &job.OutputRelativePath,
		&job.SourceSizeBytes, &job.SourceMtime, &job.OutputMtime, &job.SourceCodec, &job.SourceBitrateKbps,
		&job.VideoHeight, &job.DurationSec, &smJSON, &status, &job.SkipReason, &forceEnc,
		&job.AssignedNodeID, &job.AssignedNodeName, &job.OutputSizeBytes, &job.EncoderUsed,
		&job.ProgressPercent, &job.FPS, &job.ETASec, &job.RetryCount, &job.ErrorMessage,
		&job.CreatedAt, &job.UpdatedAt, &completedAt,
	)
	if err != nil {
		return nil, err
	}
	job.Status = protocol.JobStatus(status)
	job.ForceEncode = forceEnc != 0
	_ = json.Unmarshal([]byte(smJSON), &job.StreamMap)
	if completedAt.Valid {
		t := completedAt.Time
		job.CompletedAt = &t
	}
	return &job, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
