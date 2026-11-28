export function fmtNumber(value: number | null | undefined): string {
  if (value === null || value === undefined) return "—";
  return new Intl.NumberFormat("en-US").format(value);
}

export function fmtDateTime(value?: string | null): string {
  if (!value) return "—";
  return new Date(value).toLocaleString("en-US", {
    dateStyle: "medium",
    timeStyle: "short",
    timeZone: "UTC",
  }) + " UTC";
}

export function fmtDate(value?: string | null): string {
  if (!value) return "—";
  return new Date(value).toLocaleDateString("en-US", {
    dateStyle: "medium",
    timeZone: "UTC",
  });
}

export function fmtPercent(part: number, total: number): string {
  if (!total) return "0%";
  return `${((part / total) * 100).toFixed(1)}%`;
}

export function fmtValue(value: unknown): string {
  if (value === null || value === undefined) return "—";
  if (typeof value === "string") return value;
  try {
    return JSON.stringify(value);
  } catch {
    return String(value);
  }
}

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/** Range audit results are JSON; show the action and name instead of raw JSON. */
export function fmtCommandResult(value?: string | null): string {
  if (!value) return "—";
  try {
    const parsed = JSON.parse(value) as { action?: unknown; name?: unknown };
    if (parsed && typeof parsed === "object" && typeof parsed.action === "string") {
      return typeof parsed.name === "string" ? `${parsed.action} ${parsed.name}` : parsed.action;
    }
  } catch {
    // Plain-text results predate the JSON form.
  }
  return value;
}
