import { useCallback, useEffect, useState } from "react";
import { ArrowUp, Check, Folder, HardDrive, Loader2 } from "lucide-react";
import { api } from "../api";
import type { BrowseFSResponse } from "../types";
import { Modal } from "./Modal";

interface FolderBrowserModalProps {
  open: boolean;
  initialPath: string;
  onClose: () => void;
  onSelect: (path: string) => void;
}

export function FolderBrowserModal({
  open,
  initialPath,
  onClose,
  onSelect,
}: FolderBrowserModalProps) {
  const [data, setData] = useState<BrowseFSResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");

  const loadPath = useCallback(async (path: string, allowFallback = false) => {
    setLoading(true);
    setError("");
    try {
      const res = await api.browseFS(path);
      setData(res);
    } catch (err) {
      if (allowFallback && path !== "") {
        try {
          const rootRes = await api.browseFS("");
          setData(rootRes);
          setLoading(false);
          return;
        } catch {
          // fall through to show error
        }
      }
      setError(err instanceof Error ? err.message : "Failed to browse folder");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!open) return;
    loadPath(initialPath.trim(), true);
  }, [open, initialPath, loadPath]);

  return (
    <Modal
      open={open}
      onClose={onClose}
      lightDismiss
      title="Select Folder on Controller"
      maxWidthClass="w-full max-w-xl"
    >
      <div className="space-y-3 text-sm">
        {/* Toolbar */}
        <div className="flex items-center gap-2">
          <button
            type="button"
            disabled={loading || !data || (data.is_root && data.current_path === "")}
            onClick={() => loadPath(data?.parent_path ?? "")}
            title="Go up one folder"
            className="inline-flex items-center gap-1 rounded-lg border border-slate-700 bg-slate-800 px-2.5 py-1.5 text-xs font-medium text-slate-200 hover:bg-slate-700 disabled:opacity-40"
          >
            <ArrowUp className="h-3.5 w-3.5" /> Up
          </button>
          <button
            type="button"
            disabled={loading}
            onClick={() => loadPath("")}
            title="Drives / Root"
            className="inline-flex items-center gap-1 rounded-lg border border-slate-700 bg-slate-800 px-2.5 py-1.5 text-xs font-medium text-slate-200 hover:bg-slate-700 disabled:opacity-40"
          >
            <HardDrive className="h-3.5 w-3.5" /> Root
          </button>
          <div className="min-w-0 flex-1 rounded-lg border border-slate-800 bg-slate-950 px-3 py-1.5 font-mono text-xs text-slate-300">
            <span className="block truncate" title={data?.current_path || "Computer"}>
              {data?.current_path || "Drives / Computer"}
            </span>
          </div>
        </div>

        {error && (
          <p className="rounded-lg border border-rose-500/30 bg-rose-500/10 px-3 py-2 text-xs text-rose-300">
            {error}
          </p>
        )}

        {/* Directory Listing */}
        <div className="max-h-72 min-h-[200px] overflow-y-auto rounded-xl border border-slate-800 bg-slate-950/70 divide-y divide-slate-800/60">
          {loading ? (
            <div className="flex h-48 items-center justify-center gap-2 text-xs text-slate-400">
              <Loader2 className="h-4 w-4 animate-spin" /> Loading directories...
            </div>
          ) : !data || data.entries.length === 0 ? (
            <div className="flex h-48 items-center justify-center text-xs text-slate-500">
              No subdirectories found here.
            </div>
          ) : (
            data.entries.map((entry) => (
              <button
                key={entry.path}
                type="button"
                onClick={() => loadPath(entry.path)}
                className="flex w-full items-center gap-2.5 px-3.5 py-2.5 text-left text-xs text-slate-200 transition hover:bg-slate-800/70"
              >
                {data.current_path === "" ? (
                  <HardDrive className="h-4 w-4 shrink-0 text-sky-400" />
                ) : (
                  <Folder className="h-4 w-4 shrink-0 text-amber-400" />
                )}
                <span className="truncate font-mono">{entry.name}</span>
              </button>
            ))
          )}
        </div>

        {/* Footer */}
        <div className="flex items-center justify-end gap-2 pt-1">
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg border border-slate-700 bg-slate-800 px-3.5 py-2 text-xs font-medium text-slate-200 hover:bg-slate-700"
          >
            Cancel
          </button>
          <button
            type="button"
            disabled={!data?.current_path}
            onClick={() => {
              if (data?.current_path) {
                onSelect(data.current_path);
                onClose();
              }
            }}
            className="inline-flex items-center gap-1.5 rounded-lg bg-indigo-600 px-4 py-2 text-xs font-semibold text-white hover:bg-indigo-500 disabled:opacity-40"
          >
            <Check className="h-3.5 w-3.5" /> Select This Folder
          </button>
        </div>
      </div>
    </Modal>
  );
}
