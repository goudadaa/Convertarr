import { useCallback, useEffect, useState } from "react";
import {
  ArrowUpCircle,
  BarChart3,
  Check,
  Film,
  FolderOpen,
  LayoutDashboard,
  ListChecks,
  LogOut,
  PauseCircle,
  PlayCircle,
  Plus,
  Radio,
  RefreshCw,
  Server,
  Wifi,
  WifiOff,
  X,
} from "lucide-react";
import { api, uiWebSocketURL } from "./api";
import { AddNodeModal } from "./components/AddNodeModal";
import { DashboardView } from "./components/DashboardView";
import { JobsView } from "./components/JobsView";
import { LibrariesView } from "./components/LibrariesView";
import { LoginScreen } from "./components/LoginScreen";
import { NodesView } from "./components/NodesView";
import { ReportsView } from "./components/ReportsView";
import type {
  ClusterPauseState,
  ClusterSettings,
  DashboardStats,
  Job,
  Library,
  Node,
  PendingPair,
  QueueSortOrder,
  ScanStatusEvent,
  UIWSMessage,
  UpdateStatus,
} from "./types";

type Tab = "dashboard" | "nodes" | "libraries" | "jobs" | "reports";

const EMPTY_STATS: DashboardStats = {
  total_source_bytes_completed: 0,
  total_output_bytes_completed: 0,
  total_saved_bytes: 0,
  overall_savings_percent: 0,
  pending_count: 0,
  active_count: 0,
  completed_count: 0,
  skipped_count: 0,
  failed_count: 0,
  total_jobs: 0,
  aggregate_fps: 0,
  online_nodes: 0,
  paused_nodes: 0,
  offline_nodes: 0,
};

const ACTIVE_STATUSES = new Set([
  "assigned",
  "transferring",
  "staged",
  "encoding",
  "verifying",
  "uploading",
]);

