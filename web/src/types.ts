export type OutputMode = "overwrite" | "mirror" | "archive";
export type QualityTier = "high_fidelity" | "balanced" | "compact" | "custom";
export type AudioMode = "copy" | "lossless_only" | "convert_all";
export type AudioCodec = "eac3" | "aac" | "opus";
export type TargetCodec = "hevc" | "av1";
export type LibraryPriority = "high" | "normal" | "low";
export type QueueSortOrder = "fifo" | "largest" | "smallest" | "newest";
export type JobStatus =
  | "pending"
  | "assigned"
  | "transferring"
  | "staged"
  | "encoding"
  | "verifying"
  | "uploading"
  | "completed"
  | "skipped"
  | "failed";
export type NodeStatus = "online" | "paused_courtesy" | "offline";

export interface Capabilities {
  nvenc: boolean;
  qsv: boolean;
  cpu: boolean;
  av1_nvenc?: boolean;
  av1_qsv?: boolean;
  av1_cpu?: boolean;
  max_concurrent_gpu: number;
  max_concurrent_cpu: number;
}

export interface NodeRoutingRules {
  allowed_library_ids: number[];
  max_resolution_height: number;
  disabled_encoders: string[];
  disable_prefetch?: boolean;
  priority?: number;
  min_queue_depth?: number;
}

export interface CourtesyRules {
  schedule_enabled: boolean;
  start_hour: number;
  end_hour: number;
  pause_on_processes: string[];
  pause_when_fullscreen: boolean;
}

export interface PathMapping {
  controller_prefix: string;
  node_prefix: string;
}

export interface SubtitleStream {
  index: number;
  codec: string;
  language: string;
  forced: boolean;
}

export interface StreamMap {
  video_index: number;
  video_codec: string;
  pix_fmt: string;
  is_10bit: boolean;
  color_primaries?: string;
  color_trc?: string;
  color_space?: string;
  color_range?: string;
  audio_indices: number[];
  subtitles: SubtitleStream[];
}

export interface Library {
  id: number;
  name: string;
  source_path: string;
  output_mode: OutputMode;
  destination_path: string;
  archive_path: string;
  target_codec: TargetCodec;
  priority: LibraryPriority;
  max_output_height: number;
  crop_black_bars: boolean;
  skip_if_already_hevc: boolean;
  min_bitrate_kbps: number;
  min_file_size_mb: number;
  min_savings_percent: number;
  quality_tier: QualityTier;
  custom_quality: number;
  custom_speed: number;
  keep_languages: string[];
  keep_default_audio: boolean;
  keep_forced_subs: boolean;
  audio_mode: AudioMode;
  audio_codec: AudioCodec;
  audio_downmix_stereo: boolean;
  cleanup_existing_codec: boolean;
  extra_ffmpeg_args: string;
  allowed_node_ids: string[];
  enabled: boolean;
  created_at?: string;
  updated_at?: string;
}

export interface Job {
  id: number;
  library_id: number;
  library_name?: string;
  relative_path: string;
  output_relative_path: string;
  source_size_bytes: number;
  source_mtime: number;
  output_mtime: number;
  source_codec: string;
  source_bitrate_kbps: number;
  video_height: number;
  duration_sec: number;
  stream_map: StreamMap;
  status: JobStatus;
  skip_reason: string;
  force_encode: boolean;
  assigned_node_id: string;
  assigned_node_name?: string;
  output_size_bytes: number;
  encoder_used: string;
  progress_percent: number;
  fps: number;
  eta_sec: number;
  transfer_bytes?: number;
  transfer_total_bytes?: number;
  transfer_bytes_per_sec?: number;
  retry_count: number;
  error_message: string;
  created_at: string;
  updated_at: string;
  completed_at?: string;
}

export interface NodeStorage {
  free_bytes: number;
  total_bytes: number;
  scratch_used_bytes: number;
}

export interface Node {
  id: string;
  name: string;
  os: string;
  arch: string;
  capabilities: Capabilities;
  courtesy_rules: CourtesyRules;
  path_mappings: PathMapping[];
  routing_rules: NodeRoutingRules;
  status: NodeStatus;
  pause_reason: string;
  manual_paused?: boolean;
  last_heartbeat: string;
  active_gpu?: number;
  active_cpu?: number;
  storage?: NodeStorage;
  version?: string;
  binary_sha256?: string;
  in_docker?: boolean;
  update_available?: boolean;
  updating?: boolean;
  created_at: string;
  updated_at: string;
}

export interface UpdateStatus {
  current_version: string;
  commit?: string;
  in_docker: boolean;
  auto_update_nodes: boolean;
  latest_version?: string;
  update_available: boolean;
  release_url?: string;
  release_notes?: string;
  checked_at?: string;
  check_error?: string;
  controller_updating: boolean;
  hosted_node_hashes?: Record<string, string>;
}

