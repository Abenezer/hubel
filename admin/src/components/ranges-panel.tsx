"use client";

import { useState, type ReactNode } from "react";

import { StatusPill } from "@/components/status-pill";
import { fmtNumber } from "@/lib/format";
import type {
  RangeCreateInput,
  RangePatchInput,
  RangeRow,
  SurveyInput,
} from "@/lib/types";

type Dialog =
  | { kind: "create" }
  | { kind: "edit"; range: RangeRow }
  | { kind: "bulk" }
  | { kind: "reseed" }
  | null;

type CreateMode = "prefix" | "bounds";

export function RangesPanel({
  source,
  ranges,
  desiredState,
  onChanged,
}: {
  source: string;
  ranges: RangeRow[];
  desiredState: string;
  onChanged: () => void | Promise<void>;
}) {
  const [menuOpen, setMenuOpen] = useState(false);
  const [dialog, setDialog] = useState<Dialog>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const base = `/api/admin/sources/${encodeURIComponent(source)}`;

  function open(next: Dialog) {
    setError(null);
    setMenuOpen(false);
    setDialog(next);
  }

  return (
    <section className="overflow-hidden rounded-lg border border-slate-200 bg-white">
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-200 px-4 py-3">
        <div>
          <div className="text-sm font-semibold">Ranges</div>
          <p className="text-xs text-slate-500">
            Queued TIN blocks. The worker re-reads the row every TIN, so edits apply live.
          </p>
        </div>
        <div className="flex items-center gap-2">
          <div className="relative inline-flex">
            <button
              type="button"
              onClick={() => open({ kind: "create" })}
              className="rounded-l bg-emerald-700 px-3 py-1.5 text-sm font-medium text-white"
            >
              Add range
            </button>
            <button
              type="button"
              aria-label="More add options"
              onClick={() => setMenuOpen((value) => !value)}
              className="rounded-r border-l border-emerald-800 bg-emerald-700 px-2 py-1.5 text-sm text-white"
            >
              ▾
            </button>
            {menuOpen ? (
              <>
                <button
                  type="button"
                  aria-label="Close menu"
                  className="fixed inset-0 z-10 cursor-default"
                  onClick={() => setMenuOpen(false)}
                />
                <div className="absolute right-0 top-full z-20 mt-1 w-44 overflow-hidden rounded border border-slate-200 bg-white shadow-lg">
                  <button
                    type="button"
                    onClick={() => open({ kind: "bulk" })}
                    className="block w-full px-3 py-2 text-left text-sm hover:bg-slate-50"
                  >
                    Add multiple…
                  </button>
                </div>
              </>
            ) : null}
          </div>
          <button
            type="button"
            onClick={() => open({ kind: "reseed" })}
            disabled={desiredState === "running"}
            title={desiredState === "running" ? "Stop the crawler first" : undefined}
            className="rounded border border-slate-300 px-3 py-1.5 text-sm text-slate-700 disabled:opacity-50"
          >
            Reseed…
          </button>
        </div>
      </div>

      {error && !dialog ? (
        <p className="border-b border-slate-100 bg-red-50 px-4 py-2 text-xs text-red-700">{error}</p>
      ) : null}

      <div className="overflow-x-auto">
        <table className="w-full text-sm">
          <thead className="bg-slate-50 text-left text-xs uppercase tracking-wide text-slate-500">
            <tr>
              <th className="px-4 py-2">Name</th>
              <th className="px-4 py-2">Status</th>
              <th className="px-4 py-2">Range</th>
              <th className="px-4 py-2">Cursor</th>
              <th className="px-4 py-2">Probes</th>
              <th className="px-4 py-2">Hits</th>
              <th className="px-4 py-2 text-right">Actions</th>
            </tr>
          </thead>
          <tbody>
            {ranges.map((range) => (
              <tr key={range.id} className="border-t border-slate-100">
                <td className="px-4 py-2">{range.name}</td>
                <td className="px-4 py-2">
                  <StatusPill label={range.status} />
                </td>
                <td className="px-4 py-2 font-mono text-xs">
                  {formatTIN(range.start_tin)}–{formatTIN(range.end_tin)}
                </td>
                <td className="px-4 py-2 font-mono text-xs">
                  {formatTIN(range.last_tin)}
                </td>
                <td className="px-4 py-2 tabular-nums">{fmtNumber(range.probe_count)}</td>
                <td className="px-4 py-2 tabular-nums">{fmtNumber(range.hit_count)}</td>
                <td className="px-4 py-2 text-right">
                  <div className="flex justify-end gap-2">
                    <button
                      type="button"
                      onClick={() => open({ kind: "edit", range })}
                      className="rounded border border-slate-300 px-2 py-1 text-xs text-slate-700"
                    >
                      Edit
                    </button>
                    <button
                      type="button"
                      onClick={async () => {
                        if (
                          !window.confirm(
                            `Delete ${range.name}? Its counters are lost; probe history and companies are kept.`,
                          )
                        ) {
                          return;
                        }
                        setBusy(true);
                        setError(null);
                        const result = await request(`${base}/ranges/${range.id}`, "DELETE");
                        setBusy(false);
                        if (!result.ok) {
                          setError(result.detail ?? "Delete failed");
                          return;
                        }
                        await onChanged();
                      }}
                      disabled={busy}
                      className="rounded border border-red-300 px-2 py-1 text-xs text-red-700 disabled:opacity-50"
                    >
                      Delete
                    </button>
                  </div>
                </td>
              </tr>
            ))}
            {ranges.length === 0 ? (
              <tr>
                <td className="px-4 py-6 text-center text-slate-500" colSpan={7}>
                  No ranges yet. Add one, or reseed from a survey.
                </td>
              </tr>
            ) : null}
          </tbody>
        </table>
      </div>

      {dialog?.kind === "create" ? (
        <CreateRangeDialog
          base={base}
          ranges={ranges}
          onClose={() => setDialog(null)}
          onDone={async () => {
            setDialog(null);
            await onChanged();
          }}
        />
      ) : null}

      {dialog?.kind === "edit" ? (
        <EditRangeDialog
          base={base}
          range={dialog.range}
          onClose={() => setDialog(null)}
          onDone={async () => {
            setDialog(null);
            await onChanged();
          }}
        />
      ) : null}

      {dialog?.kind === "bulk" ? (
        <BulkRangeDialog
          base={base}
          ranges={ranges}
          onClose={() => setDialog(null)}
          onRefresh={onChanged}
          onDone={async () => {
            setDialog(null);
            await onChanged();
          }}
        />
      ) : null}

      {dialog?.kind === "reseed" ? (
        <ReseedDialog
          base={base}
          onClose={() => setDialog(null)}
          onDone={async () => {
            setDialog(null);
            await onChanged();
          }}
        />
      ) : null}
    </section>
  );
}

