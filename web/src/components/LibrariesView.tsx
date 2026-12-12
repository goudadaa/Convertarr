import { useState, type FormEvent } from "react";
import {
  ChevronLeft,
  ChevronRight,
  Film,
  FolderOpen,
  FolderSearch,
  Pencil,
  Plus,
  RefreshCw,
  Sliders,
  Trash2,
  Volume2,
} from "lucide-react";
import { api } from "../api";
import type {
  AudioCodec,
  AudioMode,
  Library,
  LibraryPriority,
  Node,
  OutputMode,
  QualityTier,
  ScanStatusEvent,
  TargetCodec,
} from "../types";
import { FolderBrowserModal } from "./FolderBrowserModal";
import { Modal } from "./Modal";

interface LibrariesViewProps {
  libraries: Library[];
  nodes: Node[];
  scanStatus: Record<number, ScanStatusEvent>;
  onRefresh: () => void;
}

const COMMON_LANGUAGES = [
  { code: "eng", label: "English (eng)" },
  { code: "und", label: "Undefined (und)" },
  { code: "jpn", label: "Japanese (jpn)" },
  { code: "spa", label: "Spanish (spa)" },
  { code: "fra", label: "French (fra)" },
  { code: "deu", label: "German (deu)" },
];

const WIZARD_STEPS = [
  { id: 0, label: "1. General", icon: FolderOpen },
  { id: 1, label: "2. Video & Quality", icon: Film },
  { id: 2, label: "3. Sound & Subtitles", icon: Volume2 },
  { id: 3, label: "4. Extras", icon: Sliders },
] as const;

const SPEED_LABELS = [
  "",
  "1 · Slowest (Best Compression)",
  "2 · Slow",
  "3 · Balanced",
  "4 · Fast",
  "5 · Fastest",
];

type LibraryForm = Omit<Library, "id" | "created_at" | "updated_at">;

const EMPTY_FORM: LibraryForm = {
  name: "",
  source_path: "",
  output_mode: "overwrite",
  destination_path: "",
  archive_path: "",
  target_codec: "hevc",
  priority: "normal",
  max_output_height: 0,
  crop_black_bars: false,
  skip_if_already_hevc: true,
  min_bitrate_kbps: 0,
  min_file_size_mb: 0,
  min_savings_percent: 10.0,
  quality_tier: "balanced",
  custom_quality: 24,
  custom_speed: 3,
  keep_languages: ["eng", "und"],
  keep_default_audio: true,
  keep_forced_subs: true,
  audio_mode: "copy",
  audio_codec: "eac3",
  audio_downmix_stereo: false,
  cleanup_existing_codec: false,
  extra_ffmpeg_args: "",
  allowed_node_ids: [],
  enabled: true,
};

function clamp(v: number, min: number, max: number): number {
  return Math.max(min, Math.min(max, v));
}

function formatResolutionCap(height: number): string {
  if (!height || height <= 0) return "Original";
  if (height >= 2160) return "Max 4K";
  return `Max ${height}p`;
}

function previewCustomMapping(codec: TargetCodec, q: number, s: number) {
  const idx = clamp(s || 3, 1, 5) - 1;
  const nvencPresets = ["p7", "p6", "p5", "p4", "p3"];
  const qsvPresets = ["veryslow", "slower", "medium", "faster", "veryfast"];
  const x265Presets = ["veryslow", "slow", "medium", "fast", "veryfast"];
  const svtPresets = ["4", "5", "6", "8", "10"];

  if (codec === "av1") {
    return [
      { label: "NVENC AV1", detail: `preset ${nvencPresets[idx]} · CQ ${clamp(q + 6, 16, 48)}` },
      { label: "QSV AV1", detail: `preset ${qsvPresets[idx]} · ICQ ${clamp(q + 5, 16, 46)}` },
      { label: "SVT-AV1 (CPU)", detail: `preset ${svtPresets[idx]} · CRF ${clamp(q + 6, 16, 48)}` },
    ];
  }
  return [
    { label: "NVENC HEVC", detail: `preset ${nvencPresets[idx]} · CQ ${clamp(q + 4, 14, 44)}` },
    { label: "QSV HEVC", detail: `preset ${qsvPresets[idx]} · ICQ ${clamp(q + 1, 14, 42)}` },
    { label: "libx265 (CPU)", detail: `preset ${x265Presets[idx]} · CRF ${clamp(q, 16, 38)}` },
  ];
}