export interface ClusterPauseState {
  paused: boolean;
  paused_at?: string;
  resume_at?: string;
}

export interface DashboardStats {
  total_source_bytes_completed: number;
  total_output_bytes_completed: number;
  total_saved_bytes: number;
  overall_savings_percent: number;
  pending_count: number;
  active_count: number;
  completed_count: number;
  skipped_count: number;
  failed_count: number;
  total_jobs: number;
  aggregate_fps: number;
  online_nodes: number;
  paused_nodes: number;
  offline_nodes: number;
}

export interface ScanStatusEvent {
  library_id: number;
  library_name: string;
  scanning: boolean;
  scanned: number;
  queued: number;
  skipped: number;
  error?: string;
}

export interface PendingPair {
  id: string;
  node_id: string;
  name: string;
  os: string;
  arch: string;
  capabilities: Capabilities;
  code: string;
  remote_addr: string;
  created_at: string;
}

export interface ClusterSettings {
  api_key: string;
  auth_enabled: boolean;
  lan_url: string;
  discovery_port: number;
  binaries_available: {
    windows: boolean;
    linux: boolean;
  };
}

export interface FSEntry {
  name: string;
  path: string;
}

export interface BrowseFSResponse {
  current_path: string;
  parent_path: string;
  is_root: boolean;
  entries: FSEntry[];
}

export interface UIWSMessage {
  type:
    | "snapshot"
    | "job_update"
    | "job_deleted"
    | "node_update"
    | "node_deleted"
    | "stats_update"
    | "scan_status"
    | "pair_request"
    | "pair_resolved"
    | "update_status"
    | "cluster_pause"
    | "queue_order";
  job?: Job;
  job_id?: number;
  node?: Node;
  node_id?: string;
  stats?: DashboardStats;
  scan_status?: ScanStatusEvent;
  active_jobs?: Job[];
  nodes?: Node[];
  pending_pairs?: PendingPair[];
  pair?: PendingPair;
  pair_id?: string;
  update_status?: UpdateStatus;
  cluster_pause?: ClusterPauseState;
  queue_sort_order?: QueueSortOrder;
}

export type ReportRange = "24h" | "7d" | "30d" | "all";

export interface JobRunRecord {
  id: number;
  job_id: number;
  library_id: number;
  library_name?: string;
  node_id: string;
  node_name?: string;
  relative_path: string;
  encoder_used: string;
  source_codec: string;
  video_height: number;
  resolution_tier: string;
  duration_sec: number;
  source_size_bytes: number;
  output_size_bytes: number;
  saved_bytes: number;
  savings_percent: number;
  download_sec: number;
  encode_sec: number;
  upload_sec: number;
  avg_fps: number;
  realtime_speed: number;
  outcome: "completed" | "skipped" | "failed";
  reason?: string;
  completed_at: string;
}

export interface ReportSummary {
  completed_count: number;
  skipped_count: number;
  failed_count: number;
  failure_rate_percent: number;
  total_source_bytes: number;
  total_output_bytes: number;
  total_saved_bytes: number;
  avg_savings_percent: number;
  total_media_sec: number;
  total_download_sec: number;
  total_encode_sec: number;
  total_upload_sec: number;
  weighted_avg_fps: number;
  avg_realtime_speed: number;
}

export interface NodePerformanceRow {
  node_id: string;
  node_name: string;
  os?: string;
  arch?: string;
  status?: NodeStatus;
  completed_count: number;
  skipped_count: number;
  failed_count: number;
  failure_rate_percent: number;
  total_source_bytes: number;
  total_output_bytes: number;
  total_saved_bytes: number;
  avg_savings_percent: number;
  total_media_sec: number;
  total_download_sec: number;
  total_encode_sec: number;
  total_upload_sec: number;
  avg_download_sec: number;
  avg_encode_sec: number;
  avg_upload_sec: number;
  avg_fps: number;
  realtime_speed: number;
  timed_job_count: number;
}

export interface EncoderResolutionRow {
  encoder: string;
  resolution_tier: string;
  completed_count: number;
  total_saved_bytes: number;
  avg_savings_percent: number;
  avg_fps: number;
  realtime_speed: number;
  avg_encode_sec: number;
  timed_job_count: number;
}

export interface DailyThroughputPoint {
  date: string;
  completed_count: number;
  failed_count: number;
  saved_bytes: number;
  source_bytes: number;
  output_bytes: number;
}

export interface PerformanceReport {
  range: ReportRange;
  node_id?: string;
  library_id?: number;
  summary: ReportSummary;
  nodes: NodePerformanceRow[];
  encoders: EncoderResolutionRow[];
  daily: DailyThroughputPoint[];
  recent_runs: JobRunRecord[];
}
