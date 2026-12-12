import {
  Activity,
  CheckCircle2,
  Cpu,
  HardDrive,
  Layers,
  PauseCircle,
  Server,
  Zap,
} from "lucide-react";
import { formatBytes, formatDuration, formatSpeed } from "../api";
import type { DashboardStats, Job, Node } from "../types";

interface DashboardViewProps {
  stats: DashboardStats;
  activeJobs: Job[];
  nodes: Node[];
  onNavigate: (tab: "nodes" | "libraries" | "jobs") => void;
}

export function DashboardView({
  stats,
  activeJobs,
  nodes,
  onNavigate,
}: DashboardViewProps) {
  const totalQueue =
    stats.pending_count +
    stats.active_count +
    stats.completed_count +
    stats.skipped_count +
    stats.failed_count;

  const pctOf = (count: number) => (totalQueue > 0 ? (count / totalQueue) * 100 : 0);

  return (
    <div className="space-y-6">
      {/* KPI Row */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <div className="rounded-2xl border border-slate-800/80 bg-slate-900/70 p-5">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium tracking-wider text-slate-400 uppercase">
              Total Space Saved
            </span>
            <HardDrive className="h-4 w-4 text-emerald-400" />
          </div>
          <div className="mt-3 flex items-baseline gap-2.5">
            <span className="tabular-nums text-2xl font-bold text-slate-100">
              {formatBytes(stats.total_saved_bytes)}
            </span>
            <span className="tabular-nums rounded-full bg-emerald-500/15 px-2 py-0.5 text-xs font-semibold text-emerald-300">
              {stats.overall_savings_percent.toFixed(1)}%
            </span>
          </div>
          <p className="mt-1.5 text-xs text-slate-400 tabular-nums">
            {formatBytes(stats.total_source_bytes_completed)} →{" "}
            {formatBytes(stats.total_output_bytes_completed)}
          </p>
        </div>

        <div className="rounded-2xl border border-slate-800/80 bg-slate-900/70 p-5">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium tracking-wider text-slate-400 uppercase">
              Cluster Throughput
            </span>
            <Zap className="h-4 w-4 text-indigo-400" />
          </div>
          <div className="mt-3 flex items-baseline gap-2">
            <span className="tabular-nums text-2xl font-bold text-slate-100">
              {stats.aggregate_fps.toFixed(1)}
            </span>
            <span className="text-xs font-medium text-slate-400">FPS</span>
          </div>
          <p className="mt-1.5 text-xs text-slate-400 tabular-nums">
            {stats.active_count} active · {stats.pending_count} pending
          </p>
        </div>

        <div className="rounded-2xl border border-slate-800/80 bg-slate-900/70 p-5">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium tracking-wider text-slate-400 uppercase">
              Jobs Completed
            </span>
            <CheckCircle2 className="h-4 w-4 text-sky-400" />
          </div>
          <div className="mt-3 flex items-baseline gap-2">
            <span className="tabular-nums text-2xl font-bold text-slate-100">
              {stats.completed_count}
            </span>
            <span className="text-xs text-slate-400 tabular-nums">/ {totalQueue} total</span>
          </div>
          <p className="mt-1.5 text-xs text-slate-400 tabular-nums">
            {stats.skipped_count} skipped ·{" "}
            <span className={stats.failed_count > 0 ? "text-rose-400" : ""}>
              {stats.failed_count} failed
            </span>
          </p>
        </div>

        <div className="rounded-2xl border border-slate-800/80 bg-slate-900/70 p-5">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium tracking-wider text-slate-400 uppercase">
              Worker Nodes
            </span>
            <Server className="h-4 w-4 text-amber-400" />
          </div>
          <div className="mt-3 flex items-baseline gap-2">
            <span className="tabular-nums text-2xl font-bold text-slate-100">
              {stats.online_nodes + stats.paused_nodes}
            </span>
            <span className="text-xs text-slate-400">connected</span>
          </div>
          <p className="mt-1.5 text-xs text-slate-400 tabular-nums">
            {stats.online_nodes} online · {stats.paused_nodes} paused ·{" "}
            {stats.offline_nodes} offline
          </p>
        </div>
      </div>

      {/* Queue Distribution Bar */}
      <div className="rounded-2xl border border-slate-800/80 bg-slate-900/70 p-5">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <Layers className="h-4 w-4 text-indigo-400" />
            <h2 className="text-sm font-semibold text-slate-100">Queue Breakdown</h2>
          </div>
          <button
            type="button"
            onClick={() => onNavigate("jobs")}
            className="text-xs font-medium text-indigo-400 hover:text-indigo-300"
          >
            View all jobs →
          </button>
        </div>
        <div className="flex h-3 w-full overflow-hidden rounded-full bg-slate-800">
          {stats.completed_count > 0 && (
            <div
              style={{ width: `${pctOf(stats.completed_count)}%` }}
              className="bg-emerald-500 transition-all"
              title={`Completed: ${stats.completed_count}`}
            />
          )}
          {stats.active_count > 0 && (
            <div
              style={{ width: `${pctOf(stats.active_count)}%` }}
              className="bg-indigo-500 transition-all"
              title={`Active: ${stats.active_count}`}
            />
          )}
          {stats.pending_count > 0 && (
            <div
              style={{ width: `${pctOf(stats.pending_count)}%` }}
              className="bg-sky-500 transition-all"
              title={`Pending: ${stats.pending_count}`}
            />
          )}
          {stats.skipped_count > 0 && (
            <div
              style={{ width: `${pctOf(stats.skipped_count)}%` }}
              className="bg-slate-600 transition-all"
              title={`Skipped: ${stats.skipped_count}`}
            />
          )}
          {stats.failed_count > 0 && (
            <div
              style={{ width: `${pctOf(stats.failed_count)}%` }}
              className="bg-rose-500 transition-all"
              title={`Failed: ${stats.failed_count}`}
            />
          )}
        </div>
        <div className="mt-3 flex flex-wrap gap-x-5 gap-y-1.5 text-xs text-slate-400">
          <span className="flex items-center gap-1.5">
            <span className="h-2 w-2 rounded-full bg-emerald-500" /> Completed ({stats.completed_count})
          </span>
          <span className="flex items-center gap-1.5">
            <span className="h-2 w-2 rounded-full bg-indigo-500" /> Active ({stats.active_count})
          </span>
          <span className="flex items-center gap-1.5">
            <span className="h-2 w-2 rounded-full bg-sky-500" /> Pending ({stats.pending_count})
          </span>
          <span className="flex items-center gap-1.5">
            <span className="h-2 w-2 rounded-full bg-slate-500" /> Skipped ({stats.skipped_count})
          </span>
          <span className="flex items-center gap-1.5">
            <span className="h-2 w-2 rounded-full bg-rose-500" /> Failed ({stats.failed_count})
          </span>
        </div>
      </div>

      {/* Active Encodes & Node Pulse */}
      <div className="grid grid-cols-1 gap-6 lg:grid-cols-3">
        <div className="rounded-2xl border border-slate-800/80 bg-slate-900/70 p-5 lg:col-span-2">
          <div className="mb-4 flex items-center justify-between">
            <div className="flex items-center gap-2">
              <Activity className="h-4 w-4 text-indigo-400" />
              <h2 className="text-sm font-semibold text-slate-100">Active Encodes</h2>
            </div>
            <span className="tabular-nums text-xs text-slate-400">
              {activeJobs.length} running
            </span>
          </div>

          {activeJobs.length === 0 ? (
            <div className="flex flex-col items-center justify-center rounded-xl border border-dashed border-slate-800 py-10 text-center">
              <Cpu className="mb-2 h-7 w-7 text-slate-600" />
              <p className="text-sm font-medium text-slate-300">No active transcodes</p>
              <p className="mt-1 text-xs text-slate-500">
                {stats.pending_count > 0
                  ? "Pending jobs will be claimed by online, unpaused nodes."
                  : "Add a library or trigger a scan to discover media files."}
              </p>
            </div>
          ) : (
            <div className="space-y-3">
              {activeJobs.map((job) => {
                const isDownload = job.status === "transferring";
                const isStaged = job.status === "staged";
                const isUpload = job.status === "uploading";
                const isTransfer = isDownload || isUpload;
                const isVerifying = job.status === "verifying";

                const stageLabel = isDownload
                  ? "Downloading"
                  : isStaged
                  ? "Staged (Ready)"
                  : isUpload
                  ? "Uploading"
                  : isVerifying
                  ? "Verifying"
                  : job.status === "encoding"
                  ? "Encoding"
                  : job.status;

                const stageBadgeClass = isDownload
                  ? "bg-sky-500/15 text-sky-300"
                  : isStaged
                  ? "bg-teal-500/15 text-teal-300"
                  : isUpload
                  ? "bg-emerald-500/15 text-emerald-300"
                  : isVerifying
                  ? "bg-violet-500/20 text-violet-200"
                  : "bg-slate-800 text-slate-300";

                const barClass = isDownload
                  ? "from-sky-500 to-cyan-400"
                  : isStaged
                  ? "from-teal-500 to-cyan-400"
                  : isUpload
                  ? "from-emerald-500 to-teal-400"
                  : isVerifying
                  ? "from-violet-500 to-purple-400"
                  : "from-indigo-500 to-sky-400";

                return (
                  <div
                    key={job.id}
                    className="rounded-xl border border-slate-800 bg-slate-950/70 p-4"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="min-w-0 flex-1">
                        <p className="truncate text-sm font-medium text-slate-100" title={job.relative_path}>
                          {job.relative_path}
                        </p>
                        <p className="mt-0.5 text-xs text-slate-400">
                          {job.library_name || `Library #${job.library_id}`} ·{" "}
                          <span className="text-slate-300">
                            {job.assigned_node_name || job.assigned_node_id}
                          </span>
                        </p>
                      </div>
                      <div className="flex items-center gap-2">
                        {job.encoder_used && (
                          <span className="rounded-md bg-indigo-500/15 px-2 py-0.5 font-mono text-xs font-medium text-indigo-300">
                            {job.encoder_used}
                          </span>
                        )}
                        <span className={`rounded-md px-2 py-0.5 text-xs font-medium capitalize ${stageBadgeClass}`}>
                          {stageLabel}
                        </span>
                      </div>
                    </div>

                    <div className="mt-3">
                      <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2 text-xs tabular-nums">
                        <span className="font-mono text-slate-300">
                          {job.progress_percent.toFixed(1)}%
                          {isTransfer && (job.transfer_total_bytes ?? 0) > 0 && (
                            <span className="ml-2 text-slate-400">
                              ({formatBytes(job.transfer_bytes ?? 0)} /{" "}
                              {formatBytes(job.transfer_total_bytes ?? 0)})
                            </span>
                          )}
                        </span>
                        <span className="font-mono text-slate-400">
                          {isStaged ? (
                            "Ready for encoder"
                          ) : (
                            <>
                              {isTransfer
                                ? formatSpeed(job.transfer_bytes_per_sec ?? 0)
                                : job.fps > 0
                                ? `${job.fps.toFixed(1)} fps`
                                : "—"}
                              {" · "}ETA {job.eta_sec > 0 ? formatDuration(job.eta_sec) : "—"}
                            </>
                          )}
                        </span>
                      </div>
                      <div className="h-2 w-full overflow-hidden rounded-full bg-slate-800">
                        <div
                          className={`h-full rounded-full bg-gradient-to-r transition-all duration-300 ${barClass}`}
                          style={{ width: `${Math.min(100, Math.max(2, job.progress_percent))}%` }}
                        />
                      </div>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>

        <div className="rounded-2xl border border-slate-800/80 bg-slate-900/70 p-5">
          <div className="mb-4 flex items-center justify-between">
            <div className="flex items-center gap-2">
              <Server className="h-4 w-4 text-amber-400" />
              <h2 className="text-sm font-semibold text-slate-100">Cluster Nodes</h2>
            </div>
            <button
              type="button"
              onClick={() => onNavigate("nodes")}
              className="text-xs font-medium text-indigo-400 hover:text-indigo-300"
            >
              Configure →
            </button>
          </div>

          {nodes.length === 0 ? (
            <p className="py-8 text-center text-xs text-slate-500">
              No nodes registered yet. Click &ldquo;Add Node&rdquo; in the sidebar to connect a worker.
            </p>
          ) : (
            <div className="space-y-2.5">
              {nodes.map((node) => (
                <div
                  key={node.id}
                  className="flex items-center justify-between rounded-xl border border-slate-800 bg-slate-950/60 px-3.5 py-2.5"
                >
                  <div className="min-w-0">
                    <p className="truncate text-sm font-medium text-slate-200">{node.name}</p>
                    <div className="mt-1 flex flex-wrap gap-1">
                      {node.capabilities.nvenc && (
                        <span className="rounded bg-emerald-500/15 px-1.5 py-0.5 text-[10px] font-semibold text-emerald-300">
                          NVENC
                        </span>
                      )}
                      {node.capabilities.qsv && (
                        <span className="rounded bg-sky-500/15 px-1.5 py-0.5 text-[10px] font-semibold text-sky-300">
                          QSV
                        </span>
                      )}
                      {node.capabilities.cpu && (
                        <span className="rounded bg-slate-800 px-1.5 py-0.5 text-[10px] font-semibold text-slate-300">
                          CPU
                        </span>
                      )}
                    </div>
                  </div>
                  <div className="ml-2 text-right">
                    {node.status === "online" && (
                      <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/15 px-2.5 py-0.5 text-xs font-medium text-emerald-300">
                        <span className="h-1.5 w-1.5 rounded-full bg-emerald-400" />
                        {(node.active_gpu ?? 0) + (node.active_cpu ?? 0) > 0 ? "Encoding" : "Idle"}
                      </span>
                    )}
                    {node.status === "paused_courtesy" && (
                      <span
                        title={node.pause_reason}
                        className="inline-flex items-center gap-1 rounded-full bg-amber-500/15 px-2.5 py-0.5 text-xs font-medium text-amber-300"
                      >
                        <PauseCircle className="h-3 w-3" /> Paused
                      </span>
                    )}
                    {node.status === "offline" && (
                      <span className="inline-flex items-center gap-1 rounded-full bg-slate-800 px-2.5 py-0.5 text-xs font-medium text-slate-400">
                        Offline
                      </span>
                    )}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