export function LibrariesView({ libraries, nodes, scanStatus, onRefresh }: LibrariesViewProps) {
  const [modalOpen, setModalOpen] = useState(false);
  const [editingId, setEditingId] = useState<number | null>(null);
  const [page, setPage] = useState(0);
  const [form, setForm] = useState<LibraryForm>(EMPTY_FORM);
  const [customLang, setCustomLang] = useState("");
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [browseField, setBrowseField] = useState<
    null | "source_path" | "destination_path" | "archive_path"
  >(null);

  const openCreate = () => {
    setEditingId(null);
    setPage(0);
    setForm(EMPTY_FORM);
    setCustomLang("");
    setError("");
    setModalOpen(true);
  };

  const openEdit = (lib: Library) => {
    setEditingId(lib.id);
    setPage(0);
    setForm({
      name: lib.name,
      source_path: lib.source_path,
      output_mode: lib.output_mode,
      destination_path: lib.destination_path,
      archive_path: lib.archive_path,
      target_codec: lib.target_codec || "hevc",
      priority: lib.priority || "normal",
      max_output_height: lib.max_output_height || 0,
      crop_black_bars: !!lib.crop_black_bars,
      skip_if_already_hevc: lib.skip_if_already_hevc,
      min_bitrate_kbps: lib.min_bitrate_kbps,
      min_file_size_mb: lib.min_file_size_mb || 0,
      min_savings_percent: lib.min_savings_percent,
      quality_tier: lib.quality_tier || "balanced",
      custom_quality: lib.custom_quality || 24,
      custom_speed: lib.custom_speed || 3,
      keep_languages: [...(lib.keep_languages || [])],
      keep_default_audio: lib.keep_default_audio,
      keep_forced_subs: lib.keep_forced_subs,
      audio_mode: lib.audio_mode || "copy",
      audio_codec: lib.audio_codec || "eac3",
      audio_downmix_stereo: !!lib.audio_downmix_stereo,
      cleanup_existing_codec: !!lib.cleanup_existing_codec,
      extra_ffmpeg_args: lib.extra_ffmpeg_args || "",
      allowed_node_ids: [...(lib.allowed_node_ids || [])],
      enabled: lib.enabled,
    });
    setCustomLang("");
    setError("");
    setModalOpen(true);
  };

  const validatePage1 = (): boolean => {
    if (!form.name.trim()) {
      setError("Library name is required.");
      return false;
    }
    if (!form.source_path.trim()) {
      setError("Source path is required.");
      return false;
    }
    if (form.output_mode === "mirror" && !form.destination_path.trim()) {
      setError("Mirror destination path is required.");
      return false;
    }
    if (form.output_mode === "archive" && !form.archive_path.trim()) {
      setError("Archive originals path is required.");
      return false;
    }
    setError("");
    return true;
  };

  const goToPage = (targetPage: number) => {
    if (editingId == null && page === 0 && targetPage > 0 && !validatePage1()) {
      return;
    }
    setError("");
    setPage(targetPage);
  };

  const toggleLanguage = (code: string) => {
    const exists = form.keep_languages.includes(code);
    setForm({
      ...form,
      keep_languages: exists
        ? form.keep_languages.filter((l) => l !== code)
        : [...form.keep_languages, code],
    });
  };

  const addCustomLanguage = () => {
    const code = customLang.trim().toLowerCase();
    if (!code) return;
    if (!form.keep_languages.includes(code)) {
      setForm({ ...form, keep_languages: [...form.keep_languages, code] });
    }
    setCustomLang("");
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (editingId == null && page < 3) {
      goToPage(page + 1);
      return;
    }
    if (!validatePage1()) {
      setPage(0);
      return;
    }
    setSaving(true);
    setError("");
    try {
      if (editingId != null) {
        await api.updateLibrary(editingId, form);
      } else {
        await api.createLibrary(form);
      }
      setModalOpen(false);
      onRefresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save library");
    } finally {
      setSaving(false);
    }
  };

  const handleDelete = async (lib: Library) => {
    if (!confirm(`Delete library "${lib.name}" and its job history?`)) return;
    await api.deleteLibrary(lib.id);
    onRefresh();
  };

  const handleScan = async (id: number) => {
    await api.scanLibrary(id);
  };

  const encoderPreviews = previewCustomMapping(
    form.target_codec,
    form.custom_quality,
    form.custom_speed
  );

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-semibold text-slate-100">Media Libraries</h2>
          <p className="text-xs text-slate-400">
            Define watch folders, video resolution/codec targets, audio policies, and pre-filter rules.
          </p>
        </div>
        <button
          type="button"
          onClick={openCreate}
          className="inline-flex items-center gap-2 rounded-lg bg-indigo-600 px-3.5 py-2 text-sm font-medium text-white transition hover:bg-indigo-500"
        >
          <Plus className="h-4 w-4" /> Add Library
        </button>
      </div>

      {libraries.length === 0 ? (
        <div className="rounded-2xl border border-dashed border-slate-800 bg-slate-900/40 py-14 text-center">
          <FolderOpen className="mx-auto mb-3 h-9 w-9 text-slate-600" />
          <p className="text-sm font-medium text-slate-300">No libraries configured</p>
          <p className="mt-1 text-xs text-slate-500">
            Create your first library to start discovering media files for H.265 / AV1 conversion.
          </p>
        </div>
      ) : (
        <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
          {libraries.map((lib) => {
            const scan = scanStatus[lib.id];
            return (
              <div
                key={lib.id}
                className="flex flex-col justify-between rounded-2xl border border-slate-800/90 bg-slate-900/75 p-5"
              >
                <div>
                  <div className="flex items-start justify-between gap-3">
                    <div className="min-w-0">
                      <div className="flex items-center gap-2">
                        <h3 className="truncate text-base font-semibold text-slate-100">
                          {lib.name}
                        </h3>
                        <span
                          className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${
                            lib.enabled
                              ? "bg-emerald-500/15 text-emerald-300"
                              : "bg-slate-800 text-slate-400"
                          }`}
                        >
                          {lib.enabled ? "Enabled" : "Disabled"}
                        </span>
                      </div>
                      <p className="mt-1 truncate font-mono text-xs text-slate-400" title={lib.source_path}>
                        {lib.source_path}
                      </p>
                    </div>
                    <div className="flex items-center gap-1.5">
                      <button
                        type="button"
                        onClick={() => handleScan(lib.id)}
                        disabled={scan?.scanning}
                        title="Scan library now"
                        className="inline-flex items-center gap-1 rounded-lg border border-slate-700 bg-slate-800/80 px-2.5 py-1.5 text-xs font-medium text-slate-200 hover:bg-slate-800 disabled:opacity-50"
                      >
                        <RefreshCw className={`h-3.5 w-3.5 ${scan?.scanning ? "animate-spin" : ""}`} />
                        {scan?.scanning ? "Scanning" : "Scan"}
                      </button>
                      <button
                        type="button"
                        onClick={() => openEdit(lib)}
                        title="Edit library"
                        className="rounded-lg border border-slate-700 bg-slate-800/80 p-1.5 text-slate-300 hover:bg-slate-800"
                      >
                        <Pencil className="h-3.5 w-3.5" />
                      </button>
                      <button
                        type="button"
                        onClick={() => handleDelete(lib)}
                        title="Delete library"
                        className="rounded-lg border border-rose-500/30 bg-rose-500/10 p-1.5 text-rose-300 hover:bg-rose-500/20"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  </div>

                  <div className="mt-4 flex flex-wrap gap-2 text-xs">
                    <span
                      className={`rounded-md px-2.5 py-1 font-semibold uppercase ${
                        lib.target_codec === "av1"
                          ? "bg-violet-500/20 text-violet-300"
                          : "bg-slate-800 text-slate-200"
                      }`}
                    >
                      {lib.target_codec === "av1" ? "AV1" : "H.265"}
                    </span>
                    {lib.max_output_height > 0 && (
                      <span className="rounded-md bg-cyan-500/15 px-2.5 py-1 font-medium text-cyan-300">
                        {formatResolutionCap(lib.max_output_height)}
                      </span>
                    )}
                    {lib.crop_black_bars && (
                      <span className="rounded-md bg-fuchsia-500/15 px-2.5 py-1 font-medium text-fuchsia-300">
                        Crop Black Bars
                      </span>
                    )}
                    {lib.priority && lib.priority !== "normal" && (
                      <span
                        className={`rounded-md px-2.5 py-1 font-semibold capitalize ${
                          lib.priority === "high"
                            ? "bg-amber-500/20 text-amber-300"
                            : "bg-slate-800 text-slate-400"
                        }`}
                      >
                        {lib.priority} priority
                      </span>
                    )}
                    <span className="rounded-md bg-indigo-500/15 px-2.5 py-1 font-medium capitalize text-indigo-300">
                      Mode: {lib.output_mode}
                    </span>
                    <span className="rounded-md bg-sky-500/15 px-2.5 py-1 font-medium text-sky-300">
                      {lib.quality_tier === "custom"
                        ? `Custom (Q${lib.custom_quality || 24} · S${lib.custom_speed || 3})`
                        : `Tier: ${lib.quality_tier.replace("_", " ")}`}
                    </span>
                    {lib.audio_mode && lib.audio_mode !== "copy" && (
                      <span className="rounded-md bg-emerald-500/15 px-2.5 py-1 font-medium text-emerald-300">
                        Audio: {lib.audio_mode === "lossless_only" ? "Lossless" : "All"} →{" "}
                        {(lib.audio_codec || "eac3").toUpperCase()}
                        {lib.audio_downmix_stereo ? " (2.0)" : ""}
                      </span>
                    )}
                    {lib.cleanup_existing_codec && (
                      <span className="rounded-md bg-slate-800 px-2.5 py-1 text-slate-300">
                        Remux Cleanup
                      </span>
                    )}
                    <span className="rounded-md bg-slate-800 px-2.5 py-1 text-slate-300 tabular-nums">
                      Min Savings: {lib.min_savings_percent}%
                    </span>
                    {lib.min_file_size_mb > 0 && (
                      <span className="rounded-md bg-slate-800 px-2.5 py-1 text-slate-300 tabular-nums">
                        Min Size: {lib.min_file_size_mb} MB
                      </span>
                    )}
                    {lib.min_bitrate_kbps > 0 && (
                      <span className="rounded-md bg-slate-800 px-2.5 py-1 text-slate-300 tabular-nums">
                        Min Bitrate: {lib.min_bitrate_kbps} kbps
                      </span>
                    )}
                    {lib.skip_if_already_hevc && (
                      <span className="rounded-md bg-slate-800 px-2.5 py-1 text-slate-300">
                        {lib.target_codec === "av1" ? "Skip AV1" : "Skip HEVC/AV1"}
                      </span>
                    )}
                    {(lib.allowed_node_ids?.length || 0) > 0 && (
                      <span className="rounded-md bg-indigo-500/15 px-2.5 py-1 font-medium text-indigo-300">
                        {lib.allowed_node_ids.length === 1
                          ? `Node: ${
                              nodes.find((n) => n.id === lib.allowed_node_ids[0])?.name ||
                              lib.allowed_node_ids[0]
                            }`
                          : `${lib.allowed_node_ids.length} Nodes`}
                      </span>
                    )}
                  </div>

                  {lib.output_mode === "mirror" && lib.destination_path && (
                    <p className="mt-2 truncate font-mono text-[11px] text-slate-400">
                      → Mirror: {lib.destination_path}
                    </p>
                  )}
                  {lib.output_mode === "archive" && lib.archive_path && (
                    <p className="mt-2 truncate font-mono text-[11px] text-slate-400">
                      → Archive: {lib.archive_path}
                    </p>
                  )}
                </div>

                <div className="mt-4 flex flex-wrap items-center justify-between gap-2 border-t border-slate-800/80 pt-3 text-xs text-slate-400">
                  <span>
                    Languages:{" "}
                    <span className="font-mono text-slate-200">
                      {(lib.keep_languages || []).join(", ") || "none"}
                    </span>
                  </span>
                  {scan && (
                    <span className="tabular-nums text-indigo-300">
                      {scan.scanning
                        ? `Scanning (${scan.scanned} found)...`
                        : `Last scan: ${scan.scanned} scanned · ${scan.queued} queued · ${scan.skipped} skipped`}
                    </span>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )}

      <Modal
        open={modalOpen}
        onClose={() => setModalOpen(false)}
        title={editingId != null ? "Edit Library" : "Add Library"}
        maxWidthClass="w-full max-w-2xl"
      >
        <form onSubmit={handleSubmit} className="space-y-5">
          {/* 4-Step Wizard Navigation Tabs */}
          <div className="grid grid-cols-2 gap-1.5 rounded-xl border border-slate-800 bg-slate-950/70 p-1.5 sm:grid-cols-4">
            {WIZARD_STEPS.map((step) => {
              const Icon = step.icon;
              const active = page === step.id;
              return (
                <button
                  key={step.id}
                  type="button"
                  onClick={() => goToPage(step.id)}
                  className={`flex items-center justify-center gap-1.5 rounded-lg px-2.5 py-2 text-xs font-medium transition ${
                    active
                      ? "bg-indigo-600 text-white shadow"
                      : "text-slate-400 hover:bg-slate-800/80 hover:text-slate-200"
                  }`}
                >
                  <Icon className="h-3.5 w-3.5 shrink-0" />
                  <span className="truncate">{step.label}</span>
                </button>
              );
            })}
          </div>

          {/* Page 1: General (Name, Source Folder, Output Mode & Output/Archive Folder) */}
          {page === 0 && (
            <div className="space-y-4">
              <div>
                <label className="mb-1 block text-xs font-medium text-slate-300">Library Name</label>
                <input
                  required
                  autoFocus
                  type="text"
                  value={form.name}
                  onChange={(e) => setForm({ ...form, name: e.target.value })}
                  placeholder="Movies 4K"
                  className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100"
                />
              </div>

              <div>
                <label className="mb-1 block text-xs font-medium text-slate-300">
                  Source Folder (on Controller)
                </label>
                <div className="flex gap-2">
                  <input
                    required
                    type="text"
                    value={form.source_path}
                    onChange={(e) => setForm({ ...form, source_path: e.target.value })}
                    placeholder="/mnt/BigMedia/Movies or D:\Media\Movies"
                    className="min-w-0 flex-1 rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-sm text-slate-100"
                  />
                  <button
                    type="button"
                    onClick={() => setBrowseField("source_path")}
                    className="inline-flex shrink-0 items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800 px-3 py-2 text-xs font-medium text-slate-200 hover:bg-slate-700"
                  >
                    <FolderSearch className="h-4 w-4 text-amber-400" /> Browse
                  </button>
                </div>
              </div>

              <div>
                <label className="mb-1 block text-xs font-medium text-slate-300">Output Mode</label>
                <select
                  value={form.output_mode}
                  onChange={(e) =>
                    setForm({ ...form, output_mode: e.target.value as OutputMode })
                  }
                  className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100"
                >
                  <option value="overwrite">Overwrite (Replace original in place)</option>
                  <option value="mirror">Mirror (Write transcoded files to output folder)</option>
                  <option value="archive">Archive (Move originals to archive folder, write .mkv in place)</option>
                </select>
              </div>

              {form.output_mode === "mirror" && (
                <div>
                  <label className="mb-1 block text-xs font-medium text-slate-300">
                    Output Folder (Mirror Destination)
                  </label>
                  <div className="flex gap-2">
                    <input
                      required
                      type="text"
                      value={form.destination_path}
                      onChange={(e) => setForm({ ...form, destination_path: e.target.value })}
                      placeholder="/mnt/BigMedia/Movies-HEVC"
                      className="min-w-0 flex-1 rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-sm text-slate-100"
                    />
                    <button
                      type="button"
                      onClick={() => setBrowseField("destination_path")}
                      className="inline-flex shrink-0 items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800 px-3 py-2 text-xs font-medium text-slate-200 hover:bg-slate-700"
                    >
                      <FolderSearch className="h-4 w-4 text-amber-400" /> Browse
                    </button>
                  </div>
                </div>
              )}

              {form.output_mode === "archive" && (
                <div>
                  <label className="mb-1 block text-xs font-medium text-slate-300">
                    Archive Originals Folder
                  </label>
                  <div className="flex gap-2">
                    <input
                      required
                      type="text"
                      value={form.archive_path}
                      onChange={(e) => setForm({ ...form, archive_path: e.target.value })}
                      placeholder="/mnt/BigMedia/Archive"
                      className="min-w-0 flex-1 rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-sm text-slate-100"
                    />
                    <button
                      type="button"
                      onClick={() => setBrowseField("archive_path")}
                      className="inline-flex shrink-0 items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800 px-3 py-2 text-xs font-medium text-slate-200 hover:bg-slate-700"
                    >
                      <FolderSearch className="h-4 w-4 text-amber-400" /> Browse
                    </button>
                  </div>
                </div>
              )}
            </div>
          )}

          {/* Page 2: Codec, Output Resolution & Quality/Speed */}
          {page === 1 && (
            <div className="space-y-4">
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <div>
                  <label className="mb-1 block text-xs font-medium text-slate-300">
                    Target Video Codec
                  </label>
                  <select
                    value={form.target_codec}
                    onChange={(e) =>
                      setForm({ ...form, target_codec: e.target.value as TargetCodec })
                    }
                    className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100"
                  >
                    <option value="hevc">HEVC (H.265)</option>
                    <option value="av1">AV1 (RTX 40-series / Arc / SVT-AV1)</option>
                  </select>
                </div>

                <div>
                  <label className="mb-1 block text-xs font-medium text-slate-300">
                    Max Output Resolution
                  </label>
                  <select
                    value={form.max_output_height}
                    onChange={(e) =>
                      setForm({ ...form, max_output_height: Number(e.target.value) || 0 })
                    }
                    className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100"
                  >
                    <option value={0}>Original (Keep source resolution)</option>
                    <option value={2160}>Up to 4K (2160p)</option>
                    <option value={1080}>Up to 1080p (Full HD)</option>
                    <option value={720}>Up to 720p (HD)</option>
                    <option value={480}>Up to 480p (SD)</option>
                  </select>
                  <p className="mt-1 text-[11px] text-slate-500">
                    Downscales only while keeping aspect ratio. Already-{form.target_codec.toUpperCase()} files above this cap will still be downscaled.
                  </p>
                </div>
              </div>

              <label className="flex items-start gap-2.5 rounded-xl border border-slate-800 bg-slate-950/60 p-3 text-xs text-slate-200">
                <input
                  type="checkbox"
                  checked={form.crop_black_bars}
                  onChange={(e) =>
                    setForm({ ...form, crop_black_bars: e.target.checked })
                  }
                  className="mt-0.5 rounded border-slate-700 bg-slate-900 accent-indigo-500"
                />
                <span>
                  <span className="font-medium text-slate-100">
                    Remove black bars (auto-crop)
                  </span>
                  <span className="mt-0.5 block text-[11px] text-slate-400">
                    Samples multiple points before encoding to detect and crop letterbox/pillarbox
                    black bars. Automatically preserves variable-aspect (IMAX) scenes. Ignored when
                    video stream is copied.
                  </span>
                </span>
              </label>

              <div>
                <label className="mb-1 block text-xs font-medium text-slate-300">Quality Tier</label>
                <select
                  value={form.quality_tier}
                  onChange={(e) =>
                    setForm({ ...form, quality_tier: e.target.value as QualityTier })
                  }
                  className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100"
                >
                  <option value="high_fidelity">High Fidelity (High Quality)</option>
                  <option value="balanced">Balanced (Recommended)</option>
                  <option value="compact">Compact (Smallest Size)</option>
                  <option value="custom">Custom (Quality &amp; Speed Sliders)</option>
                </select>
              </div>

              {form.quality_tier === "custom" && (
                <div className="space-y-4 rounded-xl border border-indigo-500/30 bg-indigo-500/5 p-4">
                  <div>
                    <div className="mb-1.5 flex items-center justify-between text-xs">
                      <label htmlFor="lib-quality-slider" className="font-medium text-slate-200">
                        Quality Level (Lower = Higher Quality / Larger File)
                      </label>
                      <output
                        htmlFor="lib-quality-slider"
                        className="rounded bg-indigo-500/20 px-2 py-0.5 font-mono font-semibold text-indigo-200 tabular-nums"
                      >
                        {form.custom_quality}
                      </output>
                    </div>
                    <input
                      id="lib-quality-slider"
                      type="range"
                      min={16}
                      max={38}
                      step={1}
                      value={form.custom_quality}
                      onChange={(e) =>
                        setForm({ ...form, custom_quality: Number(e.target.value) })
                      }
                      className="w-full cursor-pointer accent-indigo-500"
                    />
                    <div className="mt-1 flex justify-between text-[11px] text-slate-400">
                      <span>16 · Near Lossless</span>
                      <span>24 · Balanced</span>
                      <span>38 · Max Compression</span>
                    </div>
                  </div>

                  <div>
                    <div className="mb-1.5 flex items-center justify-between text-xs">
                      <label htmlFor="lib-speed-slider" className="font-medium text-slate-200">
                        Encoding Speed vs Efficiency
                      </label>
                      <output
                        htmlFor="lib-speed-slider"
                        className="rounded bg-sky-500/20 px-2 py-0.5 font-medium text-sky-200 tabular-nums"
                      >
                        {SPEED_LABELS[clamp(form.custom_speed, 1, 5)]}
                      </output>
                    </div>
                    <input
                      id="lib-speed-slider"
                      type="range"
                      min={1}
                      max={5}
                      step={1}
                      aria-valuetext={SPEED_LABELS[clamp(form.custom_speed, 1, 5)]}
                      value={form.custom_speed}
                      onChange={(e) =>
                        setForm({ ...form, custom_speed: Number(e.target.value) })
                      }
                      className="w-full cursor-pointer accent-indigo-500"
                    />
                    <div className="mt-1 flex justify-between text-[11px] text-slate-400">
                      <span>1 · Slowest (Smallest)</span>
                      <span>3 · Balanced</span>
                      <span>5 · Fastest</span>
                    </div>
                  </div>

                  <div className="rounded-lg border border-slate-800 bg-slate-950/75 p-3">
                    <span className="block text-[11px] font-semibold tracking-wider text-slate-400 uppercase">
                      Per-Encoder Mapping Preview ({form.target_codec.toUpperCase()})
                    </span>
                    <div className="mt-2 grid grid-cols-1 gap-2 sm:grid-cols-3">
                      {encoderPreviews.map((p) => (
                        <div
                          key={p.label}
                          className="rounded-lg border border-slate-800/80 bg-slate-900/70 px-2.5 py-2 text-xs"
                        >
                          <div className="font-medium text-slate-200">{p.label}</div>
                          <div className="mt-0.5 font-mono text-[11px] text-indigo-300">
                            {p.detail}
                          </div>
                        </div>
                      ))}
                    </div>
                  </div>
                </div>
              )}
            </div>
          )}

          {/* Page 3: Sound & Subtitles */}
          {page === 2 && (
            <div className="space-y-4">
              <div className="space-y-3 rounded-xl border border-slate-800 bg-slate-950/60 p-4">
                <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                  <div>
                    <label className="mb-1 block text-xs font-medium text-slate-300">
                      Audio Conversion Policy
                    </label>
                    <select
                      value={form.audio_mode}
                      onChange={(e) =>
                        setForm({ ...form, audio_mode: e.target.value as AudioMode })
                      }
                      className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100"
                    >
                      <option value="copy">Copy All (Stream Copy)</option>
                      <option value="lossless_only">Convert Lossless Only (TrueHD / DTS / FLAC / PCM)</option>
                      <option value="convert_all">Convert All Audio Tracks</option>
                    </select>
                  </div>

                  {form.audio_mode !== "copy" && (
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-300">
                        Target Audio Codec
                      </label>
                      <select
                        value={form.audio_codec}
                        onChange={(e) =>
                          setForm({ ...form, audio_codec: e.target.value as AudioCodec })
                        }
                        className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100"
                      >
                        <option value="eac3">EAC3 (Dolby Digital Plus · keeps 5.1/7.1)</option>
                        <option value="aac">AAC (Maximum device compatibility)</option>
                        <option value="opus">Opus (Best compression)</option>
                      </select>
                    </div>
                  )}
                </div>

                {form.audio_mode !== "copy" && (
                  <label className="flex items-center gap-2 text-xs text-slate-300">
                    <input
                      type="checkbox"
                      checked={form.audio_downmix_stereo}
                      onChange={(e) =>
                        setForm({ ...form, audio_downmix_stereo: e.target.checked })
                      }
                      className="h-4 w-4 rounded border-slate-600 bg-slate-950 accent-indigo-500"
                    />
                    <span>Downmix surround (5.1 / 7.1) tracks to 2.0 Stereo</span>
                  </label>
                )}
              </div>

              <div className="space-y-2 rounded-xl border border-slate-800 bg-slate-950/60 p-3.5">
                <span className="block text-xs font-medium text-slate-300">
                  Keep Audio &amp; Subtitle Languages (ISO 639-2)
                </span>
                <div className="flex flex-wrap gap-3">
                  {COMMON_LANGUAGES.map((lang) => (
                    <label key={lang.code} className="flex items-center gap-2 text-xs text-slate-300">
                      <input
                        type="checkbox"
                        checked={form.keep_languages.includes(lang.code)}
                        onChange={() => toggleLanguage(lang.code)}
                        className="h-4 w-4 rounded border-slate-600 bg-slate-950 accent-indigo-500"
                      />
                      <span>{lang.label}</span>
                    </label>
                  ))}
                </div>
                <div className="flex flex-wrap items-center gap-2 pt-1">
                  {form.keep_languages
                    .filter((c) => !COMMON_LANGUAGES.some((cl) => cl.code === c))
                    .map((code) => (
                      <button
                        key={code}
                        type="button"
                        onClick={() => toggleLanguage(code)}
                        className="rounded-full bg-indigo-500/20 px-2.5 py-0.5 font-mono text-xs text-indigo-200"
                      >
                        {code} ×
                      </button>
                    ))}
                  <input
                    type="text"
                    value={customLang}
                    onChange={(e) => setCustomLang(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter") {
                        e.preventDefault();
                        addCustomLanguage();
                      }
                    }}
                    placeholder="Custom code (e.g. kor)"
                    className="w-40 rounded-lg border border-slate-700 bg-slate-950 px-2.5 py-1 font-mono text-xs text-slate-100"
                  />
                  <button
                    type="button"
                    onClick={addCustomLanguage}
                    className="rounded-lg border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs text-slate-200"
                  >
                    Add
                  </button>
                </div>
              </div>

              <div className="space-y-2 rounded-xl border border-slate-800 bg-slate-950/60 p-3.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-xs font-medium text-slate-300">
                    Allowed Worker Nodes{" "}
                    <span className="text-slate-500">
                      ({form.allowed_node_ids.length === 0
                        ? "All nodes"
                        : `${form.allowed_node_ids.length} selected`})
                    </span>
                  </span>
                  {form.allowed_node_ids.length > 0 && (
                    <button
                      type="button"
                      onClick={() => setForm({ ...form, allowed_node_ids: [] })}
                      className="text-[11px] font-medium text-indigo-400 hover:text-indigo-300"
                    >
                      Use all nodes
                    </button>
                  )}
                </div>
                <p className="text-[11px] text-slate-500">
                  Leave all unchecked to allow any worker node (including future nodes). Select specific nodes to restrict this library.
                </p>
                {nodes.length === 0 && form.allowed_node_ids.length === 0 ? (
                  <p className="text-xs text-slate-500">No worker nodes registered yet.</p>
                ) : (
                  <div className="flex flex-wrap gap-2 pt-1">
                    {[...nodes]
                      .sort((a, b) => {
                        const pa = a.routing_rules?.priority || 50;
                        const pb = b.routing_rules?.priority || 50;
                        if (pb !== pa) return pb - pa;
                        return a.name.localeCompare(b.name);
                      })
                      .map((node) => {
                        const checked = form.allowed_node_ids.includes(node.id);
                        const prio = node.routing_rules?.priority || 50;
                        const dotClass =
                          node.status === "online"
                            ? "bg-emerald-400"
                            : node.status === "paused_courtesy"
                            ? "bg-amber-400"
                            : "bg-slate-500";
                        return (
                          <label
                            key={node.id}
                            className={`inline-flex cursor-pointer items-center gap-2 rounded-lg border px-2.5 py-1.5 text-xs transition ${
                              checked
                                ? "border-indigo-500/50 bg-indigo-500/15 text-indigo-100"
                                : "border-slate-800 bg-slate-900/70 text-slate-300 hover:border-slate-700"
                            }`}
                          >
                            <input
                              type="checkbox"
                              checked={checked}
                              onChange={() => {
                                const next = checked
                                  ? form.allowed_node_ids.filter((id) => id !== node.id)
                                  : [...form.allowed_node_ids, node.id];
                                setForm({ ...form, allowed_node_ids: next });
                              }}
                              className="h-3.5 w-3.5 rounded border-slate-600 bg-slate-950 accent-indigo-500"
                            />
                            <span className={`h-2 w-2 rounded-full ${dotClass}`} />
                            <span>{node.name}</span>
                            {prio !== 50 && (
                              <span className="rounded bg-slate-800 px-1.5 py-0.5 font-mono text-[10px] text-amber-300">
                                P{prio}
                              </span>
                            )}
                          </label>
                        );
                      })}
                    {form.allowed_node_ids
                      .filter((id) => !nodes.some((n) => n.id === id))
                      .map((staleID) => (
                        <label
                          key={staleID}
                          className="inline-flex cursor-pointer items-center gap-2 rounded-lg border border-amber-500/40 bg-amber-500/10 px-2.5 py-1.5 text-xs text-amber-200"
                        >
                          <input
                            type="checkbox"
                            checked
                            onChange={() =>
                              setForm({
                                ...form,
                                allowed_node_ids: form.allowed_node_ids.filter((x) => x !== staleID),
                              })
                            }
                            className="h-3.5 w-3.5 rounded border-slate-600 bg-slate-950 accent-indigo-500"
                          />
                          <span className="font-mono">{staleID} (removed)</span>
                        </label>
                      ))}
                  </div>
                )}
              </div>

              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                <label className="flex items-center gap-2 text-xs text-slate-300">
                  <input
                    type="checkbox"
                    checked={form.keep_default_audio}
                    onChange={(e) => setForm({ ...form, keep_default_audio: e.target.checked })}
                    className="h-4 w-4 rounded border-slate-600 bg-slate-950 accent-indigo-500"
                  />
                  <span>Always keep default audio stream</span>
                </label>
                <label className="flex items-center gap-2 text-xs text-slate-300">
                  <input
                    type="checkbox"
                    checked={form.keep_forced_subs}
                    onChange={(e) => setForm({ ...form, keep_forced_subs: e.target.checked })}
                    className="h-4 w-4 rounded border-slate-600 bg-slate-950 accent-indigo-500"
                  />
                  <span>Always keep forced subtitles</span>
                </label>
              </div>

              <label className="flex items-start gap-2.5 rounded-xl border border-slate-800 bg-slate-950/60 p-3 text-xs text-slate-300">
                <input
                  type="checkbox"
                  checked={form.cleanup_existing_codec}
                  onChange={(e) =>
                    setForm({ ...form, cleanup_existing_codec: e.target.checked })
                  }
                  className="mt-0.5 h-4 w-4 rounded border-slate-600 bg-slate-950 accent-indigo-500"
                />
                <span>
                  <strong className="block font-medium text-slate-200">
                    Remux &amp; clean up files already in {form.target_codec.toUpperCase()}
                  </strong>
                  <span className="text-slate-400">
                    When a file already uses the target video codec, strip unwanted languages or convert audio using fast{" "}
                    <code className="text-slate-300">-c:v copy</code> without re-encoding video.
                  </span>
                </span>
              </label>
            </div>
          )}

          {/* Page 4: Extras (Priority, Thresholds, Custom Flags, Enabled) */}
          {page === 3 && (
            <div className="space-y-4">
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <div>
                  <label className="mb-1 block text-xs font-medium text-slate-300">
                    Queue Priority
                  </label>
                  <select
                    value={form.priority}
                    onChange={(e) =>
                      setForm({ ...form, priority: e.target.value as LibraryPriority })
                    }
                    className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100"
                  >
                    <option value="high">High (Claim First)</option>
                    <option value="normal">Normal</option>
                    <option value="low">Low (Background)</option>
                  </select>
                </div>

                <div>
                  <label className="mb-1 block text-xs font-medium text-slate-300">
                    Min File Size (MB)
                  </label>
                  <input
                    type="number"
                    min={0}
                    placeholder="0 = Any"
                    value={form.min_file_size_mb}
                    onChange={(e) =>
                      setForm({
                        ...form,
                        min_file_size_mb: Math.max(0, Number(e.target.value) || 0),
                      })
                    }
                    className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 tabular-nums"
                  />
                </div>

                <div>
                  <label className="mb-1 block text-xs font-medium text-slate-300">
                    Min Bitrate (kbps)
                  </label>
                  <input
                    type="number"
                    min={0}
                    value={form.min_bitrate_kbps}
                    onChange={(e) =>
                      setForm({ ...form, min_bitrate_kbps: Number(e.target.value) || 0 })
                    }
                    className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 tabular-nums"
                  />
                </div>

                <div>
                  <label className="mb-1 block text-xs font-medium text-slate-300">
                    Min Savings (%)
                  </label>
                  <input
                    type="number"
                    min={0}
                    max={95}
                    step={0.5}
                    value={form.min_savings_percent}
                    onChange={(e) =>
                      setForm({ ...form, min_savings_percent: Number(e.target.value) || 0 })
                    }
                    className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 tabular-nums"
                  />
                </div>
              </div>

              <div>
                <label className="mb-1 block text-xs font-medium text-slate-300">
                  Extra FFmpeg Flags (optional)
                </label>
                <input
                  type="text"
                  value={form.extra_ffmpeg_args}
                  onChange={(e) => setForm({ ...form, extra_ffmpeg_args: e.target.value })}
                  placeholder="-max_muxing_queue_size 1024"
                  className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-xs text-slate-100"
                />
              </div>

              <div className="space-y-2 rounded-xl border border-slate-800 bg-slate-950/60 p-3.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-xs font-medium text-slate-300">
                    Allowed Worker Nodes{" "}
                    <span className="text-slate-500">
                      ({form.allowed_node_ids.length === 0
                        ? "All nodes"
                        : `${form.allowed_node_ids.length} selected`})
                    </span>
                  </span>
                  {form.allowed_node_ids.length > 0 && (
                    <button
                      type="button"
                      onClick={() => setForm({ ...form, allowed_node_ids: [] })}
                      className="text-[11px] font-medium text-indigo-400 hover:text-indigo-300"
                    >
                      Use all nodes
                    </button>
                  )}
                </div>
                <p className="text-[11px] text-slate-500">
                  Leave all unchecked to allow any worker node (including future nodes). Select specific nodes to restrict this library.
                </p>
                {nodes.length === 0 && form.allowed_node_ids.length === 0 ? (
                  <p className="text-xs text-slate-500">No worker nodes registered yet.</p>
                ) : (
                  <div className="flex flex-wrap gap-2 pt-1">
                    {[...nodes]
                      .sort((a, b) => {
                        const pa = a.routing_rules?.priority || 50;
                        const pb = b.routing_rules?.priority || 50;
                        if (pb !== pa) return pb - pa;
                        return a.name.localeCompare(b.name);
                      })
                      .map((node) => {
                        const checked = form.allowed_node_ids.includes(node.id);
                        const prio = node.routing_rules?.priority || 50;
                        const dotClass =
                          node.status === "online"
                            ? "bg-emerald-400"
                            : node.status === "paused_courtesy"
                            ? "bg-amber-400"
                            : "bg-slate-500";
                        return (
                          <label
                            key={node.id}
                            className={`inline-flex cursor-pointer items-center gap-2 rounded-lg border px-2.5 py-1.5 text-xs transition ${
                              checked
                                ? "border-indigo-500/50 bg-indigo-500/15 text-indigo-100"
                                : "border-slate-800 bg-slate-900/70 text-slate-300 hover:border-slate-700"
                            }`}
                          >
                            <input
                              type="checkbox"
                              checked={checked}
                              onChange={() => {
                                const next = checked
                                  ? form.allowed_node_ids.filter((id) => id !== node.id)
                                  : [...form.allowed_node_ids, node.id];
                                setForm({ ...form, allowed_node_ids: next });
                              }}
                              className="h-3.5 w-3.5 rounded border-slate-600 bg-slate-950 accent-indigo-500"
                            />
                            <span className={`h-2 w-2 rounded-full ${dotClass}`} />
                            <span>{node.name}</span>
                            {prio !== 50 && (
                              <span className="rounded bg-slate-800 px-1.5 py-0.5 font-mono text-[10px] text-amber-300">
                                P{prio}
                              </span>
                            )}
                          </label>
                        );
                      })}
                    {form.allowed_node_ids
                      .filter((id) => !nodes.some((n) => n.id === id))
                      .map((staleID) => (
                        <label
                          key={staleID}
                          className="inline-flex cursor-pointer items-center gap-2 rounded-lg border border-amber-500/40 bg-amber-500/10 px-2.5 py-1.5 text-xs text-amber-200"
                        >
                          <input
                            type="checkbox"
                            checked
                            onChange={() =>
                              setForm({
                                ...form,
                                allowed_node_ids: form.allowed_node_ids.filter((x) => x !== staleID),
                              })
                            }
                            className="h-3.5 w-3.5 rounded border-slate-600 bg-slate-950 accent-indigo-500"
                          />
                          <span className="font-mono">{staleID} (removed)</span>
                        </label>
                      ))}
                  </div>
                )}
              </div>

              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                <label className="flex items-center gap-2 text-xs text-slate-300">
                  <input
                    type="checkbox"
                    checked={form.skip_if_already_hevc}
                    onChange={(e) =>
                      setForm({ ...form, skip_if_already_hevc: e.target.checked })
                    }
                    className="h-4 w-4 rounded border-slate-600 bg-slate-950 accent-indigo-500"
                  />
                  <span>
                    {form.target_codec === "av1"
                      ? "Skip if already AV1"
                      : "Skip if already HEVC / AV1"}
                  </span>
                </label>

                <label className="flex items-center gap-2 text-xs text-slate-300">
                  <input
                    type="checkbox"
                    checked={form.enabled}
                    onChange={(e) => setForm({ ...form, enabled: e.target.checked })}
                    className="h-4 w-4 rounded border-slate-600 bg-slate-950 accent-indigo-500"
                  />
                  <span>Library enabled</span>
                </label>
              </div>
            </div>
          )}

          {error && (
            <p className="rounded-lg border border-rose-500/30 bg-rose-500/10 px-3 py-2 text-xs text-rose-300">
              {error}
            </p>
          )}

          <div className="flex flex-wrap items-center justify-between gap-2 border-t border-slate-800 pt-4">
            <div>
              {page > 0 ? (
                <button
                  type="button"
                  onClick={() => goToPage(page - 1)}
                  className="inline-flex items-center gap-1 rounded-lg border border-slate-700 bg-slate-800 px-3.5 py-2 text-sm text-slate-200 hover:bg-slate-700"
                >
                  <ChevronLeft className="h-4 w-4" /> Back
                </button>
              ) : (
                <button
                  type="button"
                  onClick={() => setModalOpen(false)}
                  className="rounded-lg border border-slate-700 bg-slate-800 px-4 py-2 text-sm text-slate-200 hover:bg-slate-700"
                >
                  Cancel
                </button>
              )}
            </div>

            <div className="flex items-center gap-2">
              {page < 3 && (
                <button
                  type="button"
                  onClick={() => goToPage(page + 1)}
                  className="inline-flex items-center gap-1 rounded-lg border border-indigo-500/40 bg-indigo-500/15 px-4 py-2 text-sm font-medium text-indigo-200 hover:bg-indigo-500/25"
                >
                  Next <ChevronRight className="h-4 w-4" />
                </button>
              )}
              {(editingId != null || page === 3) && (
                <button
                  type="submit"
                  disabled={saving}
                  className="rounded-lg bg-indigo-600 px-4 py-2 text-sm font-medium text-white hover:bg-indigo-500 disabled:opacity-50"
                >
                  {saving ? "Saving..." : editingId != null ? "Save Changes" : "Create Library"}
                </button>
              )}
            </div>
          </div>
        </form>
      </Modal>

      <FolderBrowserModal
        open={browseField != null}
        initialPath={browseField ? form[browseField] : ""}
        onClose={() => setBrowseField(null)}
        onSelect={(path) => {
          if (browseField) {
            setForm((prev) => ({ ...prev, [browseField]: path }));
          }
        }}
      />
    </div>
  );
}