function CreateRangeDialog({
  base,
  ranges,
  onClose,
  onDone,
}: {
  base: string;
  ranges: RangeRow[];
  onClose: () => void;
  onDone: () => void | Promise<void>;
}) {
  const [mode, setMode] = useState<CreateMode>("prefix");
  const [prefix, setPrefix] = useState("");
  const [start, setStart] = useState("");
  const [end, setEnd] = useState("");
  const [name, setName] = useState("");
  const [priority, setPriority] = useState("10");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const expanded = mode === "prefix" ? expandPrefix(prefix) : null;
  const bounds =
    mode === "prefix"
      ? expanded
      : /^\d{10}$/.test(start.trim()) && /^\d{10}$/.test(end.trim())
        ? { start: Number(start), end: Number(end) }
        : null;

  const overlap = bounds
    ? ranges.find((range) => range.start_tin <= bounds.end && bounds.start <= range.end_tin) ?? null
    : null;

  async function submit() {
    setError(null);
    if (!bounds) {
      setError("Enter a four-digit prefix or two ten-digit bounds.");
      return;
    }
    if (bounds.start > bounds.end) {
      setError("Start must not exceed end.");
      return;
    }
    if (bounds.end - bounds.start + 1 > 1_000_000) {
      setError("A range must not be wider than 1,000,000 TINs.");
      return;
    }
    if (overlap && !window.confirm(`This overlaps ${overlap.name}. Add it anyway?`)) {
      return;
    }

    const payload: RangeCreateInput =
      mode === "prefix" ? { prefix: prefix.trim() } : { start_tin: bounds.start, end_tin: bounds.end };
    if (name.trim()) payload.name = name.trim();
    const parsedPriority = Number(priority);
    if (!Number.isInteger(parsedPriority) || parsedPriority < 0 || parsedPriority > 1000) {
      setError("Priority must be a whole number between 0 and 1000.");
      return;
    }
    payload.priority = parsedPriority;

    setBusy(true);
    const result = await request(`${base}/ranges`, "POST", payload);
    setBusy(false);
    if (!result.ok) {
      setError(result.detail ?? "Create failed");
      return;
    }
    await onDone();
  }

  return (
    <Modal title="Add range" onClose={onClose}>
      <div className="flex gap-2">
        <ModeButton active={mode === "prefix"} onClick={() => setMode("prefix")}>
          TIN prefix
        </ModeButton>
        <ModeButton active={mode === "bounds"} onClick={() => setMode("bounds")}>
          Start / end
        </ModeButton>
      </div>

      {mode === "prefix" ? (
        <Field label="Prefix" hint="4–9 digits. 0067 covers 0067000000–0067999999.">
          <input
            value={prefix}
            onChange={(event) => setPrefix(event.target.value)}
            placeholder="0067"
            className="w-full rounded border border-slate-300 px-3 py-2 font-mono text-sm"
            autoFocus
          />
        </Field>
      ) : (
        <div className="grid grid-cols-2 gap-3">
          <Field label="Start TIN">
            <input
              value={start}
              onChange={(event) => setStart(event.target.value)}
              placeholder="0067000000"
              className="w-full rounded border border-slate-300 px-3 py-2 font-mono text-sm"
              autoFocus
            />
          </Field>
          <Field label="End TIN">
            <input
              value={end}
              onChange={(event) => setEnd(event.target.value)}
              placeholder="0067999999"
              className="w-full rounded border border-slate-300 px-3 py-2 font-mono text-sm"
            />
          </Field>
        </div>
      )}

      <div className="rounded bg-slate-50 px-3 py-2 text-xs text-slate-600">
        {bounds
          ? `${formatTIN(bounds.start)}–${formatTIN(bounds.end)} · ${fmtNumber(
              bounds.end - bounds.start + 1,
            )} TINs`
          : "Enter a valid prefix or bounds to see the range."}
      </div>

      <div className="grid grid-cols-2 gap-3">
        <Field label="Name" hint="Optional; defaults to manual-<start>-<end>.">
          <input
            value={name}
            onChange={(event) => setName(event.target.value)}
            className="w-full rounded border border-slate-300 px-3 py-2 text-sm"
          />
        </Field>
        <Field label="Priority" hint="Lower runs first.">
          <input
            value={priority}
            onChange={(event) => setPriority(event.target.value)}
            className="w-full rounded border border-slate-300 px-3 py-2 text-sm"
          />
        </Field>
      </div>

      {error ? <p className="text-xs text-red-700">{error}</p> : null}
      <DialogActions busy={busy} onCancel={onClose} onSubmit={submit} submitLabel="Add range" />
    </Modal>
  );
}

