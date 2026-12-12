import type {
  BrowseFSResponse,
  Capabilities,
  ClusterPauseState,
  ClusterSettings,
  CourtesyRules,
  DashboardStats,
  Job,
  Library,
  Node,
  NodeRoutingRules,
  PathMapping,
  PendingPair,
  PerformanceReport,
  QueueSortOrder,
  ReportRange,
  UpdateStatus,
} from "./types";

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    credentials: "same-origin",
    ...init,
    headers: {
      "Content-Type": "application/json",
      ...(init?.headers ?? {}),
    },
  });
  if (!res.ok) {
    let msg = `HTTP ${res.status}`;
    try {
      const data = await res.json();
      if (data?.error) msg = data.error;
    } catch {
      // ignore non-json
    }
    throw new Error(msg);
  }
  if (res.status === 204) {
    return undefined as T;
  }
  return res.json() as Promise<T>;
}

export const api = {
  authStatus: () =>
    request<{ auth_enabled: boolean; authenticated: boolean }>("/api/auth/status"),
  login: (password: string) =>
    request<{ authenticated: boolean }>("/api/auth/login", {
      method: "POST",
      body: JSON.stringify({ password }),
    }),
  logout: () => request<{ authenticated: boolean }>("/api/auth/logout", { method: "POST" }),
  getSettings: () => request<ClusterSettings>("/api/settings"),
  browseFS: (path?: string) => {
    const qs = path ? `?path=${encodeURIComponent(path)}` : "";
    return request<BrowseFSResponse>(`/api/fs/browse${qs}`);
  },
  listPendingPairs: () => request<PendingPair[]>("/api/pair/pending"),
  approvePair: (id: string) =>
    request<{ approved: boolean; pair_id: string }>(`/api/pair/${encodeURIComponent(id)}/approve`, {
      method: "POST",
    }),
  rejectPair: (id: string) =>
    request<{ rejected: boolean; pair_id: string }>(`/api/pair/${encodeURIComponent(id)}/reject`, {
      method: "POST",
    }),
  getStats: () => request<DashboardStats>("/api/stats"),

  listLibraries: () => request<Library[]>("/api/libraries"),
  createLibrary: (lib: Omit<Library, "id" | "created_at" | "updated_at">) =>
    request<Library>("/api/libraries", { method: "POST", body: JSON.stringify(lib) }),
  updateLibrary: (id: number, lib: Omit<Library, "id" | "created_at" | "updated_at">) =>
    request<Library>(`/api/libraries/${id}`, { method: "PUT", body: JSON.stringify(lib) }),
  deleteLibrary: (id: number) =>
    request<{ deleted: boolean }>(`/api/libraries/${id}`, { method: "DELETE" }),
  scanLibrary: (id: number) =>
    request<{ scanning: boolean }>(`/api/libraries/${id}/scan`, { method: "POST" }),
  scanAll: () => request<{ scanning: boolean }>("/api/scan", { method: "POST" }),

  listNodes: () => request<Node[]>("/api/nodes"),
  updateNode: (
    id: string,
    payload: {
      capabilities: Capabilities;
      courtesy_rules: CourtesyRules;
      path_mappings: PathMapping[];
      routing_rules: NodeRoutingRules;
    }
  ) =>
    request<Node>(`/api/nodes/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(payload),
    }),
  deleteNode: (id: string) =>
    request<{ deleted: boolean }>(`/api/nodes/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),
  triggerNodeUpdate: (id: string) =>
    request<{ updating: boolean }>(`/api/nodes/${encodeURIComponent(id)}/update`, {
      method: "POST",
    }),
  setNodePause: (id: string, paused: boolean) =>
    request<Node>(`/api/nodes/${encodeURIComponent(id)}/pause`, {
      method: "POST",
      body: JSON.stringify({ paused }),
    }),

  getClusterPause: () => request<ClusterPauseState>("/api/cluster/pause"),
  setClusterPause: (paused: boolean, durationMinutes = 0) =>
    request<ClusterPauseState>("/api/cluster/pause", {
      method: "PUT",
      body: JSON.stringify({ paused, duration_minutes: durationMinutes }),
    }),
  getQueueOrder: () => request<{ order: QueueSortOrder }>("/api/queue/order"),
  setQueueOrder: (order: QueueSortOrder) =>
    request<{ order: QueueSortOrder }>("/api/queue/order", {
      method: "PUT",
      body: JSON.stringify({ order }),
    }),

  getUpdates: () => request<UpdateStatus>("/api/updates"),
  checkUpdates: () => request<UpdateStatus>("/api/updates/check", { method: "POST" }),
  setUpdateSettings: (autoUpdateNodes: boolean) =>
    request<UpdateStatus>("/api/updates/settings", {
      method: "PUT",
      body: JSON.stringify({ auto_update_nodes: autoUpdateNodes }),
    }),
  updateController: () =>
    request<{ restarting: boolean }>("/api/updates/controller", { method: "POST" }),
  updateAllNodes: () =>
    request<{ triggered: number }>("/api/updates/nodes", { method: "POST" }),

  listJobs: (params: {
    status?: string;
    library_id?: number;
    search?: string;
    limit?: number;
    offset?: number;
  }) => {
    const qs = new URLSearchParams();
    if (params.status) qs.set("status", params.status);
    if (params.library_id) qs.set("library_id", String(params.library_id));
    if (params.search) qs.set("search", params.search);
    if (params.limit) qs.set("limit", String(params.limit));
    if (params.offset) qs.set("offset", String(params.offset));
    return request<{ jobs: Job[]; total: number }>(`/api/jobs?${qs.toString()}`);
  },
  retryJob: (id: number) => request<Job>(`/api/jobs/${id}/retry`, { method: "POST" }),
  overrideSkipJob: (id: number) =>
    request<Job>(`/api/jobs/${id}/override-skip`, { method: "POST" }),
  deleteJob: (id: number) =>
    request<{ deleted: boolean }>(`/api/jobs/${id}`, { method: "DELETE" }),

  getPerformanceReport: (params: {
    range: ReportRange;
    node_id?: string;
    library_id?: number;
  }) => {
    const qs = new URLSearchParams();
    qs.set("range", params.range);
    if (params.node_id) qs.set("node_id", params.node_id);
    if (params.library_id) qs.set("library_id", String(params.library_id));
    return request<PerformanceReport>(`/api/reports/performance?${qs.toString()}`);
  },
  exportPerformanceReportURL: (params: {
    range: ReportRange;
    node_id?: string;
    library_id?: number;
  }) => {
    const qs = new URLSearchParams();
    qs.set("range", params.range);
    if (params.node_id) qs.set("node_id", params.node_id);
    if (params.library_id) qs.set("library_id", String(params.library_id));
    return `/api/reports/export.csv?${qs.toString()}`;
  },
};

