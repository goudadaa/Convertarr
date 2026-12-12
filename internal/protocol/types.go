package protocol

import "time"

// OutputMode defines how the controller commits finished transcodes.
type OutputMode string

const (
	OutputModeOverwrite OutputMode = "overwrite"
	OutputModeMirror    OutputMode = "mirror"
	OutputModeArchive   OutputMode = "archive"
)

// QualityTier defines encoder quality presets.
type QualityTier string

const (
	QualityHighFidelity QualityTier = "high_fidelity"
	QualityBalanced     QualityTier = "balanced"
	QualityCompact      QualityTier = "compact"
	QualityCustom       QualityTier = "custom"
)

// AudioMode defines how audio streams are processed during transcoding or cleanup.
type AudioMode string

const (
	AudioModeCopy         AudioMode = "copy"
	AudioModeLosslessOnly AudioMode = "lossless_only"
	AudioModeConvertAll   AudioMode = "convert_all"
)

// AudioCodec defines the target codec when audio streams are transcoded.
type AudioCodec string

const (
	AudioCodecEAC3 AudioCodec = "eac3"
	AudioCodecAAC  AudioCodec = "aac"
	AudioCodecOpus AudioCodec = "opus"
)

// TargetCodec defines the target output video codec for a library.
type TargetCodec string

const (
	TargetCodecHEVC TargetCodec = "hevc"
	TargetCodecAV1  TargetCodec = "av1"
)

// LibraryPriority controls claim ordering precedence between libraries.
type LibraryPriority string

const (
	PriorityHigh   LibraryPriority = "high"
	PriorityNormal LibraryPriority = "normal"
	PriorityLow    LibraryPriority = "low"
)

// QueueSortOrder controls claim and queue display order within a priority tier.
type QueueSortOrder string

const (
	QueueOrderFIFO     QueueSortOrder = "fifo"
	QueueOrderLargest  QueueSortOrder = "largest"
	QueueOrderSmallest QueueSortOrder = "smallest"
	QueueOrderNewest   QueueSortOrder = "newest"
)

// JobStatus represents the lifecycle state of a transcode job.
type JobStatus string

const (
	JobStatusPending      JobStatus = "pending"
	JobStatusAssigned     JobStatus = "assigned"
	JobStatusTransferring JobStatus = "transferring"
	JobStatusStaged       JobStatus = "staged"
	JobStatusEncoding     JobStatus = "encoding"
	JobStatusVerifying    JobStatus = "verifying"
	JobStatusUploading    JobStatus = "uploading"
	JobStatusCompleted    JobStatus = "completed"
	JobStatusSkipped      JobStatus = "skipped"
	JobStatusFailed       JobStatus = "failed"
)

// NodeStatus represents the connection and courtesy state of a worker node.
type NodeStatus string

const (
	NodeStatusOnline        NodeStatus = "online"
	NodeStatusPausedCourtesy NodeStatus = "paused_courtesy"
	NodeStatusOffline       NodeStatus = "offline"
)

// Capabilities describes detected encoders and configured concurrency limits.
type Capabilities struct {
	NVENC            bool `json:"nvenc"`
	QSV              bool `json:"qsv"`
	CPU              bool `json:"cpu"`
	AV1NVENC         bool `json:"av1_nvenc,omitempty"`
	AV1QSV           bool `json:"av1_qsv,omitempty"`
	AV1CPU           bool `json:"av1_cpu,omitempty"`
	MaxConcurrentGPU int  `json:"max_concurrent_gpu"`
	MaxConcurrentCPU int  `json:"max_concurrent_cpu"`
}

// NodeRoutingRules restricts which libraries, resolutions, and encoders a worker node accepts.
type NodeRoutingRules struct {
	AllowedLibraryIDs   []int64  `json:"allowed_library_ids"`
	MaxResolutionHeight int      `json:"max_resolution_height"` // 0 = unlimited, 1080, 2160
	DisabledEncoders    []string `json:"disabled_encoders"`
	DisablePrefetch     bool     `json:"disable_prefetch,omitempty"`
	Priority            int      `json:"priority,omitempty"`        // 1-100, default 50 (higher = preferred)
	MinQueueDepth       int      `json:"min_queue_depth,omitempty"` // 0 = any pending job, >0 = overflow threshold
}