function EditRangeDialog({
  base,
  range,
  onClose,
  onDone,
}: {
  base: string;
  range: RangeRow;
  onClose: () => void;
  onDone: () => void | Promise<void>;
}) {
  const [name, setName] = useState(range.name);
  const [start, setStart] = useState(formatTIN(range.start_tin));
  const [end, setEnd] = useState(formatTIN(range.end_tin));
  const [priority, setPriority] = useState(String(range.priority));
  const [status, setStatus] = useState(
    range.status === "queued" || range.status === "paused" ? range.status : "keep",
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit() {
    setError(null);
    if (!/^\d{10}$/.test(start.trim()) || !/^\d{10}$/.test(end.trim())) {
      setError("Bounds must be ten-digit TINs.");
      return;
    }
    const parsedPriority = Number(priority);
    if (!Number.isInteger(parsedPriority) || parsedPriority < 0 || parsedPriority > 1000) {
      setError("Priority must be a whole number between 0 and 1000.");
      return;
    }
    const payload: RangePatchInput = {
      name: name.trim(),
      start_tin: Number(start),
      end_tin: Number(end),
      priority: parsedPriority,
    };
    if (status === "queued" || status === "paused") {
      payload.status = status;
    }
    if (!payload.name) {
      setError("Name is required.");
      return;
    }
    if (payload.start_tin! > payload.end_tin!) {
      setError("Start must not exceed end.");
      return;
    }
    if (payload.end_tin! - payload.start_tin! + 1 > 1_000_000) {
      setError("A range must not be wider than 1,000,000 TINs.");
      return;
    }

    setBusy(true);
    const result = await request(`${base}/ranges/${range.id}`, "PATCH", payload);
    setBusy(false);
    if (!result.ok) {
      setError(result.detail ?? "Update failed");
      return;
    }
    await onDone();
  }

  return (
    <Modal title="Edit range" onClose={onClose}>
      <Field label="Name">
        <input
          value={name}
          onChange={(event) => setName(event.target.value)}
          className="w-full rounded border border-slate-300 px-3 py-2 text-sm"
        />
      </Field>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Start TIN">
          <input
            value={start}
            onChange={(event) => setStart(event.target.value)}
            className="w-full rounded border border-slate-300 px-3 py-2 font-mono text-sm"
          />
        </Field>
        <Field label="End TIN">
          <input
            value={end}
            onChange={(event) => setEnd(event.target.value)}
            className="w-full rounded border border-slate-300 px-3 py-2 font-mono text-sm"
          />
        </Field>
      </div>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Priority">
          <input
            value={priority}
            onChange={(event) => setPriority(event.target.value)}
            className="w-full rounded border border-slate-300 px-3 py-2 text-sm"
          />
        </Field>
        <Field label="Status">
          <select
            value={status}
            onChange={(event) => setStatus(event.target.value)}
            className="w-full rounded border border-slate-300 px-3 py-2 text-sm"
          >
            {status === "keep" ? (
              <option value="keep">keep {range.status}</option>
            ) : null}
            <option value="queued">queued</option>
            <option value="paused">paused</option>
          </select>
        </Field>
      </div>
      <p className="rounded bg-slate-50 px-3 py-2 text-xs text-slate-600">
        Cursor {formatTIN(range.last_tin)} is clamped into the new bounds.
      </p>
      {error ? <p className="text-xs text-red-700">{error}</p> : null}
      <DialogActions busy={busy} onCancel={onClose} onSubmit={submit} submitLabel="Save" />
    </Modal>
  );
}

function BulkRangeDialog({
  base,
  ranges,
  onClose,
  onDone,
  onRefresh,
}: {
  base: string;
  ranges: RangeRow[];
  onClose: () => void;
  onDone: () => void | Promise<void>;
  onRefresh: () => void | Promise<void>;
}) {
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit() {
    setError(null);
    const lines = text
      .split("\n")
      .map((line) => line.trim())
      .filter(Boolean);
    if (lines.length === 0) {
      setError("Paste at least one prefix or start-end pair.");
      return;
    }

    const parsed = lines.map(parseBulkLine);
    const overlaps: string[] = [];
    for (const entry of parsed) {
      if (typeof entry === "string") continue;
      const match = ranges.find(
        (range) => range.start_tin <= entry.end_tin! && entry.start_tin! <= range.end_tin,
      );
      if (match) {
        overlaps.push(`${entry.prefix ?? `${entry.start_tin}-${entry.end_tin}`} overlaps ${match.name}`);
      }
    }
    if (overlaps.length > 0 && !window.confirm(`${overlaps.length} range(s) overlap existing ranges. Add anyway?`)) {
      return;
    }

    setBusy(true);
    const failures: string[] = [];
    for (let i = 0; i < lines.length; i++) {
      const payload = parsed[i];
      if (typeof payload === "string") {
        failures.push(payload);
        continue;
      }
      if (payload.start_tin! > payload.end_tin!) {
        failures.push(`${lines[i]}: start exceeds end`);
        continue;
      }
      const result = await request(`${base}/ranges`, "POST", payload);
      if (!result.ok) {
        failures.push(`${lines[i]}: ${result.detail ?? "failed"}`);
      }
    }
    setBusy(false);
    if (failures.length > 0) {
      setError(failures.join("\n"));
      await onRefresh();
      return;
    }
    await onDone();
  }

  return (
    <Modal title="Add multiple ranges" onClose={onClose}>
      <Field label="One per line" hint="A four-digit prefix, or 0067000000-0067999999.">
        <textarea
          value={text}
          onChange={(event) => setText(event.target.value)}
          rows={6}
          placeholder={"0067\n0068\n0044"}
          className="w-full rounded border border-slate-300 px-3 py-2 font-mono text-sm"
          autoFocus
        />
      </Field>
      {error ? <p className="whitespace-pre-wrap text-xs text-red-700">{error}</p> : null}
      <DialogActions busy={busy} onCancel={onClose} onSubmit={submit} submitLabel="Add ranges" />
    </Modal>
  );
}

function ReseedDialog({
  base,
  onClose,
  onDone,
}: {
  base: string;
  onClose: () => void;
  onDone: () => void | Promise<void>;
}) {
  const [tokens, setTokens] = useState("");
  const [samples, setSamples] = useState("100");
  const [minHitRate, setMinHitRate] = useState("0.20");
  const [refine, setRefine] = useState(true);
  const [seed, setSeed] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit() {
    setError(null);
    const anchors: number[] = [];
    for (const token of tokens.split(/[\s,]+/).filter(Boolean)) {
      const anchor = parseAnchorToken(token);
      if (anchor === null) {
        setError(`Cannot read ${token}; use a 4-9 digit prefix or a 10-digit TIN.`);
        return;
      }
      anchors.push(anchor);
    }

    const payload: SurveyInput = {
      samples: Number(samples),
      min_hit_rate: Number(minHitRate),
      refine,
      seed,
    };
    if (anchors.length > 0) payload.anchors = anchors;
    if (!Number.isInteger(payload.samples) || payload.samples! < 1) {
      setError("Samples must be a positive integer.");
      return;
    }

    setBusy(true);
    const result = await request(`${base}/survey`, "POST", payload);
    setBusy(false);
    if (!result.ok) {
      setError(result.detail ?? "Reseed failed");
      return;
    }
    await onDone();
  }

  return (
    <Modal title="Reseed from survey" onClose={onClose}>
      <Field
        label="Prefixes or anchors"
        hint="Blank uses the 17 standard anchors. Each prefix probes from its block start."
      >
        <textarea
          value={tokens}
          onChange={(event) => setTokens(event.target.value)}
          rows={3}
          placeholder="0067 0068 0044"
          className="w-full rounded border border-slate-300 px-3 py-2 font-mono text-sm"
          autoFocus
        />
      </Field>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Samples per anchor">
          <input
            value={samples}
            onChange={(event) => setSamples(event.target.value)}
            className="w-full rounded border border-slate-300 px-3 py-2 text-sm"
          />
        </Field>
        <Field label="Min hit rate">
          <input
            value={minHitRate}
            onChange={(event) => setMinHitRate(event.target.value)}
            className="w-full rounded border border-slate-300 px-3 py-2 text-sm"
          />
        </Field>
      </div>
      <label className="flex items-center gap-2 text-sm text-slate-700">
        <input type="checkbox" checked={refine} onChange={(event) => setRefine(event.target.checked)} />
        Refine boundaries
      </label>
      <label className="flex items-center gap-2 text-sm text-slate-700">
        <input type="checkbox" checked={seed} onChange={(event) => setSeed(event.target.checked)} />
        Seed ranges from the result
      </label>
      <p className="rounded bg-amber-50 px-3 py-2 text-xs text-amber-800">
        The survey runs in the worker and takes up to ~30 minutes. The result appears in Commands.
      </p>
      {error ? <p className="whitespace-pre-wrap text-xs text-red-700">{error}</p> : null}
      <DialogActions busy={busy} onCancel={onClose} onSubmit={submit} submitLabel="Run survey" />
    </Modal>
  );
}

function Modal({
  title,
  onClose,
  children,
}: {
  title: string;
  onClose: () => void;
  children: ReactNode;
}) {
  return (
    <div className="fixed inset-0 z-40 flex items-start justify-center bg-slate-900/40 p-4 sm:p-8">
      <div className="w-full max-w-lg rounded-lg bg-white shadow-xl">
        <div className="flex items-center justify-between border-b border-slate-200 px-4 py-3">
          <h2 className="text-sm font-semibold">{title}</h2>
          <button type="button" onClick={onClose} className="text-lg text-slate-500" aria-label="Close">
            ×
          </button>
        </div>
        <div className="space-y-4 p-4">{children}</div>
      </div>
    </div>
  );
}

function Field({
  label,
  hint,
  children,
}: {
  label: string;
  hint?: string;
  children: ReactNode;
}) {
  return (
    <label className="block space-y-1">
      <span className="text-xs font-medium uppercase tracking-wide text-slate-500">{label}</span>
      {children}
      {hint ? <span className="block text-xs text-slate-500">{hint}</span> : null}
    </label>
  );
}

function ModeButton({
  active,
  onClick,
  children,
}: {
  active: boolean;
  onClick: () => void;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={`rounded border px-3 py-1.5 text-sm ${
        active
          ? "border-emerald-700 bg-emerald-50 text-emerald-800"
          : "border-slate-300 text-slate-700"
      }`}
    >
      {children}
    </button>
  );
}

function DialogActions({
  busy,
  onCancel,
  onSubmit,
  submitLabel,
}: {
  busy: boolean;
  onCancel: () => void;
  onSubmit: () => void;
  submitLabel: string;
}) {
  return (
    <div className="flex justify-end gap-2 pt-2">
      <button
        type="button"
        onClick={onCancel}
        disabled={busy}
        className="rounded border border-slate-300 px-3 py-1.5 text-sm text-slate-700 disabled:opacity-50"
      >
        Cancel
      </button>
      <button
        type="button"
        onClick={onSubmit}
        disabled={busy}
        className="rounded bg-emerald-700 px-3 py-1.5 text-sm font-medium text-white disabled:opacity-50"
      >
        {busy ? "Working…" : submitLabel}
      </button>
    </div>
  );
}

async function request(
  url: string,
  method: string,
  body?: unknown,
): Promise<{ ok: boolean; detail?: string }> {
  try {
    const response = await fetch(url, {
      method,
      headers: body === undefined ? undefined : { "content-type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    if (response.ok) {
      return { ok: true };
    }
    const payload = (await response.json().catch(() => null)) as
      | { detail?: string; error?: { detail?: string } }
      | null;
    return {
      ok: false,
      detail: payload?.error?.detail ?? payload?.detail ?? `Request failed (${response.status})`,
    };
  } catch {
    return { ok: false, detail: "Network error" };
  }
}

function expandPrefix(value: string): { start: number; end: number } | null {
  const prefix = value.trim();
  if (!/^\d{4,9}$/.test(prefix)) return null;
  const step = 10 ** (10 - prefix.length);
  const start = Number(prefix) * step;
  return { start, end: start + step - 1 };
}

function parseAnchorToken(token: string): number | null {
  if (/^\d{10}$/.test(token)) return Number(token);
  const expanded = expandPrefix(token);
  return expanded ? expanded.start : null;
}

function parseBulkLine(line: string): RangeCreateInput | string {
  const bounds = line.match(/^(\d{10})\s*-\s*(\d{10})$/);
  if (bounds) {
    return { start_tin: Number(bounds[1]), end_tin: Number(bounds[2]) };
  }
  if (/^\d{4,9}$/.test(line)) {
    return { prefix: line };
  }
  return `Cannot read ${line}; use a 4-9 digit prefix or 10-digit start-end.`;
}

function formatTIN(value: number): string {
  return String(value).padStart(10, "0");
}
