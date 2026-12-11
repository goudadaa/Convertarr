import { useState, type FormEvent } from "react";
import { FolderOpen, FolderSearch, Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";
import { api } from "../api";
import type {
  Library,
  LibraryPriority,
  OutputMode,
  QualityTier,
  ScanStatusEvent,
  TargetCodec,
} from "../types";
import { FolderBrowserModal } from "./FolderBrowserModal";
import { Modal } from "./Modal";

interface LibrariesViewProps {
  libraries: Library[];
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

type LibraryForm = Omit<Library, "id" | "created_at" | "updated_at">;

const EMPTY_FORM: LibraryForm = {
  name: "",
  source_path: "",
  output_mode: "overwrite",
  destination_path: "",
  archive_path: "",
  target_codec: "hevc",
  priority: "normal",
  skip_if_already_hevc: true,
  min_bitrate_kbps: 0,
  min_file_size_mb: 0,
  min_savings_percent: 10.0,
  quality_tier: "balanced",
  keep_languages: ["eng", "und"],
  keep_default_audio: true,
  keep_forced_subs: true,
  extra_ffmpeg_args: "",
  enabled: true,
};

export function LibrariesView({ libraries, scanStatus, onRefresh }: LibrariesViewProps) {
  const [modalOpen, setModalOpen] = useState(false);
  const [editingId, setEditingId] = useState<number | null>(null);
  const [form, setForm] = useState<LibraryForm>(EMPTY_FORM);
  const [customLang, setCustomLang] = useState("");
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [browseField, setBrowseField] = useState<
    null | "source_path" | "destination_path" | "archive_path"
  >(null);

  const openCreate = () => {
    setEditingId(null);
    setForm(EMPTY_FORM);
    setCustomLang("");
    setError("");
    setModalOpen(true);
  };

  const openEdit = (lib: Library) => {
    setEditingId(lib.id);
    setForm({
      name: lib.name,
      source_path: lib.source_path,
      output_mode: lib.output_mode,
      destination_path: lib.destination_path,
      archive_path: lib.archive_path,
      target_codec: lib.target_codec || "hevc",
      priority: lib.priority || "normal",
      skip_if_already_hevc: lib.skip_if_already_hevc,
      min_bitrate_kbps: lib.min_bitrate_kbps,
      min_file_size_mb: lib.min_file_size_mb || 0,
      min_savings_percent: lib.min_savings_percent,
      quality_tier: lib.quality_tier,
      keep_languages: [...(lib.keep_languages || [])],
      keep_default_audio: lib.keep_default_audio,
      keep_forced_subs: lib.keep_forced_subs,
      extra_ffmpeg_args: lib.extra_ffmpeg_args || "",
      enabled: lib.enabled,
    });
    setCustomLang("");
    setError("");
    setModalOpen(true);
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

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-semibold text-slate-100">Media Libraries</h2>
          <p className="text-xs text-slate-400">
            Define watch folders, commit strategies, pre-filter thresholds, and stream retention policies.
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
            Create your first library to start discovering media files for H.265 conversion.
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
                      Tier: {lib.quality_tier.replace("_", " ")}
                    </span>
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
      >
        <form onSubmit={handleSubmit} className="space-y-4">
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-300">Name</label>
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
              </select>
            </div>
          </div>

          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-300">Target Codec</label>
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
              <label className="mb-1 block text-xs font-medium text-slate-300">Queue Priority</label>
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
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-slate-300">
              Source Path (on Controller)
            </label>
            <div className="flex gap-2">
              <input
                required
                type="text"
                value={form.source_path}
                onChange={(e) => setForm({ ...form, source_path: e.target.value })}
                placeholder="/media/movies or D:\Media\Movies"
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

          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-300">Output Mode</label>
              <select
                value={form.output_mode}
                onChange={(e) =>
                  setForm({ ...form, output_mode: e.target.value as OutputMode })
                }
                className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100"
              >
                <option value="overwrite">Overwrite (Replace original)</option>
                <option value="mirror">Mirror (Write to destination)</option>
                <option value="archive">Archive (Move original, write .mkv)</option>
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
                  setForm({ ...form, min_file_size_mb: Math.max(0, Number(e.target.value) || 0) })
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

          {form.output_mode === "mirror" && (
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-300">
                Mirror Destination Path
              </label>
              <div className="flex gap-2">
                <input
                  required
                  type="text"
                  value={form.destination_path}
                  onChange={(e) => setForm({ ...form, destination_path: e.target.value })}
                  placeholder="/media/movies-hevc"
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
                Archive Originals Path
              </label>
              <div className="flex gap-2">
                <input
                  required
                  type="text"
                  value={form.archive_path}
                  onChange={(e) => setForm({ ...form, archive_path: e.target.value })}
                  placeholder="/media/archive"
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

          {/* Language retention */}
          <div className="space-y-2 rounded-xl border border-slate-800 bg-slate-950/60 p-3.5">
            <span className="block text-xs font-medium text-slate-300">
              Keep Audio & Subtitle Languages (ISO 639-2)
            </span>
            <div className="flex flex-wrap gap-3">
              {COMMON_LANGUAGES.map((lang) => (
                <label key={lang.code} className="flex items-center gap-2 text-xs text-slate-300">
                  <input
                    type="checkbox"
                    checked={form.keep_languages.includes(lang.code)}
                    onChange={() => toggleLanguage(lang.code)}
                    className="h-4 w-4 rounded border-slate-600 bg-slate-950"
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

          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
            <label className="flex items-center gap-2 text-xs text-slate-300">
              <input
                type="checkbox"
                checked={form.skip_if_already_hevc}
                onChange={(e) =>
                  setForm({ ...form, skip_if_already_hevc: e.target.checked })
                }
                className="h-4 w-4 rounded border-slate-600 bg-slate-950"
              />
              <span>
                {form.target_codec === "av1" ? "Skip if already AV1" : "Skip if already HEVC / AV1"}
              </span>
            </label>
            <label className="flex items-center gap-2 text-xs text-slate-300">
              <input
                type="checkbox"
                checked={form.keep_default_audio}
                onChange={(e) => setForm({ ...form, keep_default_audio: e.target.checked })}
                className="h-4 w-4 rounded border-slate-600 bg-slate-950"
              />
              <span>Always keep default audio stream</span>
            </label>
            <label className="flex items-center gap-2 text-xs text-slate-300">
              <input
                type="checkbox"
                checked={form.keep_forced_subs}
                onChange={(e) => setForm({ ...form, keep_forced_subs: e.target.checked })}
                className="h-4 w-4 rounded border-slate-600 bg-slate-950"
              />
              <span>Always keep forced subtitles</span>
            </label>
            <label className="flex items-center gap-2 text-xs text-slate-300">
              <input
                type="checkbox"
                checked={form.enabled}
                onChange={(e) => setForm({ ...form, enabled: e.target.checked })}
                className="h-4 w-4 rounded border-slate-600 bg-slate-950"
              />
              <span>Library enabled</span>
            </label>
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

          {error && (
            <p className="rounded-lg border border-rose-500/30 bg-rose-500/10 px-3 py-2 text-xs text-rose-300">
              {error}
            </p>
          )}

          <div className="flex justify-end gap-2 pt-2">
            <button
              type="button"
              onClick={() => setModalOpen(false)}
              className="rounded-lg border border-slate-700 bg-slate-800 px-4 py-2 text-sm text-slate-200 hover:bg-slate-700"
            >
              Cancel
            </button>
            <button
              type="submit"
              disabled={saving}
              className="rounded-lg bg-indigo-600 px-4 py-2 text-sm font-medium text-white hover:bg-indigo-500 disabled:opacity-50"
            >
              {saving ? "Saving..." : editingId != null ? "Save Changes" : "Create Library"}
            </button>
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