// CourtesyRules governs automatic encoding pauses on desktop nodes.
type CourtesyRules struct {
	ScheduleEnabled     bool     `json:"schedule_enabled"`
	StartHour           int      `json:"start_hour"`
	EndHour             int      `json:"end_hour"`
	PauseOnProcesses    []string `json:"pause_on_processes"`
	PauseWhenFullscreen bool     `json:"pause_when_fullscreen"`
}

// PathMapping maps a controller library path prefix to a node-local mount prefix.
type PathMapping struct {
	ControllerPrefix string `json:"controller_prefix"`
	NodePrefix       string `json:"node_prefix"`
}

// AudioStream describes a retained audio stream and its source format.
type AudioStream struct {
	Index    int    `json:"index"`
	Codec    string `json:"codec"`
	Channels int    `json:"channels"`
	Language string `json:"language"`
	Default  bool   `json:"default"`
}

// SubtitleStream describes a retained subtitle stream and its codec.
type SubtitleStream struct {
	Index    int    `json:"index"`
	Codec    string `json:"codec"`
	Language string `json:"language"`
	Forced   bool   `json:"forced"`
}

// StreamMap holds the selected streams and source color metadata for FFmpeg.
type StreamMap struct {
	VideoIndex        int              `json:"video_index"`
	VideoCodec        string           `json:"video_codec"`
	VideoWidth        int              `json:"video_width,omitempty"`
	VideoHeight       int              `json:"video_height,omitempty"`
	PixFmt            string           `json:"pix_fmt"`
	Is10Bit           bool             `json:"is_10bit"`
	ColorPrimaries    string           `json:"color_primaries,omitempty"`
	ColorTRC          string           `json:"color_trc,omitempty"`
	ColorSpace        string           `json:"color_space,omitempty"`
	ColorRange        string           `json:"color_range,omitempty"`
	AudioIndices      []int            `json:"audio_indices"`
	AudioStreams      []AudioStream    `json:"audio_streams,omitempty"`
	Subtitles         []SubtitleStream `json:"subtitles"`
	VideoCopy         bool             `json:"video_copy,omitempty"`
	DroppedAudioCount int              `json:"dropped_audio_count,omitempty"`
	DroppedSubCount   int              `json:"dropped_sub_count,omitempty"`
}

// Library represents a watched media directory and its transcode policy.
type Library struct {
	ID                   int64           `json:"id"`
	Name                 string          `json:"name"`
	SourcePath           string          `json:"source_path"`
	OutputMode           OutputMode      `json:"output_mode"`
	DestinationPath      string          `json:"destination_path"`
	ArchivePath          string          `json:"archive_path"`
	TargetCodec          TargetCodec     `json:"target_codec"`
	Priority             LibraryPriority `json:"priority"`
	MaxOutputHeight      int             `json:"max_output_height"`
	CropBlackBars        bool            `json:"crop_black_bars"`
	SkipIfAlreadyHEVC    bool            `json:"skip_if_already_hevc"`
	MinBitrateKbps       int             `json:"min_bitrate_kbps"`
	MinFileSizeMB        int             `json:"min_file_size_mb"`
	MinSavingsPercent    float64         `json:"min_savings_percent"`
	QualityTier          QualityTier     `json:"quality_tier"`
	CustomQuality        int             `json:"custom_quality"`
	CustomSpeed          int             `json:"custom_speed"`
	KeepLanguages        []string        `json:"keep_languages"`
	KeepDefaultAudio     bool            `json:"keep_default_audio"`
	KeepForcedSubs       bool            `json:"keep_forced_subs"`
	AudioMode            AudioMode       `json:"audio_mode"`
	AudioCodec           AudioCodec      `json:"audio_codec"`
	AudioDownmixStereo   bool            `json:"audio_downmix_stereo"`
	CleanupExistingCodec bool            `json:"cleanup_existing_codec"`
	ExtraFFmpegArgs      string          `json:"extra_ffmpeg_args"`
	AllowedNodeIDs       []string        `json:"allowed_node_ids"`
	Enabled              bool            `json:"enabled"`
	CreatedAt            time.Time       `json:"created_at"`
	UpdatedAt            time.Time       `json:"updated_at"`
}

