import { useState } from "react";
import {
  ArrowUpCircle,
  ChevronDown,
  ChevronUp,
  FolderGit2,
  HardDrive,
  PauseCircle,
  PlayCircle,
  Plus,
  Save,
  Server,
  Trash2,
  X,
} from "lucide-react";
import { api, formatBytes, formatRelativeTime } from "../api";
import type {
  Capabilities,
  ClusterPauseState,
  CourtesyRules,
  Node,
  PathMapping,
  UpdateStatus,
} from "../types";

interface NodesViewProps {
  nodes: Node[];
  updateStatus: UpdateStatus | null;
  clusterPause: ClusterPauseState;
  onRefresh: () => void;
  onUpdateStatusChange: (s: UpdateStatus) => void;
}

const PROCESS_PRESETS = ["valorant", "steam", "cyberpunk", "diablo", "obs64", "blender"];

export function NodesView({
  nodes,
  updateStatus,
  clusterPause,
  onRefresh,
  onUpdateStatusChange,
}: NodesViewProps) {
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const outdatedCount = nodes.filter(
    (n) => n.status !== "offline" && n.update_available && !n.in_docker && !n.updating
  ).length;

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-semibold text-slate-100">Worker Nodes</h2>
          <p className="text-xs text-slate-400">
            Configure concurrency slots, courtesy schedules, gaming process watchlists, and local path mappings.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <label className="flex items-center gap-2 rounded-lg border border-slate-800 bg-slate-900/70 px-3 py-1.5 text-xs text-slate-300">
            <input
              type="checkbox"
              checked={updateStatus?.auto_update_nodes ?? true}
              onChange={async (e) => {
                const updated = await api.setUpdateSettings(e.target.checked);
                onUpdateStatusChange(updated);
              }}
              className="h-3.5 w-3.5 rounded border-slate-600 bg-slate-950"
            />
            <span>Auto-update nodes when idle</span>
          </label>
          {outdatedCount > 0 && (
            <button
              type="button"
              onClick={async () => {
                await api.updateAllNodes();
                onRefresh();
              }}
              className="inline-flex items-center gap-1.5 rounded-lg bg-emerald-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-emerald-500"
            >
              <ArrowUpCircle className="h-3.5 w-3.5" /> Update All ({outdatedCount})
            </button>
          )}
        </div>
      </div>

      {nodes.length === 0 ? (
        <div className="rounded-2xl border border-dashed border-slate-800 bg-slate-900/40 py-14 text-center">
          <Server className="mx-auto mb-3 h-9 w-9 text-slate-600" />
          <p className="text-sm font-medium text-slate-300">No worker nodes connected</p>
          <p className="mt-1 text-xs text-slate-500">
            Start a worker node with <code className="text-indigo-300">--controller</code> and{" "}
            <code className="text-indigo-300">--api-key</code> to appear here.
          </p>
        </div>
      ) : (
        <div className="space-y-3">
          {nodes.map((node) => (
            <NodeCard
              key={node.id}
              node={node}
              clusterPause={clusterPause}
              expanded={expandedId === node.id}
              onToggle={() => setExpandedId(expandedId === node.id ? null : node.id)}
              onSaved={onRefresh}
            />
          ))}
        </div>
      )}
    </div>
  );
}