export function App() {
  const [authState, setAuthState] = useState<{
    checked: boolean;
    authEnabled: boolean;
    authenticated: boolean;
  }>({ checked: false, authEnabled: false, authenticated: false });

  const [tab, setTab] = useState<Tab>("dashboard");
  const [wsConnected, setWsConnected] = useState(false);
  const [stats, setStats] = useState<DashboardStats>(EMPTY_STATS);
  const [activeJobs, setActiveJobs] = useState<Job[]>([]);
  const [nodes, setNodes] = useState<Node[]>([]);
  const [libraries, setLibraries] = useState<Library[]>([]);
  const [scanStatus, setScanStatus] = useState<Record<number, ScanStatusEvent>>({});
  const [wsRevision, setWsRevision] = useState(0);
  const [lastJobUpdate, setLastJobUpdate] = useState<Job | null>(null);
  const [settings, setSettings] = useState<ClusterSettings | null>(null);
  const [clusterPause, setClusterPause] = useState<ClusterPauseState>({ paused: false });
  const [queueOrder, setQueueOrder] = useState<QueueSortOrder>("fifo");
  const [pauseBusy, setPauseBusy] = useState(false);
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [updateStatus, setUpdateStatus] = useState<UpdateStatus | null>(null);
  const [checkingUpdates, setCheckingUpdates] = useState(false);
  const [updateError, setUpdateError] = useState("");
  const [pendingPairs, setPendingPairs] = useState<PendingPair[]>([]);
  const [addNodeOpen, setAddNodeOpen] = useState(false);

  const checkAuth = useCallback(async () => {
    try {
      const res = await api.authStatus();
      setAuthState({
        checked: true,
        authEnabled: res.auth_enabled,
        authenticated: res.authenticated,
      });
    } catch {
      setAuthState({ checked: true, authEnabled: false, authenticated: true });
    }
  }, []);

  useEffect(() => {
    checkAuth();
  }, [checkAuth]);

  const loadInitialData = useCallback(async () => {
    try {
      const [s, n, l, cfg, pairs, upd, cp, qo] = await Promise.all([
        api.getStats(),
        api.listNodes(),
        api.listLibraries(),
        api.getSettings(),
        api.listPendingPairs(),
        api.getUpdates(),
        api.getClusterPause(),
        api.getQueueOrder(),
      ]);
      setStats(s);
      setNodes(n);
      setLibraries(l);
      setSettings(cfg);
      setPendingPairs(pairs);
      setUpdateStatus(upd);
      setClusterPause(cp);
      if (qo?.order) setQueueOrder(qo.order);
    } catch {
      // handled by auth/WS
    }
  }, []);

  useEffect(() => {
    if (!clusterPause.paused || !clusterPause.resume_at) return;
    setNowMs(Date.now());
    const id = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, [clusterPause.paused, clusterPause.resume_at]);

  const handleSetClusterPause = async (paused: boolean, durationMinutes = 0) => {
    setPauseBusy(true);
    try {
      const next = await api.setClusterPause(paused, durationMinutes);
      setClusterPause(next);
    } finally {
      setPauseBusy(false);
    }
  };

  const formatRemaining = (resumeAt?: string) => {
    if (!resumeAt) return "";
    const diffSec = Math.max(0, Math.floor((new Date(resumeAt).getTime() - nowMs) / 1000));
    if (diffSec >= 3600) {
      const h = Math.floor(diffSec / 3600);
      const m = Math.floor((diffSec % 3600) / 60);
      return `${h}h ${m}m`;
    }
    if (diffSec >= 60) {
      const m = Math.floor(diffSec / 60);
      const s = diffSec % 60;
      return `${m}m ${String(s).padStart(2, "0")}s`;
    }
    return `${diffSec}s`;
  };

  useEffect(() => {
    if (!authState.checked || !authState.authenticated) return;
    loadInitialData();
  }, [authState.checked, authState.authenticated, loadInitialData]);

  useEffect(() => {
    if (!authState.checked || !authState.authenticated) return;

    let closed = false;
    let ws: WebSocket | null = null;
    let retryTimer: number | undefined;

    const connect = () => {
      if (closed) return;
      ws = new WebSocket(uiWebSocketURL());

      ws.onopen = () => setWsConnected(true);
      ws.onclose = () => {
        setWsConnected(false);
        if (!closed) {
          retryTimer = window.setTimeout(connect, 2000);
        }
      };
      ws.onmessage = (ev) => {
        try {
          const msg = JSON.parse(ev.data) as UIWSMessage;
          switch (msg.type) {
            case "snapshot":
              if (msg.stats) setStats(msg.stats);
              if (msg.active_jobs) {
                setActiveJobs([...msg.active_jobs].sort((a, b) => a.id - b.id));
              }
              if (msg.nodes) {
                setNodes(
                  [...msg.nodes].sort(
                    (a, b) => a.name.localeCompare(b.name) || a.id.localeCompare(b.id)
                  )
                );
              }
              if (msg.pending_pairs) setPendingPairs(msg.pending_pairs);
              if (msg.cluster_pause) setClusterPause(msg.cluster_pause);
              if (msg.queue_sort_order) setQueueOrder(msg.queue_sort_order);
              break;
            case "pair_request":
              if (msg.pair) {
                const pair = msg.pair;
                setPendingPairs((prev) => {
                  const filtered = prev.filter((p) => p.id !== pair.id);
                  return [pair, ...filtered];
                });
              }
              break;
            case "pair_resolved":
              if (msg.pair_id) {
                setPendingPairs((prev) => prev.filter((p) => p.id !== msg.pair_id));
              }
              break;
            case "stats_update":
              if (msg.stats) setStats(msg.stats);
              break;
            case "node_update":
              if (msg.node) {
                const updated = msg.node;
                setNodes((prev) => {
                  const idx = prev.findIndex((n) => n.id === updated.id);
                  if (idx === -1) {
                    return [...prev, updated].sort(
                      (a, b) => a.name.localeCompare(b.name) || a.id.localeCompare(b.id)
                    );
                  }
                  const next = [...prev];
                  next[idx] = updated;
                  return next;
                });
              }
              break;
            case "node_deleted":
              if (msg.node_id) {
                setNodes((prev) => prev.filter((n) => n.id !== msg.node_id));
              }
              break;
            case "job_update":
              if (msg.job) {
                const updated = msg.job;
                setActiveJobs((prev) => {
                  const idx = prev.findIndex((j) => j.id === updated.id);
                  if (ACTIVE_STATUSES.has(updated.status)) {
                    if (idx !== -1) {
                      const next = [...prev];
                      next[idx] = updated;
                      return next;
                    }
                    return [...prev, updated].sort((a, b) => a.id - b.id);
                  }
                  if (idx === -1) return prev;
                  return prev.filter((j) => j.id !== updated.id);
                });
                setLastJobUpdate(updated);
              }
              break;
            case "job_deleted":
              if (msg.job_id) {
                setActiveJobs((prev) => prev.filter((j) => j.id !== msg.job_id));
                setWsRevision((r) => r + 1);
              }
              break;
            case "scan_status":
              if (msg.scan_status) {
                const s = msg.scan_status;
                setScanStatus((prev) => ({ ...prev, [s.library_id]: s }));
                if (!s.scanning) {
                  setWsRevision((r) => r + 1);
                }
              }
              break;
            case "update_status":
              if (msg.update_status) {
                setUpdateStatus(msg.update_status);
              }
              break;
            case "cluster_pause":
              if (msg.cluster_pause) {
                setClusterPause(msg.cluster_pause);
              }
              break;
            case "queue_order":
              if (msg.queue_sort_order) {
                setQueueOrder(msg.queue_sort_order);
                setWsRevision((r) => r + 1);
              }
              break;
          }
        } catch {
          // ignore malformed event
        }
      };
    };

    connect();
    return () => {
      closed = true;
      if (retryTimer) window.clearTimeout(retryTimer);
      ws?.close();
    };
  }, [authState.checked, authState.authenticated]);

  if (!authState.checked) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-slate-950 text-sm text-slate-400">
        Connecting to Convertarr...
      </div>
    );
  }

  if (authState.authEnabled && !authState.authenticated) {
    return <LoginScreen onSuccess={checkAuth} />;
  }

  const anyScanning = Object.values(scanStatus).some((s) => s.scanning);

  const navItems: { id: Tab; label: string; icon: typeof LayoutDashboard; badge?: number }[] = [
    { id: "dashboard", label: "Dashboard", icon: LayoutDashboard },
    { id: "nodes", label: "Nodes", icon: Server, badge: nodes.length },
    { id: "libraries", label: "Libraries", icon: FolderOpen, badge: libraries.length },
    { id: "jobs", label: "Jobs & History", icon: ListChecks, badge: stats.pending_count + stats.active_count },
    { id: "reports", label: "Reports", icon: BarChart3 },
  ];

  const handleLogout = async () => {
    await api.logout();
    checkAuth();
  };

  return (
    <div className="flex min-h-screen flex-col bg-slate-950 text-slate-100 md:flex-row">
      {/* Sidebar */}
      <aside className="flex w-full flex-col justify-between border-b border-slate-800/80 bg-slate-900/60 p-4 md:w-64 md:shrink-0 md:border-r md:border-b-0">
        <div className="space-y-6">
          <div className="flex items-center justify-between">
            <div className="flex items-center gap-2.5">
              <div className="flex h-9 w-9 items-center justify-center rounded-xl bg-indigo-500/20 text-indigo-400 ring-1 ring-indigo-500/30">
                <Film className="h-5 w-5" />
              </div>
              <div>
                <h1 className="text-base font-bold tracking-tight text-slate-100">Convertarr</h1>
                <p className="text-[11px] text-slate-400">H.265 Cluster</p>
              </div>
            </div>
            <span
              title={wsConnected ? "Live telemetry connected" : "Reconnecting..."}
              className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[10px] font-medium ${
                wsConnected
                  ? "bg-emerald-500/15 text-emerald-300"
                  : "bg-amber-500/15 text-amber-300"
              }`}
            >
              {wsConnected ? <Wifi className="h-3 w-3" /> : <WifiOff className="h-3 w-3" />}
              {wsConnected ? "Live" : "Sync"}
            </span>
          </div>

          <nav className="flex flex-row gap-1 overflow-x-auto md:flex-col">
            {navItems.map((item) => {
              const Icon = item.icon;
              const active = tab === item.id;
              return (
                <button
                  key={item.id}
                  type="button"
                  onClick={() => setTab(item.id)}
                  className={`flex items-center justify-between gap-2 rounded-xl px-3 py-2.5 text-sm font-medium whitespace-nowrap transition ${
                    active
                      ? "bg-indigo-600/20 text-indigo-300 ring-1 ring-indigo-500/30"
                      : "text-slate-400 hover:bg-slate-800/60 hover:text-slate-200"
                  }`}
                >
                  <span className="flex items-center gap-2.5">
                    <Icon className="h-4 w-4" />
                    {item.label}
                  </span>
                  {item.badge !== undefined && item.badge > 0 && (
                    <span className="tabular-nums rounded-full bg-slate-800 px-2 py-0.5 text-[11px] text-slate-300">
                      {item.badge}
                    </span>
                  )}
                </button>
              );
            })}
          </nav>
        </div>

        <div className="mt-4 flex flex-col gap-2 md:mt-0">
          {clusterPause.paused ? (
            <div className="rounded-xl border border-amber-500/35 bg-amber-500/10 p-2.5 text-xs text-amber-200">
              <div className="flex items-center justify-between gap-2 font-semibold">
                <span className="inline-flex items-center gap-1.5">
                  <PauseCircle className="h-3.5 w-3.5 text-amber-400" />
                  Cluster Paused
                </span>
                <span className="tabular-nums text-[11px] font-medium text-amber-300">
                  {clusterPause.resume_at ? formatRemaining(clusterPause.resume_at) : "Indefinite"}
                </span>
              </div>
              <button
                type="button"
                disabled={pauseBusy}
                onClick={() => handleSetClusterPause(false)}
                className="mt-2 inline-flex w-full items-center justify-center gap-1.5 rounded-lg bg-amber-500 px-2.5 py-1.5 text-xs font-semibold text-slate-950 transition hover:bg-amber-400 disabled:opacity-50"
              >
                <PlayCircle className="h-3.5 w-3.5" /> Resume Cluster
              </button>
            </div>
          ) : (
            <div className="space-y-1.5">
              <button
                type="button"
                disabled={pauseBusy}
                onClick={() => handleSetClusterPause(true, 0)}
                className="inline-flex w-full items-center justify-center gap-2 rounded-xl border border-amber-500/35 bg-amber-500/10 px-3 py-2 text-xs font-medium text-amber-200 transition hover:bg-amber-500/20 disabled:opacity-50"
              >
                <PauseCircle className="h-3.5 w-3.5 text-amber-400" /> Pause Cluster
              </button>
              <div className="grid grid-cols-3 gap-1.5">
                {[
                  { label: "1h", mins: 60 },
                  { label: "4h", mins: 240 },
                  { label: "8h", mins: 480 },
                ].map((opt) => (
                  <button
                    key={opt.mins}
                    type="button"
                    disabled={pauseBusy}
                    onClick={() => handleSetClusterPause(true, opt.mins)}
                    title={`Pause all cluster work for ${opt.label}`}
                    className="rounded-lg border border-slate-800 bg-slate-950/70 px-2 py-1 text-[11px] font-medium text-slate-400 transition hover:border-amber-500/40 hover:text-amber-200 disabled:opacity-50"
                  >
                    {opt.label}
                  </button>
                ))}
              </div>
            </div>
          )}
          <div className="flex flex-row gap-2 md:flex-col">
          <button
            type="button"
            onClick={() => api.scanAll()}
            disabled={anyScanning}
            className="inline-flex flex-1 items-center justify-center gap-2 rounded-xl border border-slate-700 bg-slate-800/80 px-3 py-2 text-xs font-medium text-slate-200 transition hover:bg-slate-800 disabled:opacity-50"
          >
            <RefreshCw className={`h-3.5 w-3.5 ${anyScanning ? "animate-spin" : ""}`} />
            {anyScanning ? "Scanning..." : "Scan All Libraries"}
          </button>
          <button
            type="button"
            onClick={() => setAddNodeOpen(true)}
            className="inline-flex flex-1 items-center justify-center gap-2 rounded-xl bg-indigo-600 px-3 py-2 text-xs font-medium text-white transition hover:bg-indigo-500"
          >
            <Plus className="h-3.5 w-3.5" /> Add Worker Node
          </button>
          </div>
          {authState.authEnabled && (
            <button
              type="button"
              onClick={handleLogout}
              className="inline-flex items-center justify-center gap-2 rounded-xl border border-slate-800 px-3 py-2 text-xs text-slate-400 hover:bg-slate-800 hover:text-slate-200"
            >
              <LogOut className="h-3.5 w-3.5" /> Sign Out
            </button>
          )}
          <div className="hidden items-center justify-between border-t border-slate-800/80 pt-3 text-[11px] text-slate-500 md:flex">
            <span className="truncate font-mono" title={updateStatus?.commit || ""}>
              {updateStatus?.current_version || "dev"}
              {updateStatus?.in_docker ? " (Docker)" : ""}
            </span>
            <button
              type="button"
              disabled={checkingUpdates}
              onClick={async () => {
                setCheckingUpdates(true);
                setUpdateError("");
                try {
                  setUpdateStatus(await api.checkUpdates());
                } catch (err) {
                  setUpdateError(err instanceof Error ? err.message : "Update check failed");
                } finally {
                  setCheckingUpdates(false);
                }
              }}
              title="Check GitHub Releases for updates"
              className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-slate-400 hover:bg-slate-800 hover:text-slate-200"
            >
              <RefreshCw className={`h-3 w-3 ${checkingUpdates ? "animate-spin" : ""}`} />
              Check
            </button>
          </div>
          {updateStatus?.update_available && (
            <div className="rounded-xl border border-emerald-500/30 bg-emerald-500/10 p-2.5 text-[11px] text-emerald-200">
              <div className="flex items-center justify-between font-semibold">
                <span className="inline-flex items-center gap-1">
                  <ArrowUpCircle className="h-3.5 w-3.5" /> {updateStatus.latest_version} available
                </span>
                {updateStatus.release_url && (
                  <a
                    href={updateStatus.release_url}
                    target="_blank"
                    rel="noreferrer"
                    className="underline hover:text-white"
                  >
                    Notes
                  </a>
                )}
              </div>
              {updateStatus.in_docker ? (
                <p className="mt-1 text-slate-300">
                  Pull latest GHCR image or enable Watchtower to update.
                </p>
              ) : (
                <button
                  type="button"
                  disabled={updateStatus.controller_updating}
                  onClick={async () => {
                    setUpdateError("");
                    try {
                      await api.updateController();
                    } catch (err) {
                      setUpdateError(err instanceof Error ? err.message : "Update failed");
                    }
                  }}
                  className="mt-2 w-full rounded-lg bg-emerald-600 px-2.5 py-1.5 font-semibold text-white hover:bg-emerald-500 disabled:opacity-50"
                >
                  {updateStatus.controller_updating ? "Updating & Restarting..." : "Update Controller Now"}
                </button>
              )}
              {updateError && <p className="mt-1 text-rose-300">{updateError}</p>}
            </div>
          )}
        </div>
      </aside>

      {/* Main Content */}
      <main className="flex-1 overflow-y-auto p-5 md:p-8">
        <div className="mx-auto max-w-7xl space-y-6">
          {clusterPause.paused && (
            <div
              role="status"
              className="flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-amber-500/40 bg-amber-500/10 px-5 py-3.5 shadow-lg"
            >
              <div className="flex items-center gap-3.5">
                <div className="flex h-10 w-10 items-center justify-center rounded-xl bg-amber-500/20 text-amber-300">
                  <PauseCircle className="h-5 w-5" />
                </div>
                <div>
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-sm font-semibold text-amber-100">
                      Cluster Transcoding Paused
                    </span>
                    {clusterPause.resume_at && (
                      <span className="tabular-nums rounded-full bg-amber-500/20 px-2.5 py-0.5 text-[11px] font-medium text-amber-200">
                        Auto-resumes in {formatRemaining(clusterPause.resume_at)} (at{" "}
                        {new Date(clusterPause.resume_at).toLocaleTimeString([], {
                          hour: "2-digit",
                          minute: "2-digit",
                        })}
                        )
                      </span>
                    )}
                  </div>
                  <p className="mt-0.5 text-xs text-amber-200/80">
                    Active encodes are suspended in place and workers are stopped from claiming new jobs. Library scanning remains active.
                  </p>
                </div>
              </div>
              <button
                type="button"
                disabled={pauseBusy}
                onClick={() => handleSetClusterPause(false)}
                className="inline-flex items-center gap-1.5 rounded-lg bg-amber-500 px-3.5 py-1.5 text-xs font-semibold text-slate-950 transition hover:bg-amber-400 disabled:opacity-50"
              >
                <PlayCircle className="h-4 w-4" /> Resume Now
              </button>
            </div>
          )}

          {pendingPairs.length > 0 && (
            <div className="space-y-2.5">
              {pendingPairs.map((pair) => (
                <div
                  key={pair.id}
                  className="flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-indigo-500/40 bg-indigo-500/10 px-5 py-3.5 shadow-lg"
                >
                  <div className="flex items-center gap-3.5">
                    <div className="flex h-10 w-10 items-center justify-center rounded-xl bg-indigo-500/20 text-indigo-300">
                      <Radio className="h-5 w-5 animate-pulse" />
                    </div>
                    <div>
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="text-sm font-semibold text-slate-100">
                          New Worker Node Waiting to Pair: {pair.name}
                        </span>
                        <span className="rounded bg-slate-800 px-2 py-0.5 font-mono text-[11px] text-slate-300">
                          {pair.os}/{pair.arch}
                        </span>
                        {pair.capabilities.nvenc && (
                          <span className="rounded bg-emerald-500/20 px-1.5 py-0.5 text-[10px] font-semibold text-emerald-300">
                            NVENC
                          </span>
                        )}
                        {pair.capabilities.qsv && (
                          <span className="rounded bg-sky-500/20 px-1.5 py-0.5 text-[10px] font-semibold text-sky-300">
                            QSV
                          </span>
                        )}
                        {pair.capabilities.cpu && (
                          <span className="rounded bg-slate-700 px-1.5 py-0.5 text-[10px] font-semibold text-slate-200">
                            CPU
                          </span>
                        )}
                      </div>
                      <p className="mt-0.5 text-xs text-slate-300">
                        Verification code:{" "}
                        <code className="rounded bg-slate-900 px-1.5 py-0.5 font-mono font-bold text-indigo-300">
                          {pair.code}
                        </code>{" "}
                        <span className="ml-2 text-slate-400">({pair.remote_addr})</span>
                      </p>
                    </div>
                  </div>
                  <div className="flex items-center gap-2">
                    <button
                      type="button"
                      onClick={async () => {
                        await api.rejectPair(pair.id);
                        setPendingPairs((prev) => prev.filter((p) => p.id !== pair.id));
                      }}
                      className="inline-flex items-center gap-1 rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5 text-xs font-medium text-slate-300 hover:bg-slate-800"
                    >
                      <X className="h-3.5 w-3.5" /> Reject
                    </button>
                    <button
                      type="button"
                      onClick={async () => {
                        await api.approvePair(pair.id);
                        setPendingPairs((prev) => prev.filter((p) => p.id !== pair.id));
                      }}
                      className="inline-flex items-center gap-1 rounded-lg bg-emerald-600 px-3.5 py-1.5 text-xs font-semibold text-white hover:bg-emerald-500"
                    >
                      <Check className="h-3.5 w-3.5" /> Approve Node
                    </button>
                  </div>
                </div>
              ))}
            </div>
          )}

          {tab === "dashboard" && (
            <DashboardView
              stats={stats}
              activeJobs={activeJobs}
              nodes={nodes}
              onNavigate={(next) => setTab(next)}
            />
          )}
          {tab === "nodes" && (
            <NodesView
              nodes={nodes}
              libraries={libraries}
              updateStatus={updateStatus}
              clusterPause={clusterPause}
              onRefresh={loadInitialData}
              onUpdateStatusChange={setUpdateStatus}
            />
          )}
          {tab === "libraries" && (
            <LibrariesView
              libraries={libraries}
              nodes={nodes}
              scanStatus={scanStatus}
              onRefresh={loadInitialData}
            />
          )}
          {tab === "jobs" && (
            <JobsView
              libraries={libraries}
              wsRevision={wsRevision}
              lastJobUpdate={lastJobUpdate}
              queueOrder={queueOrder}
              onQueueOrderChange={setQueueOrder}
            />
          )}
          {tab === "reports" && <ReportsView nodes={nodes} libraries={libraries} />}
        </div>
      </main>

      <AddNodeModal open={addNodeOpen} onClose={() => setAddNodeOpen(false)} settings={settings} />
    </div>
  );
}
export default App;