// Job represents a single media file transcode record.
type Job struct {
	ID                 int64     `json:"id"`
	LibraryID          int64     `json:"library_id"`
	LibraryName        string    `json:"library_name,omitempty"`
	RelativePath       string    `json:"relative_path"`
	OutputRelativePath string    `json:"output_relative_path"`
	SourceSizeBytes    int64     `json:"source_size_bytes"`
	SourceMtime        int64     `json:"source_mtime"`
	OutputMtime        int64     `json:"output_mtime"`
	SourceCodec        string    `json:"source_codec"`
	SourceBitrateKbps  int       `json:"source_bitrate_kbps"`
	VideoHeight        int       `json:"video_height"`
	DurationSec        float64   `json:"duration_sec"`
	StreamMap          StreamMap `json:"stream_map"`
	Status             JobStatus `json:"status"`
	SkipReason         string    `json:"skip_reason"`
	ForceEncode        bool      `json:"force_encode"`
	AssignedNodeID     string    `json:"assigned_node_id"`
	AssignedNodeName   string    `json:"assigned_node_name,omitempty"`
	OutputSizeBytes    int64     `json:"output_size_bytes"`
	EncoderUsed        string    `json:"encoder_used"`
	ProgressPercent    float64   `json:"progress_percent"`
	FPS                float64   `json:"fps"`
	ETASec             int       `json:"eta_sec"`
	TransferBytes      int64     `json:"transfer_bytes,omitempty"`
	TransferTotalBytes int64     `json:"transfer_total_bytes,omitempty"`
	TransferBytesPerSec float64  `json:"transfer_bytes_per_sec,omitempty"`
	RetryCount         int       `json:"retry_count"`
	ErrorMessage       string    `json:"error_message"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
	CompletedAt        *time.Time `json:"completed_at,omitempty"`
}

// NodeStorage reports free/total scratch disk space and active scratch usage.
type NodeStorage struct {
	FreeBytes        int64 `json:"free_bytes"`
	TotalBytes       int64 `json:"total_bytes"`
	ScratchUsedBytes int64 `json:"scratch_used_bytes"`
}

// Node represents a connected or historical worker node.
type Node struct {
	ID              string        `json:"id"`
	Name            string        `json:"name"`
	OS              string        `json:"os"`
	Arch            string        `json:"arch"`
	Capabilities    Capabilities     `json:"capabilities"`
	CourtesyRules   CourtesyRules    `json:"courtesy_rules"`
	PathMappings    []PathMapping    `json:"path_mappings"`
	RoutingRules    NodeRoutingRules `json:"routing_rules"`
	Status          NodeStatus    `json:"status"`
	PauseReason     string        `json:"pause_reason"`
	ManualPaused    bool          `json:"manual_paused,omitempty"`
	LastHeartbeat   time.Time     `json:"last_heartbeat"`
	ActiveGPU       int           `json:"active_gpu,omitempty"`
	ActiveCPU       int           `json:"active_cpu,omitempty"`
	Storage         *NodeStorage  `json:"storage,omitempty"`
	Version         string        `json:"version,omitempty"`
	BinarySHA256    string        `json:"binary_sha256,omitempty"`
	InDocker        bool          `json:"in_docker,omitempty"`
	UpdateAvailable bool          `json:"update_available,omitempty"`
	Updating        bool          `json:"updating,omitempty"`
	CreatedAt       time.Time     `json:"created_at"`
	UpdatedAt       time.Time     `json:"updated_at"`
}

// ClaimRequest is sent by a worker node requesting the next pending job.
type ClaimRequest struct {
	Encoder    string       `json:"encoder"`
	Encoders   []string     `json:"encoders,omitempty"`
	Storage    *NodeStorage `json:"storage,omitempty"`
	IsPrefetch bool         `json:"is_prefetch,omitempty"`
}

// ClaimResponse returns the claimed job and the library encoding settings needed to process it.
type ClaimResponse struct {
	Job                Job         `json:"job"`
	SourceFullPath     string      `json:"source_full_path"`
	Encoder            string      `json:"encoder,omitempty"`
	TargetCodec        TargetCodec `json:"target_codec,omitempty"`
	MaxOutputHeight    int         `json:"max_output_height,omitempty"`
	CropBlackBars      bool        `json:"crop_black_bars,omitempty"`
	QualityTier        QualityTier `json:"quality_tier"`
	CustomQuality      int         `json:"custom_quality,omitempty"`
	CustomSpeed        int         `json:"custom_speed,omitempty"`
	AudioMode          AudioMode   `json:"audio_mode,omitempty"`
	AudioCodec         AudioCodec  `json:"audio_codec,omitempty"`
	AudioDownmixStereo bool        `json:"audio_downmix_stereo,omitempty"`
	MinSavingsPercent  float64     `json:"min_savings_percent"`
	ExtraFFmpegArgs    string      `json:"extra_ffmpeg_args"`
}

// SkipReport is sent by a worker node when post-encode verification skips committing.
type SkipReport struct {
	Reason      string  `json:"reason"`
	NodeID      string  `json:"node_id,omitempty"`
	EncoderUsed string  `json:"encoder_used,omitempty"`
	DownloadSec float64 `json:"download_sec,omitempty"`
	EncodeSec   float64 `json:"encode_sec,omitempty"`
	AvgFPS      float64 `json:"avg_fps,omitempty"`
}

// FailReport is sent by a worker node when a job fails.
type FailReport struct {
	Error       string  `json:"error"`
	NodeID      string  `json:"node_id,omitempty"`
	EncoderUsed string  `json:"encoder_used,omitempty"`
	DownloadSec float64 `json:"download_sec,omitempty"`
	EncodeSec   float64 `json:"encode_sec,omitempty"`
	UploadSec   float64 `json:"upload_sec,omitempty"`
	AvgFPS      float64 `json:"avg_fps,omitempty"`
}

// ReleaseReport is sent by a worker node when releasing an unstarted staged job back to pending.
type ReleaseReport struct {
	NodeID string `json:"node_id,omitempty"`
}

// NodeConfigUpdate pushes authoritative configuration from Controller to Node.
type NodeConfigUpdate struct {
	Capabilities  Capabilities     `json:"capabilities"`
	CourtesyRules CourtesyRules    `json:"courtesy_rules"`
	PathMappings  []PathMapping    `json:"path_mappings"`
	RoutingRules  NodeRoutingRules `json:"routing_rules"`
	Paused        bool             `json:"paused"`
	PauseReason   string           `json:"pause_reason,omitempty"`
}

// ClusterPauseState represents cluster-wide encoding pause state and optional auto-resume time.
type ClusterPauseState struct {
	Paused   bool       `json:"paused"`
	PausedAt *time.Time `json:"paused_at,omitempty"`
	ResumeAt *time.Time `json:"resume_at,omitempty"`
}

// NodeWSMessage is the envelope exchanged on /ws/node.
type NodeWSMessage struct {
	Type                string            `json:"type"` // register, heartbeat, progress, status, config_update, job_cancel, self_update
	NodeID              string            `json:"node_id,omitempty"`
	Name                string            `json:"name,omitempty"`
	OS                  string            `json:"os,omitempty"`
	Arch                string            `json:"arch,omitempty"`
	Capabilities        *Capabilities     `json:"capabilities,omitempty"`
	Status              NodeStatus        `json:"status,omitempty"`
	PauseReason         string            `json:"pause_reason,omitempty"`
	ActiveGPU           int               `json:"active_gpu,omitempty"`
	ActiveCPU           int               `json:"active_cpu,omitempty"`
	Storage             *NodeStorage      `json:"storage,omitempty"`
	Version             string            `json:"version,omitempty"`
	BinarySHA256        string            `json:"binary_sha256,omitempty"`
	InDocker            bool              `json:"in_docker,omitempty"`
	ExpectedSHA256      string            `json:"expected_sha256,omitempty"`
	JobID               int64             `json:"job_id,omitempty"`
	JobStatus           JobStatus         `json:"job_status,omitempty"`
	ProgressPercent     float64           `json:"progress_percent,omitempty"`
	FPS                 float64           `json:"fps,omitempty"`
	ETASec              int               `json:"eta_sec,omitempty"`
	TransferBytes       int64             `json:"transfer_bytes,omitempty"`
	TransferTotalBytes  int64             `json:"transfer_total_bytes,omitempty"`
	TransferBytesPerSec float64           `json:"transfer_bytes_per_sec,omitempty"`
	EncoderUsed         string            `json:"encoder_used,omitempty"`
	Config              *NodeConfigUpdate `json:"config,omitempty"`
}

// UpdateStatus describes Controller and Worker Node update availability.
type UpdateStatus struct {
	CurrentVersion    string            `json:"current_version"`
	Commit            string            `json:"commit,omitempty"`
	InDocker          bool              `json:"in_docker"`
	AutoUpdateNodes   bool              `json:"auto_update_nodes"`
	LatestVersion     string            `json:"latest_version,omitempty"`
	UpdateAvailable   bool              `json:"update_available"`
	ReleaseURL        string            `json:"release_url,omitempty"`
	ReleaseNotes      string            `json:"release_notes,omitempty"`
	CheckedAt         *time.Time        `json:"checked_at,omitempty"`
	CheckError        string            `json:"check_error,omitempty"`
	ControllerUpdating bool             `json:"controller_updating"`
	HostedNodeHashes  map[string]string `json:"hosted_node_hashes,omitempty"`
}

// DashboardStats summarizes overall cluster progress and queue distribution.
type DashboardStats struct {
	TotalSourceBytesCompleted int64   `json:"total_source_bytes_completed"`
	TotalOutputBytesCompleted int64   `json:"total_output_bytes_completed"`
	TotalSavedBytes           int64   `json:"total_saved_bytes"`
	OverallSavingsPercent     float64 `json:"overall_savings_percent"`
	PendingCount              int     `json:"pending_count"`
	ActiveCount               int     `json:"active_count"`
	CompletedCount            int     `json:"completed_count"`
	SkippedCount              int     `json:"skipped_count"`
	FailedCount               int     `json:"failed_count"`
	TotalJobs                 int     `json:"total_jobs"`
	AggregateFPS              float64 `json:"aggregate_fps"`
	OnlineNodes               int     `json:"online_nodes"`
	PausedNodes               int     `json:"paused_nodes"`
	OfflineNodes              int     `json:"offline_nodes"`
}

// ScanStatusEvent informs UI clients about ongoing library scans.
type ScanStatusEvent struct {
	LibraryID   int64  `json:"library_id"`
	LibraryName string `json:"library_name"`
	Scanning    bool   `json:"scanning"`
	Scanned     int    `json:"scanned"`
	Queued      int    `json:"queued"`
	Skipped     int    `json:"skipped"`
	Error       string `json:"error,omitempty"`
}

// PairRequest is sent by an unauthenticated worker node requesting cluster approval.
type PairRequest struct {
	NodeID       string       `json:"node_id"`
	Name         string       `json:"name"`
	OS           string       `json:"os"`
	Arch         string       `json:"arch"`
	Capabilities Capabilities `json:"capabilities"`
}

// PairResponse returns the pending pairing ID and human verification code.
type PairResponse struct {
	PairID string `json:"pair_id"`
	Code   string `json:"code"`
}

// PairStatusResponse is polled by a node waiting for approval in the Web UI.
type PairStatusResponse struct {
	Status string `json:"status"` // pending, approved, rejected, expired
	APIKey string `json:"api_key,omitempty"`
}

// PendingPair represents an awaiting node pairing request displayed in the Web UI.
type PendingPair struct {
	ID           string       `json:"id"`
	NodeID       string       `json:"node_id"`
	Name         string       `json:"name"`
	OS           string       `json:"os"`
	Arch         string       `json:"arch"`
	Capabilities Capabilities `json:"capabilities"`
	Code         string       `json:"code"`
	RemoteAddr   string       `json:"remote_addr"`
	CreatedAt    time.Time    `json:"created_at"`
}

// UIWSMessage is broadcast to connected browser clients on /ws/ui.
type UIWSMessage struct {
	Type           string             `json:"type"` // snapshot, job_update, node_update, stats_update, scan_status, pair_request, pair_resolved, update_status, cluster_pause, queue_order
	Job            *Job               `json:"job,omitempty"`
	JobID          int64              `json:"job_id,omitempty"`
	Node           *Node              `json:"node,omitempty"`
	NodeID         string             `json:"node_id,omitempty"`
	Stats          *DashboardStats    `json:"stats,omitempty"`
	ScanStatus     *ScanStatusEvent   `json:"scan_status,omitempty"`
	ActiveJobs     []Job              `json:"active_jobs,omitempty"`
	Nodes          []Node             `json:"nodes,omitempty"`
	PendingPairs   []PendingPair      `json:"pending_pairs,omitempty"`
	Pair           *PendingPair       `json:"pair,omitempty"`
	PairID         string             `json:"pair_id,omitempty"`
	UpdateStatus   *UpdateStatus      `json:"update_status,omitempty"`
	ClusterPause   *ClusterPauseState `json:"cluster_pause,omitempty"`
	QueueSortOrder QueueSortOrder     `json:"queue_sort_order,omitempty"`
}

// JobRunRecord stores per-attempt telemetry for completed, skipped, and failed jobs.
type JobRunRecord struct {
	ID              int64     `json:"id"`
	JobID           int64     `json:"job_id"`
	LibraryID       int64     `json:"library_id"`
	LibraryName     string    `json:"library_name,omitempty"`
	NodeID          string    `json:"node_id"`
	NodeName        string    `json:"node_name,omitempty"`
	RelativePath    string    `json:"relative_path"`
	EncoderUsed     string    `json:"encoder_used"`
	SourceCodec     string    `json:"source_codec"`
	VideoHeight     int       `json:"video_height"`
	ResolutionTier  string    `json:"resolution_tier"`
	DurationSec     float64   `json:"duration_sec"`
	SourceSizeBytes int64     `json:"source_size_bytes"`
	OutputSizeBytes int64     `json:"output_size_bytes"`
	SavedBytes      int64     `json:"saved_bytes"`
	SavingsPercent  float64   `json:"savings_percent"`
	DownloadSec     float64   `json:"download_sec"`
	EncodeSec       float64   `json:"encode_sec"`
	UploadSec       float64   `json:"upload_sec"`
	AvgFPS          float64   `json:"avg_fps"`
	RealtimeSpeed   float64   `json:"realtime_speed"`
	Outcome         string    `json:"outcome"` // completed, skipped, failed
	Reason          string    `json:"reason,omitempty"`
	CompletedAt     time.Time `json:"completed_at"`
}

// ReportSummary aggregates overall performance metrics for a filtered time window.
type ReportSummary struct {
	CompletedCount     int     `json:"completed_count"`
	SkippedCount       int     `json:"skipped_count"`
	FailedCount        int     `json:"failed_count"`
	FailureRatePercent float64 `json:"failure_rate_percent"`
	TotalSourceBytes   int64   `json:"total_source_bytes"`
	TotalOutputBytes   int64   `json:"total_output_bytes"`
	TotalSavedBytes    int64   `json:"total_saved_bytes"`
	AvgSavingsPercent  float64 `json:"avg_savings_percent"`
	TotalMediaSec      float64 `json:"total_media_sec"`
	TotalDownloadSec   float64 `json:"total_download_sec"`
	TotalEncodeSec     float64 `json:"total_encode_sec"`
	TotalUploadSec     float64 `json:"total_upload_sec"`
	WeightedAvgFPS     float64 `json:"weighted_avg_fps"`
	AvgRealtimeSpeed   float64 `json:"avg_realtime_speed"`
}

// NodePerformanceRow aggregates performance, savings, and transfer vs encode timing for a node.
type NodePerformanceRow struct {
	NodeID             string     `json:"node_id"`
	NodeName           string     `json:"node_name"`
	OS                 string     `json:"os,omitempty"`
	Arch               string     `json:"arch,omitempty"`
	Status             NodeStatus `json:"status,omitempty"`
	CompletedCount     int        `json:"completed_count"`
	SkippedCount       int        `json:"skipped_count"`
	FailedCount        int        `json:"failed_count"`
	FailureRatePercent float64    `json:"failure_rate_percent"`
	TotalSourceBytes   int64      `json:"total_source_bytes"`
	TotalOutputBytes   int64      `json:"total_output_bytes"`
	TotalSavedBytes    int64      `json:"total_saved_bytes"`
	AvgSavingsPercent  float64    `json:"avg_savings_percent"`
	TotalMediaSec      float64    `json:"total_media_sec"`
	TotalDownloadSec   float64    `json:"total_download_sec"`
	TotalEncodeSec     float64    `json:"total_encode_sec"`
	TotalUploadSec     float64    `json:"total_upload_sec"`
	AvgDownloadSec     float64    `json:"avg_download_sec"`
	AvgEncodeSec       float64    `json:"avg_encode_sec"`
	AvgUploadSec       float64    `json:"avg_upload_sec"`
	AvgFPS             float64    `json:"avg_fps"`
	RealtimeSpeed      float64    `json:"realtime_speed"`
	TimedJobCount      int        `json:"timed_job_count"`
}

// EncoderResolutionRow compares encoder speed and compression per resolution tier.
type EncoderResolutionRow struct {
	Encoder           string  `json:"encoder"`
	ResolutionTier    string  `json:"resolution_tier"`
	CompletedCount    int     `json:"completed_count"`
	TotalSavedBytes   int64   `json:"total_saved_bytes"`
	AvgSavingsPercent float64 `json:"avg_savings_percent"`
	AvgFPS            float64 `json:"avg_fps"`
	RealtimeSpeed     float64 `json:"realtime_speed"`
	AvgEncodeSec      float64 `json:"avg_encode_sec"`
	TimedJobCount     int     `json:"timed_job_count"`
}

// DailyThroughputPoint aggregates daily completed/failed jobs and reclaimed space.
type DailyThroughputPoint struct {
	Date           string `json:"date"`
	CompletedCount int    `json:"completed_count"`
	FailedCount    int    `json:"failed_count"`
	SavedBytes     int64  `json:"saved_bytes"`
	SourceBytes    int64  `json:"source_bytes"`
	OutputBytes    int64  `json:"output_bytes"`
}

// PerformanceReport is returned by GET /api/reports/performance.
type PerformanceReport struct {
	Range      string                 `json:"range"`
	NodeID     string                 `json:"node_id,omitempty"`
	LibraryID  int64                  `json:"library_id,omitempty"`
	Summary    ReportSummary          `json:"summary"`
	Nodes      []NodePerformanceRow   `json:"nodes"`
	Encoders   []EncoderResolutionRow `json:"encoders"`
	Daily      []DailyThroughputPoint `json:"daily"`
	RecentRuns []JobRunRecord         `json:"recent_runs"`
}