export function uiWebSocketURL(): string {
  const proto = window.location.protocol === "https:" ? "wss:" : "ws:";
  return `${proto}//${window.location.host}/ws/ui`;
}

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB", "PB"];
  const idx = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const val = bytes / Math.pow(1024, idx);
  return `${val >= 100 || idx === 0 ? val.toFixed(0) : val.toFixed(idx >= 3 ? 2 : 1)} ${units[idx]}`;
}

export function formatSpeed(bytesPerSec: number): string {
  if (!bytesPerSec || bytesPerSec <= 0) return "—";
  return `${formatBytes(bytesPerSec)}/s`;
}

export function formatDuration(sec: number): string {
  if (!sec || sec <= 0) return "0s";
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = Math.floor(sec % 60);
  if (h > 0) return `${h}h ${m}m`;
  if (m > 0) return `${m}m ${s}s`;
  return `${s}s`;
}

export function formatRelativeTime(iso: string): string {
  if (!iso) return "never";
  const diffSec = Math.max(0, Math.floor((Date.now() - new Date(iso).getTime()) / 1000));
  if (diffSec < 10) return "just now";
  if (diffSec < 60) return `${diffSec}s ago`;
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}m ago`;
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}h ago`;
  return `${Math.floor(diffSec / 86400)}d ago`;
}