function NodeCard({
  node,
  clusterPause,
  expanded,
  onToggle,
  onSaved,
}: {
  node: Node;
  clusterPause: ClusterPauseState;
  expanded: boolean;
  onToggle: () => void;
  onSaved: () => void;
}) {
  const [caps, setCaps] = useState<Capabilities>(node.capabilities);
  const [rules, setRules] = useState<CourtesyRules>(node.courtesy_rules);
  const [mappings, setMappings] = useState<PathMapping[]>(node.path_mappings || []);
  const [procInput, setProcInput] = useState("");
  const [saving, setSaving] = useState(false);
  const [pausing, setPausing] = useState(false);
  const [msg, setMsg] = useState("");

  const syncFromProps = () => {
    setCaps(node.capabilities);
    setRules(node.courtesy_rules);
    setMappings(node.path_mappings || []);
    setMsg("");
  };

  const addProcess = (raw: string) => {
    const val = raw.trim().toLowerCase();
    if (!val) return;
    if (!rules.pause_on_processes.some((p) => p.toLowerCase() === val)) {
      setRules({ ...rules, pause_on_processes: [...rules.pause_on_processes, val] });
    }
    setProcInput("");
  };

  const removeProcess = (proc: string) => {
    setRules({
      ...rules,
      pause_on_processes: rules.pause_on_processes.filter((p) => p !== proc),
    });
  };

  const handleSave = async () => {
    setSaving(true);
    setMsg("");
    try {
      await api.updateNode(node.id, {
        capabilities: caps,
        courtesy_rules: rules,
        path_mappings: mappings.filter((m) => m.controller_prefix.trim() && m.node_prefix.trim()),
      });
      setMsg("Saved & pushed to node");
      onSaved();
    } catch (err) {
      setMsg(err instanceof Error ? err.message : "Failed to save");
    } finally {
      setSaving(false);
    }
  };

  const handleDelete = async () => {
    if (!confirm(`Remove node "${node.name}" from registry?`)) return;
    await api.deleteNode(node.id);
    onSaved();
  };

  const activeSlots = (node.active_gpu ?? 0) + (node.active_cpu ?? 0);
  const statusBadge = () => {
    if (node.status === "online") {
      return (
        <span className="inline-flex items-center gap-1.5 rounded-full bg-emerald-500/15 px-3 py-1 text-xs font-medium text-emerald-300">
          <span className="h-2 w-2 rounded-full bg-emerald-400" />
          {activeSlots > 0 ? "Encoding" : "Idle"}
        </span>
      );
    }
    if (node.status === "paused_courtesy") {
      const label = clusterPause.paused
        ? "Paused - Cluster"
        : node.manual_paused
        ? "Paused - Manual"
        : node.pause_reason?.toLowerCase().includes("system tray")
        ? "Paused - Tray"
        : "Paused - Courtesy";
      return (
        <span className="inline-flex items-center gap-1.5 rounded-full bg-amber-500/15 px-3 py-1 text-xs font-medium text-amber-300">
          <PauseCircle className="h-3.5 w-3.5" />
          {label}
        </span>
      );
    }
    return (
      <span className="inline-flex items-center gap-1.5 rounded-full bg-slate-800 px-3 py-1 text-xs font-medium text-slate-400">
        Offline
      </span>
    );
  };

  return (
    <div className="overflow-hidden rounded-2xl border border-slate-800/90 bg-slate-900/75">
      <div className="flex flex-wrap items-center justify-between gap-4 p-5">
        <div className="flex items-center gap-4">
          <div className="flex h-11 w-11 items-center justify-center rounded-xl bg-slate-800 text-slate-300">
            <Server className="h-5 w-5" />
          </div>
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="text-base font-semibold text-slate-100">{node.name}</h3>
              <span className="rounded bg-slate-800 px-2 py-0.5 font-mono text-[11px] text-slate-400">
                {node.os}/{node.arch}
              </span>
              {node.version && (
                <span className="rounded bg-slate-800/80 px-2 py-0.5 font-mono text-[11px] text-slate-400">
                  {node.version}
                </span>
              )}
              {node.in_docker && (
                <span className="rounded bg-sky-500/15 px-2 py-0.5 text-[10px] font-semibold text-sky-300">
                  Docker
                </span>
              )}
              {node.capabilities.nvenc && (
                <span className="rounded bg-emerald-500/15 px-2 py-0.5 text-[11px] font-semibold text-emerald-300">
                  NVENC
                </span>
              )}
              {node.capabilities.qsv && (
                <span className="rounded bg-sky-500/15 px-2 py-0.5 text-[11px] font-semibold text-sky-300">
                  QSV
                </span>
              )}
              {node.capabilities.cpu && (
                <span className="rounded bg-slate-700/70 px-2 py-0.5 text-[11px] font-semibold text-slate-200">
                  CPU
                </span>
              )}
            </div>
            <p className="mt-1 text-xs text-slate-400 tabular-nums">
              GPU Slots: {node.active_gpu ?? 0}/{node.capabilities.max_concurrent_gpu} · CPU Slots:{" "}
              {node.active_cpu ?? 0}/{node.capabilities.max_concurrent_cpu} · Last seen{" "}
              {formatRelativeTime(node.last_heartbeat)}
              {node.pause_reason && (
                <span className="ml-2 text-amber-300">({node.pause_reason})</span>
              )}
            </p>
            {node.storage && node.storage.total_bytes > 0 && (() => {
              const { free_bytes, total_bytes, scratch_used_bytes } = node.storage;
              const freePct = (free_bytes / total_bytes) * 100;
              const usedPct = Math.min(100, Math.max(0, 100 - freePct));
              const giB = 1024 * 1024 * 1024;
              const isCritical = free_bytes < 5 * giB || freePct < 5;
              const isWarning = !isCritical && (free_bytes < 20 * giB || freePct < 15);
              const barColor = isCritical
                ? "bg-rose-500"
                : isWarning
                ? "bg-amber-500"
                : "bg-emerald-500";
              return (
                <div className="mt-2 flex flex-wrap items-center gap-2.5 text-xs tabular-nums">
                  <span className="inline-flex items-center gap-1.5 text-slate-300">
                    <HardDrive className="h-3.5 w-3.5 text-slate-400" />
                    <span>
                      <strong className="font-medium text-slate-100">
                        {formatBytes(free_bytes)}
                      </strong>{" "}
                      free / {formatBytes(total_bytes)}
                    </span>
                    {scratch_used_bytes >= 1024 * 1024 && (
                      <span className="text-slate-400">
                        · {formatBytes(scratch_used_bytes)} active
                      </span>
                    )}
                  </span>
                  <div className="h-1.5 w-24 overflow-hidden rounded-full bg-slate-800">
                    <div
                      className={`h-full rounded-full transition-all ${barColor}`}
                      style={{ width: `${usedPct}%` }}
                    />
                  </div>
                  {(isCritical || isWarning) && (
                    <span
                      className={`rounded-full px-2 py-0.5 text-[10px] font-semibold ${
                        isCritical
                          ? "bg-rose-500/15 text-rose-300"
                          : "bg-amber-500/15 text-amber-300"
                      }`}
                    >
                      Low Space
                    </span>
                  )}
                </div>
              );
            })()}
          </div>
        </div>

        <div className="flex items-center gap-3">
          {node.updating && (
            <span className="inline-flex items-center gap-1 rounded-full bg-indigo-500/15 px-2.5 py-1 text-xs font-medium text-indigo-300">
              Updating...
            </span>
          )}
          {!node.updating && node.update_available && node.status !== "offline" && (
            node.in_docker ? (
              <span className="rounded-full bg-amber-500/15 px-2.5 py-1 text-xs font-medium text-amber-300">
                Image outdated
              </span>
            ) : (
              <button
                type="button"
                onClick={async () => {
                  await api.triggerNodeUpdate(node.id);
                  onSaved();
                }}
                className="inline-flex items-center gap-1 rounded-lg bg-emerald-600 px-2.5 py-1.5 text-xs font-semibold text-white hover:bg-emerald-500"
              >
                <ArrowUpCircle className="h-3.5 w-3.5" /> Update
              </button>
            )
          )}
          {statusBadge()}
          {node.status !== "offline" && (
            <button
              type="button"
              disabled={pausing || (clusterPause.paused && !node.manual_paused)}
              title={
                clusterPause.paused && !node.manual_paused
                  ? "Cluster is globally paused"
                  : node.manual_paused
                  ? "Resume this worker node"
                  : "Pause this worker node"
              }
              onClick={async () => {
                setPausing(true);
                try {
                  await api.setNodePause(node.id, !node.manual_paused);
                  onSaved();
                } finally {
                  setPausing(false);
                }
              }}
              className={`inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium transition disabled:opacity-50 ${
                node.manual_paused
                  ? "border-amber-500/40 bg-amber-500/15 text-amber-200 hover:bg-amber-500/25"
                  : "border-slate-700 bg-slate-800/80 text-slate-200 hover:bg-slate-800"
              }`}
            >
              {node.manual_paused ? (
                <>
                  <PlayCircle className="h-3.5 w-3.5 text-amber-300" /> Resume
                </>
              ) : (
                <>
                  <PauseCircle className="h-3.5 w-3.5 text-amber-400" /> Pause
                </>
              )}
            </button>
          )}
          <button
            type="button"
            onClick={() => {
              if (!expanded) syncFromProps();
              onToggle();
            }}
            className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800/80 px-3 py-1.5 text-xs font-medium text-slate-200 hover:bg-slate-800"
          >
            Configure
            {expanded ? <ChevronUp className="h-4 w-4" /> : <ChevronDown className="h-4 w-4" />}
          </button>
          {node.status === "offline" && (
            <button
              type="button"
              onClick={handleDelete}
              title="Delete offline node"
              className="rounded-lg border border-rose-500/30 bg-rose-500/10 p-1.5 text-rose-300 hover:bg-rose-500/20"
            >
              <Trash2 className="h-4 w-4" />
            </button>
          )}
        </div>
      </div>

      {expanded && (
        <div className="space-y-6 border-t border-slate-800 bg-slate-950/60 p-5">
          {/* Concurrency & Schedule */}
          <div className="grid grid-cols-1 gap-6 md:grid-cols-2">
            <div className="space-y-4 rounded-xl border border-slate-800 bg-slate-900/60 p-4">
              <h4 className="text-xs font-semibold tracking-wider text-slate-300 uppercase">
                Concurrency Limits
              </h4>
              <div className="grid grid-cols-2 gap-4">
                <div>
                  <label className="mb-1 block text-xs text-slate-400">Max GPU Slots</label>
                  <input
                    type="number"
                    min={0}
                    max={16}
                    value={caps.max_concurrent_gpu}
                    onChange={(e) =>
                      setCaps({ ...caps, max_concurrent_gpu: Number(e.target.value) || 0 })
                    }
                    className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 tabular-nums"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-xs text-slate-400">Max CPU Slots</label>
                  <input
                    type="number"
                    min={0}
                    max={16}
                    value={caps.max_concurrent_cpu}
                    onChange={(e) =>
                      setCaps({ ...caps, max_concurrent_cpu: Number(e.target.value) || 0 })
                    }
                    className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 tabular-nums"
                  />
                </div>
              </div>
              <label className="flex items-center gap-2.5 text-sm text-slate-300">
                <input
                  type="checkbox"
                  checked={rules.pause_when_fullscreen}
                  onChange={(e) =>
                    setRules({ ...rules, pause_when_fullscreen: e.target.checked })
                  }
                  className="h-4 w-4 rounded border-slate-600 bg-slate-950"
                />
                <span>Pause when fullscreen application is active (Windows)</span>
              </label>
            </div>

            <div className="space-y-4 rounded-xl border border-slate-800 bg-slate-900/60 p-4">
              <div className="flex items-center justify-between">
                <h4 className="text-xs font-semibold tracking-wider text-slate-300 uppercase">
                  Allowed Encoding Schedule
                </h4>
                <label className="flex items-center gap-2 text-xs text-slate-300">
                  <input
                    type="checkbox"
                    checked={rules.schedule_enabled}
                    onChange={(e) =>
                      setRules({ ...rules, schedule_enabled: e.target.checked })
                    }
                    className="h-4 w-4 rounded border-slate-600 bg-slate-950"
                  />
                  <span>Enable window</span>
                </label>
              </div>
              <div className="grid grid-cols-2 gap-4">
                <div>
                  <label className="mb-1 block text-xs text-slate-400">Start Hour (Local)</label>
                  <select
                    disabled={!rules.schedule_enabled}
                    value={rules.start_hour}
                    onChange={(e) =>
                      setRules({ ...rules, start_hour: Number(e.target.value) })
                    }
                    className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 disabled:opacity-40"
                  >
                    {Array.from({ length: 24 }, (_, h) => (
                      <option key={h} value={h}>
                        {String(h).padStart(2, "0")}:00
                      </option>
                    ))}
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-xs text-slate-400">End Hour (Local)</label>
                  <select
                    disabled={!rules.schedule_enabled}
                    value={rules.end_hour}
                    onChange={(e) =>
                      setRules({ ...rules, end_hour: Number(e.target.value) })
                    }
                    className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 disabled:opacity-40"
                  >
                    {Array.from({ length: 24 }, (_, h) => (
                      <option key={h} value={h}>
                        {String(h).padStart(2, "0")}:00
                      </option>
                    ))}
                  </select>
                </div>
              </div>
              <p className="text-xs text-slate-500">
                Cross-midnight supported (e.g. 22:00 → 07:00 allows overnight encoding and pauses during the day).
              </p>
            </div>
          </div>

          {/* Process Watchlist */}
          <div className="space-y-3 rounded-xl border border-slate-800 bg-slate-900/60 p-4">
            <h4 className="text-xs font-semibold tracking-wider text-slate-300 uppercase">
              Courtesy Process Watchlist (Case-insensitive substring match)
            </h4>
            <div className="flex flex-wrap gap-2">
              {rules.pause_on_processes.map((proc) => (
                <span
                  key={proc}
                  className="inline-flex items-center gap-1.5 rounded-full border border-amber-500/30 bg-amber-500/10 px-3 py-1 text-xs font-medium text-amber-200"
                >
                  {proc}
                  <button
                    type="button"
                    onClick={() => removeProcess(proc)}
                    className="text-amber-300/80 hover:text-amber-100"
                  >
                    <X className="h-3.5 w-3.5" />
                  </button>
                </span>
              ))}
              {rules.pause_on_processes.length === 0 && (
                <span className="text-xs text-slate-500">No processes added yet.</span>
              )}
            </div>
            <div className="flex flex-wrap gap-2">
              <input
                type="text"
                value={procInput}
                onChange={(e) => setProcInput(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter") {
                    e.preventDefault();
                    addProcess(procInput);
                  }
                }}
                placeholder="Add process name (e.g. cyberpunk)"
                className="min-w-[220px] flex-1 rounded-lg border border-slate-700 bg-slate-950 px-3 py-1.5 text-sm text-slate-100 placeholder-slate-500"
              />
              <button
                type="button"
                onClick={() => addProcess(procInput)}
                className="inline-flex items-center gap-1 rounded-lg border border-slate-700 bg-slate-800 px-3 py-1.5 text-xs font-medium text-slate-200 hover:bg-slate-700"
              >
                <Plus className="h-3.5 w-3.5" /> Add
              </button>
            </div>
            <div className="flex flex-wrap items-center gap-1.5 text-xs text-slate-400">
              <span>Quick add:</span>
              {PROCESS_PRESETS.map((preset) => (
                <button
                  key={preset}
                  type="button"
                  onClick={() => addProcess(preset)}
                  className="rounded border border-slate-700/80 bg-slate-950 px-2 py-0.5 text-[11px] text-slate-300 hover:border-indigo-500/50 hover:text-indigo-300"
                >
                  + {preset}
                </button>
              ))}
            </div>
          </div>

          {/* Local Path Mappings */}
          <div className="space-y-3 rounded-xl border border-slate-800 bg-slate-900/60 p-4">
            <div className="flex items-center justify-between">
              <div className="flex items-center gap-2">
                <FolderGit2 className="h-4 w-4 text-sky-400" />
                <h4 className="text-xs font-semibold tracking-wider text-slate-300 uppercase">
                  Optional Local Path Mappings (Skip HTTP Download on Shared Mounts)
                </h4>
              </div>
              <button
                type="button"
                onClick={() =>
                  setMappings([...mappings, { controller_prefix: "", node_prefix: "" }])
                }
                className="inline-flex items-center gap-1 rounded-lg border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs font-medium text-slate-200 hover:bg-slate-700"
              >
                <Plus className="h-3.5 w-3.5" /> Add Mapping
              </button>
            </div>
            {mappings.map((m, idx) => (
              <div key={idx} className="grid grid-cols-1 gap-2 sm:grid-cols-11">
                <input
                  type="text"
                  placeholder="Controller prefix (e.g. /media)"
                  value={m.controller_prefix}
                  onChange={(e) => {
                    const next = [...mappings];
                    next[idx] = { ...m, controller_prefix: e.target.value };
                    setMappings(next);
                  }}
                  className="rounded-lg border border-slate-700 bg-slate-950 px-3 py-1.5 font-mono text-xs text-slate-100 sm:col-span-5"
                />
                <input
                  type="text"
                  placeholder="Node path (e.g. Z:\media)"
                  value={m.node_prefix}
                  onChange={(e) => {
                    const next = [...mappings];
                    next[idx] = { ...m, node_prefix: e.target.value };
                    setMappings(next);
                  }}
                  className="rounded-lg border border-slate-700 bg-slate-950 px-3 py-1.5 font-mono text-xs text-slate-100 sm:col-span-5"
                />
                <button
                  type="button"
                  onClick={() => setMappings(mappings.filter((_, i) => i !== idx))}
                  className="flex items-center justify-center rounded-lg border border-slate-700 bg-slate-900 p-1.5 text-slate-400 hover:text-rose-400"
                >
                  <Trash2 className="h-4 w-4" />
                </button>
              </div>
            ))}
          </div>

          <div className="flex items-center justify-between">
            <span className="text-xs text-emerald-400">{msg}</span>
            <button
              type="button"
              disabled={saving}
              onClick={handleSave}
              className="inline-flex items-center gap-2 rounded-lg bg-indigo-600 px-4 py-2 text-sm font-medium text-white transition hover:bg-indigo-500 disabled:opacity-50"
            >
              <Save className="h-4 w-4" />
              {saving ? "Saving..." : "Save Configuration"}
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
