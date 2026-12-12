import { useCallback, useEffect, useId, useState } from "react";
import {
  Activity,
  BarChart3,
  ChevronDown,
  ChevronRight,
  Clock,
  Download,
  Gauge,
  HardDrive,
  RefreshCw,
  Server,
  X,
} from "lucide-react";
import { api, formatBytes, formatDuration, formatRelativeTime } from "../api";
import type {
  DailyThroughputPoint,
  Library,
  Node,
  PerformanceReport,
  ReportRange,
} from "../types";

interface ReportsViewProps {
  nodes: Node[];
  libraries: Library[];
}

const RANGE_OPTIONS: { value: ReportRange; label: string }[] = [
  { value: "24h", label: "24h" },
  { value: "7d", label: "7d" },
  { value: "30d", label: "30d" },
  { value: "all", label: "All Time" },
];

export function ReportsView({ nodes, libraries }: ReportsViewProps) {
  const [range, setRange] = useState<ReportRange>("30d");
  const [nodeFilter, setNodeFilter] = useState("");
  const [libraryFilter, setLibraryFilter] = useState(0);
  const [report, setReport] = useState<PerformanceReport | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [chartMetric, setChartMetric] = useState<"saved" | "jobs">("saved");
  const [hoveredDay, setHoveredDay] = useState<DailyThroughputPoint | null>(null);

  const [drillNodeId, setDrillNodeId] = useState<string | null>(null);
  const [drillReport, setDrillReport] = useState<PerformanceReport | null>(null);
  const [drillLoading, setDrillLoading] = useState(false);

  const scoreboardCaptionId = useId();
  const encoderCaptionId = useId();

  const loadReport = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const res = await api.getPerformanceReport({
        range,
        node_id: nodeFilter || undefined,
        library_id: libraryFilter || undefined,
      });
      setReport(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load report");
    } finally {
      setLoading(false);
    }
  }, [range, nodeFilter, libraryFilter]);

  useEffect(() => {
    loadReport();
  }, [loadReport]);

  useEffect(() => {
    if (!drillNodeId) {
      setDrillReport(null);
      return;
    }
    if (nodeFilter && nodeFilter === drillNodeId && report) {
      setDrillReport(report);
      return;
    }
    let cancelled = false;
    setDrillLoading(true);
    api
      .getPerformanceReport({
        range,
        node_id: drillNodeId,
        library_id: libraryFilter || undefined,
      })
      .then((res) => {
        if (!cancelled) setDrillReport(res);
      })
      .catch(() => {
        if (!cancelled) setDrillReport(null);
      })
      .finally(() => {
        if (!cancelled) setDrillLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [drillNodeId, range, libraryFilter, nodeFilter, report]);

  const summary = report?.summary;
  const csvURL = api.exportPerformanceReportURL({
    range,
    node_id: nodeFilter || undefined,
    library_id: libraryFilter || undefined,
  });

  const timedNodes = (report?.nodes || []).filter((n) => n.timed_job_count > 0);
  const activeDrill = drillNodeId
    ? report?.nodes.find((n) => n.node_id === drillNodeId)
    : undefined;

  return (
    <div className="space-y-6">
      {/* Header & Filter Bar */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-semibold text-slate-100">Performance Reports</h2>
          <p className="text-xs text-slate-400">
            Compare node speed, encoder compression efficiency, transfer bottlenecks, and daily throughput.
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <div className="inline-flex rounded-xl border border-slate-800 bg-slate-900/70 p-1">
            {RANGE_OPTIONS.map((opt) => (
              <button
                key={opt.value}
                type="button"
                aria-pressed={range === opt.value}
                onClick={() => setRange(opt.value)}
                className={`rounded-lg px-2.5 py-1 text-xs font-medium transition ${
                  range === opt.value
                    ? "bg-indigo-600 text-white"
                    : "text-slate-400 hover:text-slate-200"
                }`}
              >
                {opt.label}
              </button>
            ))}
          </div>

          <select
            aria-label="Filter by worker node"
            value={nodeFilter}
            onChange={(e) => {
              setNodeFilter(e.target.value);
              if (e.target.value) setDrillNodeId(e.target.value);
            }}
            className="rounded-xl border border-slate-800 bg-slate-900/80 px-3 py-1.5 text-xs text-slate-200"
          >
            <option value="">All Nodes</option>
            {nodes.map((n) => (
              <option key={n.id} value={n.id}>
                {n.name}
              </option>
            ))}
          </select>

          <select
            aria-label="Filter by library"
            value={libraryFilter}
            onChange={(e) => setLibraryFilter(Number(e.target.value) || 0)}
            className="rounded-xl border border-slate-800 bg-slate-900/80 px-3 py-1.5 text-xs text-slate-200"
          >
            <option value={0}>All Libraries</option>
            {libraries.map((lib) => (
              <option key={lib.id} value={lib.id}>
                {lib.name}
              </option>
            ))}
          </select>

          <button
            type="button"
            onClick={loadReport}
            disabled={loading}
            className="inline-flex items-center gap-1.5 rounded-xl border border-slate-700 bg-slate-800/80 px-3 py-1.5 text-xs font-medium text-slate-200 hover:bg-slate-800 disabled:opacity-50"
          >
            <RefreshCw className={`h-3.5 w-3.5 ${loading ? "animate-spin" : ""}`} />
            Refresh
          </button>

          <a
            href={csvURL}
            download
            className="inline-flex items-center gap-1.5 rounded-xl border border-emerald-500/35 bg-emerald-500/15 px-3 py-1.5 text-xs font-medium text-emerald-200 hover:bg-emerald-500/25"
          >
            <Download className="h-3.5 w-3.5" /> Export CSV
          </a>
        </div>
      </div>

      {error && (
        <div className="rounded-xl border border-rose-500/40 bg-rose-500/10 px-4 py-3 text-xs text-rose-200">
          {error}
        </div>
      )}

      {/* KPI Row */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <div className="rounded-2xl border border-slate-800/80 bg-slate-900/70 p-5">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium tracking-wider text-slate-400 uppercase">
              Space Reclaimed
            </span>
            <HardDrive className="h-4 w-4 text-emerald-400" />
          </div>
          <div className="mt-3 flex items-baseline gap-2.5">
            <span className="tabular-nums text-2xl font-bold text-slate-100">
              {formatBytes(summary?.total_saved_bytes ?? 0)}
            </span>
            <span className="tabular-nums rounded-full bg-emerald-500/15 px-2 py-0.5 text-xs font-semibold text-emerald-300">
              {(summary?.avg_savings_percent ?? 0).toFixed(1)}%
            </span>
          </div>
          <p className="mt-1.5 text-xs text-slate-400 tabular-nums">
            {formatBytes(summary?.total_source_bytes ?? 0)} →{" "}
            {formatBytes(summary?.total_output_bytes ?? 0)}
          </p>
        </div>

        <div className="rounded-2xl border border-slate-800/80 bg-slate-900/70 p-5">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium tracking-wider text-slate-400 uppercase">
              Jobs Completed
            </span>
            <Activity className="h-4 w-4 text-sky-400" />
          </div>
          <div className="mt-3 flex items-baseline gap-2.5">
            <span className="tabular-nums text-2xl font-bold text-slate-100">
              {summary?.completed_count ?? 0}
            </span>
            <span
              className={`tabular-nums rounded-full px-2 py-0.5 text-xs font-semibold ${
                (summary?.failed_count ?? 0) > 0
                  ? "bg-rose-500/15 text-rose-300"
                  : "bg-slate-800 text-slate-300"
              }`}
            >
              {(summary?.failure_rate_percent ?? 0).toFixed(1)}% fail
            </span>
          </div>
          <p className="mt-1.5 text-xs text-slate-400 tabular-nums">
            {summary?.skipped_count ?? 0} skipped · {summary?.failed_count ?? 0} failed
          </p>
        </div>

        <div className="rounded-2xl border border-slate-800/80 bg-slate-900/70 p-5">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium tracking-wider text-slate-400 uppercase">
              Cluster Encode Speed
            </span>
            <Gauge className="h-4 w-4 text-indigo-400" />
          </div>
          <div className="mt-3 flex items-baseline gap-2.5">
            <span className="tabular-nums text-2xl font-bold text-slate-100">
              {(summary?.avg_realtime_speed ?? 0) > 0
                ? `${summary!.avg_realtime_speed.toFixed(2)}x`
                : "—"}
            </span>
            {(summary?.weighted_avg_fps ?? 0) > 0 && (
              <span className="tabular-nums text-xs font-medium text-indigo-300">
                {summary!.weighted_avg_fps.toFixed(1)} FPS avg
              </span>
            )}
          </div>
          <p className="mt-1.5 text-xs text-slate-400">
            {(summary?.avg_realtime_speed ?? 0) > 0
              ? "Active media speed (excludes courtesy pauses)"
              : "Timing begins recording on new encodes"}
          </p>
        </div>

        <div className="rounded-2xl border border-slate-800/80 bg-slate-900/70 p-5">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium tracking-wider text-slate-400 uppercase">
              Media Processed
            </span>
            <Clock className="h-4 w-4 text-amber-400" />
          </div>
          <div className="mt-3 flex items-baseline gap-2">
            <span className="tabular-nums text-2xl font-bold text-slate-100">
              {((summary?.total_media_sec ?? 0) / 3600).toFixed(1)}h
            </span>
            <span className="text-xs text-slate-400">video runtime</span>
          </div>
          <p className="mt-1.5 text-xs text-slate-400 tabular-nums">
            {(summary?.total_encode_sec ?? 0) > 0
              ? `${formatDuration(summary!.total_encode_sec)} active encode time`
              : `${report?.nodes.length ?? 0} reporting nodes`}
          </p>
        </div>
      </div>

      {/* Section 1: Per-Node Performance Scoreboard */}
      <div className="overflow-hidden rounded-2xl border border-slate-800/80 bg-slate-900/70">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-800/80 px-5 py-4">
          <div className="flex items-center gap-2">
            <Server className="h-4 w-4 text-indigo-400" />
            <h3 id={scoreboardCaptionId} className="text-sm font-semibold text-slate-100">
              Per-Node Performance Scoreboard
            </h3>
          </div>
          <span className="text-xs text-slate-400">
            Click a node row to inspect its resolution breakdown and recent jobs
          </span>
        </div>

        {!report || report.nodes.length === 0 ? (
          <div className="py-10 text-center text-xs text-slate-500">
            No completed or attempted jobs recorded in this time range.
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table
              aria-labelledby={scoreboardCaptionId}
              className="w-full border-collapse text-left text-xs"
            >
              <thead>
                <tr className="border-b border-slate-800/80 bg-slate-950/60 text-[11px] font-semibold tracking-wider text-slate-400 uppercase">
                  <th scope="col" className="px-4 py-3">Node</th>
                  <th scope="col" className="px-4 py-3 text-right">Completed</th>
                  <th scope="col" className="px-4 py-3 text-right">Failed (%)</th>
                  <th scope="col" className="px-4 py-3 text-right">Space Saved</th>
                  <th scope="col" className="px-4 py-3 text-right">Avg Savings</th>
                  <th scope="col" className="px-4 py-3 text-right">Avg FPS</th>
                  <th scope="col" className="px-4 py-3 text-right">Realtime</th>
                  <th scope="col" className="px-4 py-3 text-right">Avg Encode</th>
                  <th scope="col" className="px-4 py-3 text-right">Total Encode</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-800/60">
                {report.nodes.map((row) => {
                  const selected = drillNodeId === row.node_id;
                  return (
                    <tr
                      key={row.node_id}
                      onClick={() => setDrillNodeId(selected ? null : row.node_id)}
                      className={`cursor-pointer transition ${
                        selected ? "bg-indigo-500/15" : "hover:bg-slate-800/40"
                      }`}
                    >
                      <td className="px-4 py-3 font-medium text-slate-100">
                        <button
                          type="button"
                          onClick={(e) => {
                            e.stopPropagation();
                            setDrillNodeId(selected ? null : row.node_id);
                          }}
                          className="inline-flex items-center gap-2 text-left"
                        >
                          {selected ? (
                            <ChevronDown className="h-3.5 w-3.5 text-indigo-400" />
                          ) : (
                            <ChevronRight className="h-3.5 w-3.5 text-slate-500" />
                          )}
                          <span>{row.node_name}</span>
                          {row.os && (
                            <span className="rounded bg-slate-800 px-1.5 py-0.5 font-mono text-[10px] text-slate-400">
                              {row.os}
                            </span>
                          )}
                        </button>
                      </td>
                      <td className="px-4 py-3 text-right font-semibold text-slate-100 tabular-nums">
                        {row.completed_count}
                      </td>
                      <td className="px-4 py-3 text-right tabular-nums">
                        <span className={row.failed_count > 0 ? "text-rose-300" : "text-slate-400"}>
                          {row.failed_count} ({row.failure_rate_percent.toFixed(1)}%)
                        </span>
                      </td>
                      <td className="px-4 py-3 text-right font-medium text-emerald-300 tabular-nums">
                        {formatBytes(row.total_saved_bytes)}
                      </td>
                      <td className="px-4 py-3 text-right text-slate-200 tabular-nums">
                        {row.avg_savings_percent.toFixed(1)}%
                      </td>
                      <td className="px-4 py-3 text-right font-mono text-sky-300 tabular-nums">
                        {row.avg_fps > 0 ? row.avg_fps.toFixed(1) : "—"}
                      </td>
                      <td className="px-4 py-3 text-right font-mono text-indigo-300 tabular-nums">
                        {row.realtime_speed > 0 ? `${row.realtime_speed.toFixed(2)}x` : "—"}
                      </td>
                      <td className="px-4 py-3 text-right font-mono text-slate-300 tabular-nums">
                        {row.avg_encode_sec > 0 ? formatDuration(row.avg_encode_sec) : "—"}
                      </td>
                      <td className="px-4 py-3 text-right font-mono text-slate-300 tabular-nums">
                        {row.total_encode_sec > 0 ? formatDuration(row.total_encode_sec) : "—"}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {/* Focused Node Drill-Down Panel */}
      {drillNodeId && (
        <div className="space-y-4 rounded-2xl border border-indigo-500/35 bg-indigo-500/5 p-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <h3 className="text-sm font-semibold text-slate-100">
                Node Detail: {activeDrill?.node_name || drillNodeId}
              </h3>
              <p className="text-xs text-slate-400">
                Resolution breakdown and most recent job telemetry for this node.
              </p>
            </div>
            <button
              type="button"
              onClick={() => setDrillNodeId(null)}
              className="inline-flex items-center gap-1 rounded-lg border border-slate-700 bg-slate-900 px-2.5 py-1 text-xs text-slate-300 hover:bg-slate-800"
            >
              <X className="h-3.5 w-3.5" /> Close Detail
            </button>
          </div>

          {drillLoading && !drillReport ? (
            <p className="py-4 text-xs text-slate-400">Loading node details...</p>
          ) : drillReport ? (
            <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
              <div className="rounded-xl border border-slate-800 bg-slate-950/70 p-4">
                <h4 className="mb-3 text-xs font-semibold tracking-wider text-slate-400 uppercase">
                  By Resolution Tier
                </h4>
                {drillReport.encoders.length === 0 ? (
                  <p className="text-xs text-slate-500">No completed encodes for this node.</p>
                ) : (
                  <div className="space-y-2 text-xs">
                    {drillReport.encoders.map((er) => (
                      <div
                        key={`${er.encoder}-${er.resolution_tier}`}
                        className="flex items-center justify-between gap-2 rounded-lg border border-slate-800/80 bg-slate-900/70 px-3 py-2"
                      >
                        <div>
                          <span className="font-mono text-indigo-300">{er.encoder}</span>
                          <span className="ml-2 rounded bg-slate-800 px-1.5 py-0.5 text-[10px] text-slate-300">
                            {er.resolution_tier}
                          </span>
                        </div>
                        <div className="text-right font-mono tabular-nums">
                          <div className="text-slate-200">
                            {er.completed_count} jobs · {er.avg_savings_percent.toFixed(1)}% saved
                          </div>
                          <div className="text-[11px] text-slate-400">
                            {er.avg_fps > 0 ? `${er.avg_fps.toFixed(1)} fps` : "—"} ·{" "}
                            {er.realtime_speed > 0 ? `${er.realtime_speed.toFixed(2)}x` : "—"}
                          </div>
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </div>

              <div className="rounded-xl border border-slate-800 bg-slate-950/70 p-4 lg:col-span-2">
                <h4 className="mb-3 text-xs font-semibold tracking-wider text-slate-400 uppercase">
                  Recent Jobs ({drillReport.recent_runs.length})
                </h4>
                {drillReport.recent_runs.length === 0 ? (
                  <p className="text-xs text-slate-500">No recent runs in this time range.</p>
                ) : (
                  <div className="max-h-72 overflow-auto">
                    <table className="w-full border-collapse text-left text-xs">
                      <thead>
                        <tr className="border-b border-slate-800 text-[11px] text-slate-400 uppercase">
                          <th scope="col" className="py-2 pr-3">File</th>
                          <th scope="col" className="py-2 pr-3">Outcome</th>
                          <th scope="col" className="py-2 pr-3">Encoder</th>
                          <th scope="col" className="py-2 pr-3 text-right">Saved</th>
                          <th scope="col" className="py-2 pr-3 text-right">FPS / Speed</th>
                          <th scope="col" className="py-2 pr-3 text-right">D / E / U</th>
                          <th scope="col" className="py-2 text-right">When</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-slate-800/60">
                        {drillReport.recent_runs.slice(0, 20).map((run, i) => (
                          <tr key={`${run.id}-${run.job_id}-${i}`}>
                            <td className="max-w-[210px] truncate py-2 pr-3 text-slate-200" title={run.relative_path}>
                              {run.relative_path}
                            </td>
                            <td className="py-2 pr-3">
                              <span
                                className={`rounded-full px-2 py-0.5 text-[10px] font-semibold capitalize ${
                                  run.outcome === "completed"
                                    ? "bg-emerald-500/15 text-emerald-300"
                                    : run.outcome === "skipped"
                                    ? "bg-slate-800 text-slate-300"
                                    : "bg-rose-500/15 text-rose-300"
                                }`}
                                title={run.reason || ""}
                              >
                                {run.outcome}
                              </span>
                            </td>
                            <td className="py-2 pr-3 font-mono text-[11px] text-slate-300">
                              {run.encoder_used || "—"}
                              {run.resolution_tier !== "Unknown" && (
                                <span className="ml-1 text-slate-500">({run.resolution_tier})</span>
                              )}
                            </td>
                            <td className="py-2 pr-3 text-right font-mono tabular-nums text-emerald-300">
                              {run.outcome === "completed"
                                ? `${run.savings_percent.toFixed(1)}%`
                                : "—"}
                            </td>
                            <td className="py-2 pr-3 text-right font-mono tabular-nums text-slate-300">
                              {run.avg_fps > 0
                                ? `${run.avg_fps.toFixed(0)} · ${run.realtime_speed.toFixed(2)}x`
                                : "—"}
                            </td>
                            <td className="py-2 pr-3 text-right font-mono text-[11px] tabular-nums text-slate-400">
                              {run.encode_sec > 0 || run.download_sec > 0 || run.upload_sec > 0
                                ? `${formatDuration(run.download_sec)} / ${formatDuration(run.encode_sec)} / ${formatDuration(run.upload_sec)}`
                                : "—"}
                            </td>
                            <td className="py-2 text-right text-slate-400">
                              {formatRelativeTime(run.completed_at)}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </div>
            </div>
          ) : null}
        </div>
      )}

      {/* Middle Grid: Daily Chart + Transfer vs Encode Breakdown */}
      <div className="grid grid-cols-1 gap-6 xl:grid-cols-2">
        {/* Section 3: Daily Throughput & Space Saved Chart */}
        <div className="rounded-2xl border border-slate-800/80 bg-slate-900/70 p-5">
          <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <BarChart3 className="h-4 w-4 text-emerald-400" />
              <h3 className="text-sm font-semibold text-slate-100">
                Daily Throughput &amp; Space Saved
              </h3>
            </div>
            <div className="inline-flex rounded-lg border border-slate-800 bg-slate-950 p-0.5 text-[11px]">
              <button
                type="button"
                onClick={() => setChartMetric("saved")}
                className={`rounded-md px-2 py-1 font-medium ${
                  chartMetric === "saved"
                    ? "bg-emerald-600/25 text-emerald-200"
                    : "text-slate-400 hover:text-slate-200"
                }`}
              >
                GB Saved
              </button>
              <button
                type="button"
                onClick={() => setChartMetric("jobs")}
                className={`rounded-md px-2 py-1 font-medium ${
                  chartMetric === "jobs"
                    ? "bg-indigo-600/25 text-indigo-200"
                    : "text-slate-400 hover:text-slate-200"
                }`}
              >
                Jobs Completed
              </button>
            </div>
          </div>

          <DailyBarChart
            points={report?.daily || []}
            metric={chartMetric}
            hovered={hoveredDay}
            onHover={setHoveredDay}
          />
        </div>

        {/* Section 2: Transfer vs Encode Time Breakdown */}
        <div className="rounded-2xl border border-slate-800/80 bg-slate-900/70 p-5">
          <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <Clock className="h-4 w-4 text-sky-400" />
              <h3 className="text-sm font-semibold text-slate-100">
                Transfer vs Encode Time Breakdown
              </h3>
            </div>
            <div className="flex items-center gap-3 text-[11px] text-slate-400">
              <span className="inline-flex items-center gap-1">
                <span className="h-2 w-2 rounded-full bg-sky-400" /> Download
              </span>
              <span className="inline-flex items-center gap-1">
                <span className="h-2 w-2 rounded-full bg-indigo-500" /> Encode
              </span>
              <span className="inline-flex items-center gap-1">
                <span className="h-2 w-2 rounded-full bg-emerald-400" /> Upload
              </span>
            </div>
          </div>

          {timedNodes.length === 0 ? (
            <div className="flex h-44 flex-col items-center justify-center rounded-xl border border-dashed border-slate-800 text-center">
              <p className="text-xs font-medium text-slate-300">No per-stage timing samples yet</p>
              <p className="mt-1 max-w-sm text-[11px] text-slate-500">
                Download, encode, and upload durations are recorded automatically as worker nodes finish jobs.
              </p>
            </div>
          ) : (
            <div className="space-y-4">
              {timedNodes.map((n) => {
                const total = n.total_download_sec + n.total_encode_sec + n.total_upload_sec;
                const dPct = total > 0 ? (n.total_download_sec / total) * 100 : 0;
                const ePct = total > 0 ? (n.total_encode_sec / total) * 100 : 0;
                const uPct = total > 0 ? (n.total_upload_sec / total) * 100 : 0;
                return (
                  <div key={n.node_id} className="space-y-1.5">
                    <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                      <span className="font-medium text-slate-200">{n.node_name}</span>
                      <span className="font-mono text-[11px] text-slate-400 tabular-nums">
                        Avg D {formatDuration(n.avg_download_sec)} · E {formatDuration(n.avg_encode_sec)} · U{" "}
                        {formatDuration(n.avg_upload_sec)}
                      </span>
                    </div>
                    <div className="flex h-3 w-full overflow-hidden rounded-full bg-slate-800">
                      {dPct > 0 && (
                        <div
                          style={{ width: `${dPct}%` }}
                          className="bg-sky-400"
                          title={`Download ${dPct.toFixed(1)}%`}
                        />
                      )}
                      {ePct > 0 && (
                        <div
                          style={{ width: `${ePct}%` }}
                          className="bg-indigo-500"
                          title={`Encode ${ePct.toFixed(1)}%`}
                        />
                      )}
                      {uPct > 0 && (
                        <div
                          style={{ width: `${uPct}%` }}
                          className="bg-emerald-400"
                          title={`Upload ${uPct.toFixed(1)}%`}
                        />
                      )}
                    </div>
                    <div className="flex justify-between text-[10px] text-slate-500 tabular-nums">
                      <span>Download {dPct.toFixed(0)}%</span>
                      <span>Encode {ePct.toFixed(0)}%</span>
                      <span>Upload {uPct.toFixed(0)}%</span>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </div>

      {/* Section 4: Encoder & Resolution Comparison Matrix */}
      <div className="overflow-hidden rounded-2xl border border-slate-800/80 bg-slate-900/70">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-800/80 px-5 py-4">
          <h3 id={encoderCaptionId} className="text-sm font-semibold text-slate-100">
            Encoder &amp; Resolution Comparison
          </h3>
          <span className="text-xs text-slate-400">
            Compare NVENC vs QSV vs AV1 vs CPU across 4K / 1080p / 720p
          </span>
        </div>

        {!report || report.encoders.length === 0 ? (
          <div className="py-8 text-center text-xs text-slate-500">
            No completed encoder runs in this range.
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table
              aria-labelledby={encoderCaptionId}
              className="w-full border-collapse text-left text-xs"
            >
              <thead>
                <tr className="border-b border-slate-800/80 bg-slate-950/60 text-[11px] font-semibold tracking-wider text-slate-400 uppercase">
                  <th scope="col" className="px-4 py-3">Encoder</th>
                  <th scope="col" className="px-4 py-3">Resolution</th>
                  <th scope="col" className="px-4 py-3 text-right">Jobs</th>
                  <th scope="col" className="px-4 py-3 text-right">Space Saved</th>
                  <th scope="col" className="px-4 py-3 text-right">Avg Savings</th>
                  <th scope="col" className="px-4 py-3 text-right">Avg FPS</th>
                  <th scope="col" className="px-4 py-3 text-right">Realtime</th>
                  <th scope="col" className="px-4 py-3 text-right">Avg Encode</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-800/60">
                {report.encoders.map((row) => (
                  <tr key={`${row.encoder}-${row.resolution_tier}`} className="hover:bg-slate-800/35">
                    <td className="px-4 py-2.5 font-mono font-semibold text-indigo-300">
                      {row.encoder}
                    </td>
                    <td className="px-4 py-2.5">
                      <span className="rounded bg-slate-800 px-2 py-0.5 text-[11px] text-slate-200">
                        {row.resolution_tier}
                      </span>
                    </td>
                    <td className="px-4 py-2.5 text-right font-semibold text-slate-100 tabular-nums">
                      {row.completed_count}
                    </td>
                    <td className="px-4 py-2.5 text-right text-emerald-300 tabular-nums">
                      {formatBytes(row.total_saved_bytes)}
                    </td>
                    <td className="px-4 py-2.5 text-right text-slate-200 tabular-nums">
                      {row.avg_savings_percent.toFixed(1)}%
                    </td>
                    <td className="px-4 py-2.5 text-right font-mono text-sky-300 tabular-nums">
                      {row.avg_fps > 0 ? row.avg_fps.toFixed(1) : "—"}
                    </td>
                    <td className="px-4 py-2.5 text-right font-mono text-indigo-300 tabular-nums">
                      {row.realtime_speed > 0 ? `${row.realtime_speed.toFixed(2)}x` : "—"}
                    </td>
                    <td className="px-4 py-2.5 text-right font-mono text-slate-300 tabular-nums">
                      {row.avg_encode_sec > 0 ? formatDuration(row.avg_encode_sec) : "—"}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  );
}

function DailyBarChart({
  points,
  metric,
  hovered,
  onHover,
}: {
  points: DailyThroughputPoint[];
  metric: "saved" | "jobs";
  hovered: DailyThroughputPoint | null;
  onHover: (pt: DailyThroughputPoint | null) => void;
}) {
  if (points.length === 0) {
    return (
      <div className="flex h-44 items-center justify-center rounded-xl border border-dashed border-slate-800 text-xs text-slate-500">
        No daily history in this time range.
      </div>
    );
  }

  const recent = points.slice(-30);
  const values = recent.map((p) =>
    metric === "saved" ? p.saved_bytes / (1024 * 1024 * 1024) : p.completed_count
  );
  const maxVal = Math.max(1, ...values);

  const width = 560;
  const height = 180;
  const padL = 8;
  const padR = 8;
  const padT = 12;
  const padB = 22;
  const plotW = width - padL - padR;
  const plotH = height - padT - padB;
  const step = plotW / recent.length;
  const barW = Math.max(4, Math.min(28, step * 0.68));

  return (
    <div className="space-y-2">
      <div className="relative">
        <svg
          viewBox={`0 0 ${width} ${height}`}
          className="h-44 w-full overflow-visible"
          role="img"
          aria-label="Daily transcoding throughput chart"
        >
          {[0.25, 0.5, 0.75, 1].map((frac) => {
            const y = padT + plotH * (1 - frac);
            return (
              <line
                key={frac}
                x1={padL}
                x2={width - padR}
                y1={y}
                y2={y}
                stroke="rgba(51,65,85,0.5)"
                strokeDasharray="3 3"
              />
            );
          })}
          {recent.map((pt, idx) => {
            const val = values[idx];
            const barH = Math.max(2, (val / maxVal) * plotH);
            const x = padL + idx * step + (step - barW) / 2;
            const y = padT + plotH - barH;
            const active = hovered?.date === pt.date;
            const showLabel =
              idx === 0 || idx === recent.length - 1 || idx === Math.floor(recent.length / 2);

            return (
              <g
                key={pt.date}
                onMouseEnter={() => onHover(pt)}
                onMouseLeave={() => onHover(null)}
                className="cursor-pointer"
              >
                <rect
                  x={x}
                  y={y}
                  width={barW}
                  height={barH}
                  rx={3}
                  fill={
                    metric === "saved"
                      ? active
                        ? "#34d399"
                        : "#10b981"
                      : active
                      ? "#818cf8"
                      : "#6366f1"
                  }
                  opacity={active ? 1 : 0.85}
                />
                {showLabel && (
                  <text
                    x={x + barW / 2}
                    y={height - 4}
                    textAnchor="middle"
                    fill="#94a3b8"
                    fontSize="10"
                  >
                    {pt.date.slice(5)}
                  </text>
                )}
              </g>
            );
          })}
        </svg>
      </div>

      <div className="flex min-h-[20px] items-center justify-between text-[11px] text-slate-400 tabular-nums">
        {hovered ? (
          <span>
            <strong className="text-slate-200">{hovered.date}</strong> ·{" "}
            <span className="text-emerald-300">{formatBytes(hovered.saved_bytes)} saved</span> ·{" "}
            {hovered.completed_count} completed
            {hovered.failed_count > 0 ? ` · ${hovered.failed_count} failed` : ""}
          </span>
        ) : (
          <span>
            Peak:{" "}
            {metric === "saved"
              ? `${maxVal.toFixed(1)} GB / day`
              : `${Math.round(maxVal)} jobs / day`}
          </span>
        )}
        <span>{recent.length} day{recent.length === 1 ? "" : "s"} shown</span>
      </div>
    </div>
  );
}
