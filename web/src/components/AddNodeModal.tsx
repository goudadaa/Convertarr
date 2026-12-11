import { useEffect, useRef, useState } from "react";
import { AlertCircle, Check, Copy, Download, Radio, Terminal, Zap } from "lucide-react";
import type { ClusterSettings } from "../types";
import { Modal } from "./Modal";

interface AddNodeModalProps {
  open: boolean;
  onClose: () => void;
  settings: ClusterSettings | null;
}

type ModalTab = "auto" | "installer" | "manual";

function legacyCopy(text: string): boolean {
  const previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const container =
    previousFocus?.closest("dialog") ??
    document.querySelector<HTMLDialogElement>("dialog[open]") ??
    document.body;

  const field = Object.assign(document.createElement("textarea"), { value: text });
  field.setAttribute("readonly", "");
  field.style.cssText =
    "position:fixed;inset-block-start:0;inset-inline-start:0;opacity:0;pointer-events:none";
  container.append(field);
  field.focus({ preventScroll: true });
  field.select();
  field.setSelectionRange(0, text.length);

  try {
    return document.execCommand("copy");
  } catch {
    return false;
  } finally {
    field.remove();
    previousFocus?.focus({ preventScroll: true });
  }
}

export function AddNodeModal({ open, onClose, settings }: AddNodeModalProps) {
  const [tab, setTab] = useState<ModalTab>("auto");
  const [copyState, setCopyState] = useState<{ id: string; ok: boolean } | null>(null);
  const timerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
      }
    };
  }, []);

  const apiKey = settings?.api_key || "";
  const isLoopbackURL = (u: string) => /^https?:\/\/(localhost|127\.|\[?::1\]?|0\.0\.0\.0)(:|\/|$)/i.test(u);
  const baseURL =
    settings?.lan_url && (!isLoopbackURL(settings.lan_url) || isLoopbackURL(window.location.origin))
      ? settings.lan_url
      : window.location.origin;
  const discPort = settings?.discovery_port || 8091;
  const hasWinBin = settings?.binaries_available?.windows ?? false;
  const hasLinBin = settings?.binaries_available?.linux ?? false;

  const psOneLiner = `irm "${baseURL}/api/bootstrap/windows.ps1?api_key=${apiKey}" | iex`;
  const bashOneLiner = `curl -fsSL "${baseURL}/api/bootstrap/linux.sh?api_key=${apiKey}" | bash`;

  const winCmd = `.\\node-windows-amd64.exe --controller "${baseURL}" --api-key "${apiKey}" --scratch .\\scratch`;
  const linuxCmd = `./node-linux-amd64 --controller "${baseURL}" --api-key "${apiKey}" --scratch ./scratch`;

  const copy = async (id: string, text: string) => {
    if (!text) return;
    let ok = false;
    if (navigator.clipboard?.writeText) {
      try {
        await navigator.clipboard.writeText(text);
        ok = true;
      } catch {
        ok = legacyCopy(text);
      }
    } else {
      ok = legacyCopy(text);
    }

    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
    }
    setCopyState({ id, ok });
    timerRef.current = window.setTimeout(() => {
      setCopyState(null);
      timerRef.current = null;
    }, 2000);
  };

  const renderCopyContent = (id: string) => {
    if (copyState?.id === id) {
      return copyState.ok ? (
        <>
          <Check className="h-3.5 w-3.5 text-emerald-400" aria-hidden="true" />
          <span className="text-emerald-300">Copied</span>
        </>
      ) : (
        <>
          <AlertCircle className="h-3.5 w-3.5 text-rose-400" aria-hidden="true" />
          <span className="text-rose-400">Copy failed</span>
        </>
      );
    }
    return (
      <>
        <Copy className="h-3.5 w-3.5" aria-hidden="true" />
        <span>Copy</span>
      </>
    );
  };

  return (
    <Modal open={open} onClose={onClose} lightDismiss title="Add Worker Node">
      <span role="status" className="sr-only">
        {copyState ? (copyState.ok ? "Copied" : "Copy failed") : ""}
      </span>
      <div className="space-y-4 text-xs text-slate-300">
        <div className="flex flex-wrap gap-1.5 border-b border-slate-800 pb-3">
          <button
            type="button"
            onClick={() => setTab("auto")}
            className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 font-medium transition ${
              tab === "auto"
                ? "bg-indigo-600 text-white"
                : "border border-slate-800 bg-slate-950 text-slate-300 hover:bg-slate-800"
            }`}
          >
            <Radio className="h-3.5 w-3.5" /> Auto-Discover (Zero CLI)
          </button>
          <button
            type="button"
            onClick={() => setTab("installer")}
            className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 font-medium transition ${
              tab === "installer"
                ? "bg-indigo-600 text-white"
                : "border border-slate-800 bg-slate-950 text-slate-300 hover:bg-slate-800"
            }`}
          >
            <Zap className="h-3.5 w-3.5" /> 1-Click Background Install
          </button>
          <button
            type="button"
            onClick={() => setTab("manual")}
            className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 font-medium transition ${
              tab === "manual"
                ? "bg-indigo-600 text-white"
                : "border border-slate-800 bg-slate-950 text-slate-300 hover:bg-slate-800"
            }`}
          >
            <Terminal className="h-3.5 w-3.5" /> Manual CLI
          </button>
        </div>

        {tab === "auto" && (
          <div className="space-y-4">
            <div className="rounded-xl border border-indigo-500/25 bg-indigo-500/10 p-4 text-slate-200">
              <p className="font-semibold text-indigo-200">No command line or API key needed</p>
              <ol className="mt-2 list-inside list-decimal space-y-1.5 text-slate-300">
                <li>
                  Ensure <code className="text-slate-100">ffmpeg</code> and{" "}
                  <code className="text-slate-100">ffprobe</code> are installed on the worker machine.
                </li>
                <li>
                  Double-click <code className="text-slate-100">node-windows-amd64.exe</code> (runs
                  silently in the Windows System Tray) or launch{" "}
                  <code className="text-slate-100">./node-linux-amd64</code> with zero arguments.
                </li>
                <li>
                  The node finds this Controller on your LAN (UDP :{discPort}) and displays an{" "}
                  <strong className="text-emerald-300">Approve</strong> banner right at the top of
                  this dashboard.
                </li>
                <li>
                  Once approved, credentials are saved automatically to{" "}
                  <code className="text-slate-100">node.json</code> for future restarts.
                </li>
              </ol>
            </div>

            <div className="flex flex-wrap gap-2">
              {hasWinBin && (
                <a
                  href={`/api/bootstrap/binary/windows?api_key=${encodeURIComponent(apiKey)}`}
                  className="inline-flex items-center gap-2 rounded-lg border border-slate-700 bg-slate-800 px-3.5 py-2 font-medium text-slate-100 hover:bg-slate-700"
                >
                  <Download className="h-4 w-4 text-sky-400" /> Download Windows Node (.exe)
                </a>
              )}
              {hasLinBin && (
                <a
                  href={`/api/bootstrap/binary/linux?api_key=${encodeURIComponent(apiKey)}`}
                  className="inline-flex items-center gap-2 rounded-lg border border-slate-700 bg-slate-800 px-3.5 py-2 font-medium text-slate-100 hover:bg-slate-700"
                >
                  <Download className="h-4 w-4 text-emerald-400" /> Download Linux Node (amd64)
                </a>
              )}
              <a
                href={`/api/bootstrap/node.json?api_key=${encodeURIComponent(apiKey)}`}
                className="inline-flex items-center gap-2 rounded-lg border border-slate-700 bg-slate-900 px-3.5 py-2 font-medium text-slate-200 hover:bg-slate-800"
              >
                <Download className="h-4 w-4 text-indigo-400" /> Download pre-paired node.json
              </a>
            </div>
            {!hasWinBin && !hasLinBin && (
              <p className="text-[11px] text-slate-500">
                Tip: Place compiled worker binaries in <code className="text-slate-400">binaries/</code> or{" "}
                <code className="text-slate-400">dist/</code> on the Controller to serve direct binary downloads here.
              </p>
            )}
          </div>
        )}

        {tab === "installer" && (
          <div className="space-y-4">
            <p className="text-slate-400">
              Install the worker node as an auto-starting background service (Windows Startup + System Tray or Linux systemd) with pre-paired credentials.
            </p>

            <div>
              <div className="mb-1 flex items-center justify-between">
                <span className="font-medium text-slate-200">Windows 1-Line PowerShell Installer</span>
                <div className="flex items-center gap-3">
                  <a
                    href={`/api/bootstrap/windows.ps1?api_key=${encodeURIComponent(apiKey)}`}
                    className="inline-flex items-center gap-1 text-sky-400 hover:text-sky-300"
                  >
                    <Download className="h-3.5 w-3.5" /> .ps1
                  </a>
                  <button
                    type="button"
                    onClick={() => copy("ps1", psOneLiner)}
                    className="inline-flex items-center gap-1 text-indigo-400 hover:text-indigo-300"
                  >
                    {renderCopyContent("ps1")}
                  </button>
                </div>
              </div>
              <pre className="overflow-x-auto rounded-lg border border-slate-800 bg-slate-950 p-3 font-mono text-[11px] text-slate-200">
                {psOneLiner}
              </pre>
            </div>

            <div>
              <div className="mb-1 flex items-center justify-between">
                <span className="font-medium text-slate-200">Linux 1-Line Systemd Installer</span>
                <div className="flex items-center gap-3">
                  <a
                    href={`/api/bootstrap/linux.sh?api_key=${encodeURIComponent(apiKey)}`}
                    className="inline-flex items-center gap-1 text-emerald-400 hover:text-emerald-300"
                  >
                    <Download className="h-3.5 w-3.5" /> .sh
                  </a>
                  <button
                    type="button"
                    onClick={() => copy("sh", bashOneLiner)}
                    className="inline-flex items-center gap-1 text-indigo-400 hover:text-indigo-300"
                  >
                    {renderCopyContent("sh")}
                  </button>
                </div>
              </div>
              <pre className="overflow-x-auto rounded-lg border border-slate-800 bg-slate-950 p-3 font-mono text-[11px] text-slate-200">
                {bashOneLiner}
              </pre>
            </div>
          </div>
        )}

        {tab === "manual" && (
          <div className="space-y-4">
            <div>
              <span className="mb-1 block font-medium text-slate-300">Cluster API Key</span>
              <div className="flex items-center gap-2">
                <code className="flex-1 truncate rounded-lg border border-slate-800 bg-slate-950 px-3 py-2 font-mono text-indigo-300">
                  {apiKey || "Loading..."}
                </code>
                <button
                  type="button"
                  onClick={() => copy("key", apiKey)}
                  className="inline-flex items-center gap-1 rounded-lg border border-slate-700 bg-slate-800 px-3 py-2 text-slate-200 hover:bg-slate-700"
                >
                  {renderCopyContent("key")}
                </button>
              </div>
            </div>

            <div>
              <div className="mb-1 flex items-center justify-between">
                <span className="font-medium text-slate-300">Windows (PowerShell)</span>
                <button
                  type="button"
                  onClick={() => copy("win", winCmd)}
                  className="inline-flex items-center gap-1 text-indigo-400 hover:text-indigo-300"
                >
                  {renderCopyContent("win")}
                </button>
              </div>
              <pre className="overflow-x-auto rounded-lg border border-slate-800 bg-slate-950 p-3 font-mono text-[11px] text-slate-200">
                {winCmd}
              </pre>
            </div>

            <div>
              <div className="mb-1 flex items-center justify-between">
                <span className="font-medium text-slate-300">Linux (Bash)</span>
                <button
                  type="button"
                  onClick={() => copy("lin", linuxCmd)}
                  className="inline-flex items-center gap-1 text-indigo-400 hover:text-indigo-300"
                >
                  {renderCopyContent("lin")}
                </button>
              </div>
              <pre className="overflow-x-auto rounded-lg border border-slate-800 bg-slate-950 p-3 font-mono text-[11px] text-slate-200">
                {linuxCmd}
              </pre>
            </div>
          </div>
        )}
      </div>
    </Modal>
  );
}
