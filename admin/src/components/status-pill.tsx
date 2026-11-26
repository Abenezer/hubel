const tones: Record<string, string> = {
  running: "bg-emerald-50 text-emerald-700 border-emerald-200",
  healthy: "bg-emerald-50 text-emerald-700 border-emerald-200",
  online: "bg-emerald-50 text-emerald-700 border-emerald-200",
  approved: "bg-emerald-50 text-emerald-700 border-emerald-200",
  paused: "bg-amber-50 text-amber-700 border-amber-200",
  pending: "bg-amber-50 text-amber-700 border-amber-200",
  queued: "bg-amber-50 text-amber-700 border-amber-200",
  stopped: "bg-slate-100 text-slate-700 border-slate-200",
  offline: "bg-slate-100 text-slate-600 border-slate-200",
  resolved: "bg-slate-100 text-slate-600 border-slate-200",
  disabled: "bg-red-50 text-red-700 border-red-200",
  error: "bg-red-50 text-red-700 border-red-200",
  failed: "bg-red-50 text-red-700 border-red-200",
  rejected: "bg-red-50 text-red-700 border-red-200",
  revoked: "bg-red-50 text-red-700 border-red-200",
  open: "bg-red-50 text-red-700 border-red-200",
};

export function StatusPill({ label }: { label: string }) {
  const tone = tones[label.toLowerCase()] ?? "bg-slate-100 text-slate-700 border-slate-200";
  return (
    <span className={`inline-flex items-center rounded-full border px-2 py-0.5 text-xs font-medium ${tone}`}>
      {label}
    </span>
  );
}
