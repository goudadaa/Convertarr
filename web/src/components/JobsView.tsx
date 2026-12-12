import { useCallback, useEffect, useId, useState } from "react";
import {
  Eye,
  Play,
  RotateCcw,
  Search,
  Trash2,
} from "lucide-react";
import { api, formatBytes, formatDuration, formatSpeed } from "../api";
import type { Job, JobStatus, Library, QueueSortOrder } from "../types";
import { Modal } from "./Modal";

interface JobsViewProps {
  libraries: Library[];
  wsRevision: number;
  lastJobUpdate: Job | null;
  queueOrder: QueueSortOrder;
  onQueueOrderChange: (order: QueueSortOrder) => void;
}

const ACTIVE_STATUSES = new Set<JobStatus>([
  "assigned",
  "transferring",
  "staged",
  "encoding",
  "verifying",
  "uploading",
]);

const STATUS_TABS: { value: string; label: string }[] = [
  { value: "all", label: "All" },
  { value: "active", label: "Active" },
  { value: "pending", label: "Pending" },
  { value: "completed", label: "Completed" },
  { value: "skipped", label: "Skipped" },
  { value: "failed", label: "Failed" },
];

export function JobsView({
  libraries,
  wsRevision,
  lastJobUpdate,
  queueOrder,
  onQueueOrderChange,
}: JobsViewProps) {
  const [status, setStatus] = useState("all");
  const [libraryId, setLibraryId] = useState(0);
  const [search, setSearch] = useState("");
  const [jobs, setJobs] = useState<Job[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [inspectJob, setInspectJob] = useState<Job | null>(null);
  const captionId = useId();

  const loadJobs = useCallback(async () => {
    try {
      const res = await api.listJobs({
        status,
        library_id: libraryId || undefined,
        search: search.trim() || undefined,
        limit: 100,
      });
      setJobs(res.jobs);
      setTotal(res.total);
    } finally {
      setLoading(false);
    }
  }, [status, libraryId, search]);

  useEffect(() => {
    loadJobs();
  }, [loadJobs, wsRevision]);

  useEffect(() => {
    if (!lastJobUpdate) return;
    setInspectJob((cur) => (cur && cur.id === lastJobUpdate.id ? lastJobUpdate : cur));

    let needsReload = false;
    setJobs((prev) => {
      const idx = prev.findIndex((j) => j.id === lastJobUpdate.id);
      if (idx === -1) {
        needsReload = true;
        return prev;
      }
      const existing = prev[idx];
      const sameBucket =
        existing.status === lastJobUpdate.status ||
        (ACTIVE_STATUSES.has(existing.status) && ACTIVE_STATUSES.has(lastJobUpdate.status));
      if (!sameBucket) {
        needsReload = true;
        return prev;
      }
      const next = [...prev];
      next[idx] = lastJobUpdate;
      return next;
    });

    if (needsReload) {
      loadJobs();
    }
  }, [lastJobUpdate, loadJobs]);

  const handleRetry = async (id: number) => {
    await api.retryJob(id);
    loadJobs();
  };

  const handleOverrideSkip = async (id: number) => {
    await api.overrideSkipJob(id);
    loadJobs();
  };

  const handleDelete = async (id: number) => {
    if (!confirm("Delete this job record?")) return;
    await api.deleteJob(id);
    loadJobs();
  };

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 id={captionId} className="text-lg font-semibold text-slate-100">
            Jobs &amp; Queue History
          </h2>
          <p className="text-xs text-slate-400 tabular-nums">{total} matching jobs</p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <div className="relative">
            <Search className="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-slate-500" />
            <input
              type="search"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Search filename or error..."
              className="w-60 rounded-lg border border-slate-700 bg-slate-900 py-1.5 pr-3 pl-9 text-sm text-slate-100 placeholder-slate-500"
            />
          </div>
          <select
            aria-label="Filter by library"
            value={libraryId}
            onChange={(e) => setLibraryId(Number(e.target.value))}
            className="rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5 text-sm text-slate-200"
          >
            <option value={0}>All Libraries</option>
            {libraries.map((l) => (
              <option key={l.id} value={l.id}>
                {l.name}
              </option>
            ))}
          </select>
          <select
            aria-label="Queue priority order"
            value={queueOrder}
            onChange={async (e) => {
              const next = e.target.value as QueueSortOrder;
              onQueueOrderChange(next);
              await api.setQueueOrder(next);
              loadJobs();
            }}
            className="rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5 text-sm text-slate-200"
          >
            <option value="fifo">Queue: Oldest First (FIFO)</option>
            <option value="largest">Queue: Largest First</option>
            <option value="smallest">Queue: Smallest First</option>
            <option value="newest">Queue: Newest First</option>
          </select>
        </div>
      </div>

      <div className="flex flex-wrap gap-1.5">
        {STATUS_TABS.map((t) => (
          <button
            key={t.value}
            type="button"
            onClick={() => setStatus(t.value)}
            className={`rounded-lg px-3 py-1.5 text-xs font-medium transition ${
              status === t.value
                ? "bg-indigo-600 text-white"
                : "border border-slate-800 bg-slate-900/70 text-slate-300 hover:bg-slate-800"
            }`}
          >
            {t.label}
          </button>
        ))}
      </div>

      <div
        tabIndex={0}
        role="region"
        aria-labelledby={captionId}
        className="max-h-[70vh] overflow-auto rounded-2xl border border-slate-800/90 bg-slate-900/70"
      >
        <table className="w-full min-w-[820px] border-collapse text-left text-sm">
          <thead className="sticky top-0 z-10 border-b border-slate-800 bg-slate-950/95 text-xs tracking-wider text-slate-400 uppercase">
            <tr>
              <th className="px-4 py-3 font-medium">File</th>
              <th className="px-4 py-3 font-medium">Source</th>
              <th className="px-4 py-3 font-medium">Status / Progress</th>
              <th className="px-4 py-3 font-medium">Result</th>
              <th className="px-4 py-3 font-medium">Reason / Node</th>
              <th className="px-4 py-3 text-right font-medium">Actions</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-800/70">
            {loading ? (
              <tr>
                <td colSpan={6} className="px-4 py-10 text-center text-xs text-slate-500">
                  Loading jobs...
                </td>
              </tr>
            ) : jobs.length === 0 ? (
              <tr>
                <td colSpan={6} className="px-4 py-10 text-center text-xs text-slate-500">
                  No jobs match the current filter.
                </td>
              </tr>
            ) : (
              jobs.map((job) => {
                const savings =
                  job.status === "completed" && job.source_size_bytes > 0
                    ? (1 - job.output_size_bytes / job.source_size_bytes) * 100
                    : null;

                return (
                  <tr key={job.id} className="hover:bg-slate-800/35">
                    <td className="max-w-xs px-4 py-3">
                      <p className="truncate font-medium text-slate-100" title={job.relative_path}>
                        {job.relative_path}
                      </p>
                      <p className="text-xs text-slate-500">
                        {job.library_name || `Lib #${job.library_id}`} ·{" "}
                        {formatDuration(job.duration_sec)}
                      </p>
                    </td>
                    <td className="px-4 py-3 text-xs text-slate-300 tabular-nums">
                      <div className="flex items-center gap-1.5">
                        <span className="font-mono uppercase">{job.source_codec || "—"}</span>
                        {job.video_height > 0 && (
                          <span className="rounded bg-slate-800 px-1.5 py-0.5 font-mono text-[10px] text-slate-300">
                            {job.video_height}p
                          </span>
                        )}
                      </div>
                      <div className="text-slate-400">
                        {formatBytes(job.source_size_bytes)}
                        {job.source_bitrate_kbps > 0 ? ` · ${job.source_bitrate_kbps}k` : ""}
                      </div>
                    </td>
                    <td className="px-4 py-3">
                      <div className="flex items-center gap-2">
                        <StatusBadge status={job.status} />
                        {job.encoder_used && (
                          <span className="rounded bg-slate-800 px-1.5 py-0.5 font-mono text-[11px] text-slate-300">
                            {job.encoder_used}
                          </span>
                        )}
                      </div>
                      {(job.status === "encoding" ||
                        job.status === "transferring" ||
                        job.status === "uploading" ||
                        job.status === "verifying") && (
                        <div className="mt-1.5 space-y-1 text-[11px] text-slate-400 tabular-nums">
                          <div className="flex items-center gap-2">
                            <div className="h-1.5 w-24 overflow-hidden rounded-full bg-slate-800">
                              <div
                                className={`h-full ${
                                  job.status === "transferring"
                                    ? "bg-sky-500"
                                    : job.status === "uploading"
                                    ? "bg-emerald-500"
                                    : job.status === "verifying"
                                    ? "bg-violet-500"
                                    : "bg-indigo-500"
                                }`}
                                style={{ width: `${Math.min(100, job.progress_percent)}%` }}
                              />
                            </div>
                            <span>{job.progress_percent.toFixed(0)}%</span>
                            {(job.status === "transferring" || job.status === "uploading") &&
                              (job.transfer_bytes_per_sec ?? 0) > 0 && (
                                <span>{formatSpeed(job.transfer_bytes_per_sec ?? 0)}</span>
                              )}
                            {job.status === "encoding" && job.fps > 0 && (
                              <span>{job.fps.toFixed(0)} fps</span>
                            )}
                          </div>
                          {(job.status === "transferring" || job.status === "uploading") &&
                            (job.transfer_total_bytes ?? 0) > 0 && (
                              <div className="font-mono text-[10px] text-slate-500">
                                {formatBytes(job.transfer_bytes ?? 0)} /{" "}
                                {formatBytes(job.transfer_total_bytes ?? 0)}
                              </div>
                            )}
                        </div>
                      )}
                    </td>
                    <td className="px-4 py-3 text-xs tabular-nums">
                      {job.status === "completed" ? (
                        <div>
                          <span className="text-slate-200">{formatBytes(job.output_size_bytes)}</span>
                          {savings !== null && (
                            <span className="ml-1.5 font-semibold text-emerald-400">
                              (-{savings.toFixed(1)}%)
                            </span>
                          )}
                        </div>
                      ) : (
                        <span className="text-slate-500">—</span>
                      )}
                    </td>
                    <td className="max-w-[220px] px-4 py-3 text-xs">
                      {job.error_message ? (
                        <span className="line-clamp-2 text-rose-300" title={job.error_message}>
                          {job.error_message}
                        </span>
                      ) : job.skip_reason ? (
                        <span className="line-clamp-2 text-slate-400" title={job.skip_reason}>
                          {job.skip_reason}
                        </span>
                      ) : job.assigned_node_name ? (
                        <span className="text-slate-300">{job.assigned_node_name}</span>
                      ) : (
                        <span className="text-slate-500">—</span>
                      )}
                    </td>
                    <td className="px-4 py-3 text-right">
                      <div className="inline-flex items-center gap-1">
                        <button
                          type="button"
                          onClick={() => setInspectJob(job)}
                          title="Inspect details & logs"
                          className="rounded-lg border border-slate-700 bg-slate-800/80 p-1.5 text-slate-300 hover:bg-slate-800"
                        >
                          <Eye className="h-3.5 w-3.5" />
                        </button>
                        {(job.status === "failed" || job.status === "completed") && (
                          <button
                            type="button"
                            onClick={() => handleRetry(job.id)}
                            title="Retry job"
                            className="rounded-lg border border-slate-700 bg-slate-800/80 p-1.5 text-sky-300 hover:bg-slate-800"
                          >
                            <RotateCcw className="h-3.5 w-3.5" />
                          </button>
                        )}
                        {job.status === "skipped" && (
                          <button
                            type="button"
                            onClick={() => handleOverrideSkip(job.id)}
                            title="Override skip & force encode"
                            className="rounded-lg border border-indigo-500/30 bg-indigo-500/15 p-1.5 text-indigo-300 hover:bg-indigo-500/25"
                          >
                            <Play className="h-3.5 w-3.5" />
                          </button>
                        )}
                        <button
                          type="button"
                          onClick={() => handleDelete(job.id)}
                          title="Delete job"
                          className="rounded-lg border border-rose-500/30 bg-rose-500/10 p-1.5 text-rose-300 hover:bg-rose-500/20"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    </td>
                  </tr>
                );
              })
            )}
          </tbody>
        </table>
      </div>

      <Modal
        open={inspectJob != null}
        onClose={() => setInspectJob(null)}
        lightDismiss
        title={inspectJob ? `Job #${inspectJob.id}` : "Job Details"}
      >
        {inspectJob && (
          <div className="space-y-4 text-xs">
            <div className="grid grid-cols-2 gap-3 rounded-xl border border-slate-800 bg-slate-950/70 p-3.5">
              <div>
                <span className="text-slate-500">Relative Path</span>
                <p className="mt-0.5 font-mono break-all text-slate-200">
                  {inspectJob.relative_path}
                </p>
              </div>
              <div>
                <span className="text-slate-500">Output Path</span>
                <p className="mt-0.5 font-mono break-all text-slate-200">
                  {inspectJob.output_relative_path || "—"}
                </p>
              </div>
              <div>
                <span className="text-slate-500">Source Codec / PixFmt</span>
                <p className="mt-0.5 font-mono text-slate-200">
                  {inspectJob.source_codec} ({inspectJob.stream_map?.pix_fmt || "?"}
                  {inspectJob.stream_map?.is_10bit ? ", 10-bit" : ""})
                </p>
              </div>
              <div>
                <span className="text-slate-500">Retries / Force Encode</span>
                <p className="mt-0.5 font-mono text-slate-200 tabular-nums">
                  {inspectJob.retry_count} / {inspectJob.force_encode ? "yes" : "no"}
                </p>
              </div>
            </div>

            {inspectJob.error_message && (
              <div>
                <span className="mb-1 block font-semibold text-rose-300">Error / FFmpeg Log</span>
                <pre className="max-h-60 overflow-auto rounded-xl border border-rose-500/30 bg-slate-950 p-3 font-mono text-[11px] whitespace-pre-wrap text-rose-200">
                  {inspectJob.error_message}
                </pre>
              </div>
            )}

            <div>
              <span className="mb-1 block font-semibold text-slate-300">Mapped Streams</span>
              <pre className="max-h-48 overflow-auto rounded-xl border border-slate-800 bg-slate-950 p-3 font-mono text-[11px] text-slate-300">
                {JSON.stringify(inspectJob.stream_map, null, 2)}
              </pre>
            </div>
          </div>
        )}
      </Modal>
    </div>
  );
}

function StatusBadge({ status }: { status: JobStatus }) {
  const styles: Record<JobStatus, string> = {
    pending: "bg-sky-500/15 text-sky-300",
    assigned: "bg-indigo-500/15 text-indigo-300",
    transferring: "bg-sky-500/20 text-sky-200",
    staged: "bg-teal-500/20 text-teal-200",
    encoding: "bg-indigo-500/25 text-indigo-200",
    verifying: "bg-violet-500/20 text-violet-200",
    uploading: "bg-emerald-500/20 text-emerald-200",
    completed: "bg-emerald-500/15 text-emerald-300",
    skipped: "bg-slate-800 text-slate-300",
    failed: "bg-rose-500/15 text-rose-300",
  };
  const label =
    status === "transferring"
      ? "Downloading"
      : status === "staged"
      ? "Staged (Ready)"
      : status === "uploading"
      ? "Uploading"
      : status;
  return (
    <span className={`rounded-full px-2.5 py-0.5 text-[11px] font-medium capitalize ${styles[status]}`}>
      {label}
    </span>
  );
}
