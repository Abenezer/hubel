"use client";

import { useCallback, useEffect, useState } from "react";

import { StatusPill } from "@/components/status-pill";
import { fmtDateTime, fmtNumber } from "@/lib/format";
import type { SourceStatus } from "@/lib/types";

type Action = { command: string; at: number; expired: boolean };

export function SourceStatusPanel({
  source,
  initial,
}: {
  source: string;
  initial: SourceStatus;
}) {
  const [status, setStatus] = useState<SourceStatus>(initial);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [action, setAction] = useState<Action | null>(null);

  const refresh = useCallback(async () => {
    try {
      const response = await fetch(
        `/api/admin/sources/${encodeURIComponent(source)}/status`,
        { cache: "no-store" },
      );
      if (!response.ok) {
        setError(`Status refresh failed (${response.status})`);
        return;
      }
      const body = (await response.json()) as { data: SourceStatus };
      setStatus(body.data);
      setError(null);
    } catch {
      setError("Network error while refreshing status");
    }
  }, [source]);

  useEffect(() => {
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") {
        void refresh();
      }
    }, 5000);
    const onVisible = () => {
      if (document.visibilityState === "visible") {
        void refresh();
      }
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [refresh]);

  useEffect(() => {
    if (!action || action.expired) return;
    const at = action.at;
    const timer = window.setTimeout(() => {
      setAction((current) =>
        current && current.at === at ? { ...current, expired: true } : current,
      );
    }, 30000);
    return () => window.clearTimeout(timer);
  }, [action]);

  async function send(command: string, args: Record<string, unknown> = {}, reason = "") {
    setBusy(command);
    setError(null);
    const at = Date.now();
    try {
      const response = await fetch(
        `/api/admin/sources/${encodeURIComponent(source)}/commands`,
        {
          method: "POST",
          headers: { "content-type": "application/json" },
          body: JSON.stringify({ command, args, reason }),
        },
      );
      const body = (await response.json().catch(() => null)) as
        | { error?: { detail?: string }; detail?: string }
        | null;
      if (!response.ok) {
        setError(body?.error?.detail ?? body?.detail ?? `Command failed (${response.status})`);
        setBusy(null);
        return;
      }
      setAction({ command, at, expired: false });
      await refresh();
    } catch {
      setError("Network error while sending the command");
    } finally {
      setBusy(null);
    }
  }

  const envDisabled = status.worker?.online === true && status.worker.env_enabled === false;
  const latest = status.latest_run;
  const incomplete = latest && (latest.run.status === "running" || latest.run.status === "paused");
  const isEtrade = "due_probes" in status.queue;

  let actionLine: string | null = null;
  if (action) {
    const matched = status.commands.find(
      (command) =>
        command.command === action.command &&
        new Date(command.requested_at).getTime() >= action.at - 5000,
    );
    if (matched?.consumed_at) {
      actionLine = `${action.command} consumed (${matched.result ?? "done"})`;
    } else if (action.expired) {
      actionLine = `${action.command} queued — worker ${
        status.worker?.online ? "has not consumed it yet" : "offline"
      }`;
    } else {
      actionLine = `${action.command} requested…`;
    }
  }

  function start() {
    if (envDisabled) return;
    if (incomplete && !window.confirm("An incomplete run exists. Resume it?")) return;
    void send("start", { mode: "auto" });
  }

  function startNew() {
    const message =
      "Cancel the incomplete run and abandon its queued work? A fresh run will be created.";
    if (window.confirm(message)) void send("start", { mode: "new" });
  }

  function stop() {
    const message =
      status.kind === "page"
        ? "Stop cancels the current run. Queued work stays in the old run and is not carried into the next run."
        : "Stop prevents the worker from claiming new work. Ranges and probe state persist.";
    if (window.confirm(message)) void send("stop");
  }

  return (
    <div className="space-y-6">
      <section className="rounded-lg border border-slate-200 bg-white p-4">
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="space-y-1">
            <div className="flex flex-wrap items-center gap-2">
              <StatusPill label={status.control.desired_state} />
              {status.worker ? (
                <>
                  <StatusPill label={status.worker.online ? "online" : "offline"} />
                  <span className="text-xs text-slate-500">
                    mode {status.worker.mode} · worker {status.worker.worker_id}
                  </span>
                </>
              ) : (
                <span className="text-xs text-slate-500">worker has never reported</span>
              )}
            </div>
            <p className="text-xs text-slate-500">
              Desired state set by {status.control.updated_by} at{" "}
              {fmtDateTime(status.control.updated_at)} · version {status.control.version}
            </p>
            {status.control.note ? (
              <p className="text-xs text-slate-600">Note: {status.control.note}</p>
            ) : null}
            {status.worker?.note ? (
              <p className="text-xs text-slate-600">Worker note: {status.worker.note}</p>
            ) : null}
            <p className="text-xs text-slate-500">
              Worker last seen {fmtDateTime(status.worker?.last_seen)}
            </p>
          </div>

          <div className="flex flex-wrap gap-2">
            <button
              type="button"
              onClick={start}
              disabled={busy !== null || envDisabled}
              className="rounded bg-emerald-700 px-3 py-1.5 text-sm font-medium text-white disabled:opacity-50"
            >
              Start
            </button>
            <button
              type="button"
              onClick={() => void send("pause")}
              disabled={busy !== null}
              className="rounded border border-amber-300 px-3 py-1.5 text-sm font-medium text-amber-800 disabled:opacity-50"
            >
              Pause
            </button>
            <button
              type="button"
              onClick={stop}
              disabled={busy !== null}
              className="rounded border border-red-300 px-3 py-1.5 text-sm font-medium text-red-700 disabled:opacity-50"
            >
              Stop
            </button>
            {status.kind === "page" ? (
              <button
                type="button"
                onClick={startNew}
                disabled={busy !== null || envDisabled}
                className="rounded border border-slate-300 px-3 py-1.5 text-sm text-slate-700 disabled:opacity-50"
              >
                Start new run
              </button>
            ) : null}
            {status.supports_retry ? (
              <button
                type="button"
                onClick={() => void send("retry")}
                disabled={busy !== null}
                className="rounded border border-slate-300 px-3 py-1.5 text-sm text-slate-700 disabled:opacity-50"
              >
                Retry failed
              </button>
            ) : null}
            {status.supports_reindex ? (
              <button
                type="button"
                onClick={() => void send("reindex")}
                disabled={busy !== null}
                className="rounded border border-slate-300 px-3 py-1.5 text-sm text-slate-700 disabled:opacity-50"
              >
                Reindex
              </button>
            ) : null}
          </div>
        </div>

        {envDisabled ? (
          <p className="mt-3 rounded bg-red-50 px-3 py-2 text-xs text-red-700">
            CRAWLER_ENABLED=false in the worker environment. Start is disabled until the worker is
            restarted without it.
          </p>
        ) : null}
        {actionLine ? <p className="mt-3 text-xs text-slate-600">{actionLine}</p> : null}
        {error ? <p className="mt-3 text-xs text-red-700">{error}</p> : null}
      </section>

      <section className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
        <Metric label="Today requests" value={fmtNumber(status.today.http_requests)} />
        <Metric label="Budget" value={fmtNumber(status.today.budget)} />
        <Metric label="Queued" value={fmtNumber(status.queue.queued)} />
        <Metric label="Running" value={fmtNumber(status.queue.running)} />
        <Metric label="Failed" value={fmtNumber(status.queue.failed)} />
        <Metric label="Skipped" value={fmtNumber(status.queue.skipped)} />
        <Metric label="Throughput/s" value={status.throughput_per_second.toFixed(2)} />
        <Metric label="ETA" value={status.eta ? fmtDateTime(status.eta) : "—"} />
        {isEtrade ? (
          <Metric label="Due probes" value={fmtNumber((status.queue as { due_probes: number }).due_probes)} />
        ) : null}
      </section>

      {latest ? (
        <section className="rounded-lg border border-slate-200 bg-white">
          <div className="border-b border-slate-200 px-4 py-3 text-sm font-semibold">
            Latest run{" "}
            <span className="ml-2 font-mono text-xs text-slate-500">{latest.run.id}</span>
          </div>
          <div className="grid grid-cols-2 gap-3 p-4 sm:grid-cols-4">
            <Metric label="Status" value={latest.run.status} />
            <Metric label="Started" value={fmtDateTime(latest.started_at)} />
            <Metric label="Heartbeat" value={fmtDateTime(latest.last_heartbeat_at)} />
            <Metric label="Requests" value={fmtNumber(latest.counters.requests ?? 0)} />
            <Metric label="Index done" value={fmtNumber(latest.counters.index_done ?? 0)} />
            <Metric label="Detail done" value={fmtNumber(latest.counters.detail_done ?? 0)} />
            <Metric label="New" value={fmtNumber(latest.counters.new ?? 0)} />
            <Metric label="Updated" value={fmtNumber(latest.counters.updated ?? 0)} />
          </div>
          {Object.keys(latest.errors ?? {}).length > 0 ? (
            <ul className="border-t border-slate-100 px-4 py-2 text-xs text-red-700">
              {Object.entries(latest.errors).map(([message, count]) => (
                <li key={message}>
                  {count} × {message}
                </li>
              ))}
            </ul>
          ) : null}
        </section>
      ) : null}

      {status.ranges && status.ranges.length > 0 ? (
        <section className="overflow-hidden rounded-lg border border-slate-200 bg-white">
          <div className="border-b border-slate-200 px-4 py-3 text-sm font-semibold">Ranges</div>
          <table className="w-full text-sm">
            <thead className="bg-slate-50 text-left text-xs uppercase tracking-wide text-slate-500">
              <tr>
                <th className="px-4 py-2">Name</th>
                <th className="px-4 py-2">Status</th>
                <th className="px-4 py-2">Cursor</th>
                <th className="px-4 py-2">Probes</th>
                <th className="px-4 py-2">Hits</th>
              </tr>
            </thead>
            <tbody>
              {status.ranges.map((range) => (
                <tr key={range.id} className="border-t border-slate-100">
                  <td className="px-4 py-2">{range.name}</td>
                  <td className="px-4 py-2">{range.status}</td>
                  <td className="px-4 py-2 font-mono text-xs">
                    {range.last_tin} / {range.end_tin}
                  </td>
                  <td className="px-4 py-2 tabular-nums">{fmtNumber(range.probe_count)}</td>
                  <td className="px-4 py-2 tabular-nums">{fmtNumber(range.hit_count)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </section>
      ) : null}

      {status.recent_errors && status.recent_errors.length > 0 ? (
        <section className="overflow-hidden rounded-lg border border-slate-200 bg-white">
          <div className="border-b border-slate-200 px-4 py-3 text-sm font-semibold">Recent errors</div>
          <table className="w-full text-sm">
            <thead className="bg-slate-50 text-left text-xs uppercase tracking-wide text-slate-500">
              <tr>
                <th className="px-4 py-2">TIN</th>
                <th className="px-4 py-2">HTTP</th>
                <th className="px-4 py-2">Error</th>
                <th className="px-4 py-2">Next attempt</th>
              </tr>
            </thead>
            <tbody>
              {status.recent_errors.map((probe) => (
                <tr key={probe.tin} className="border-t border-slate-100">
                  <td className="px-4 py-2 font-mono text-xs">{probe.tin}</td>
                  <td className="px-4 py-2">{probe.last_http_status ?? "—"}</td>
                  <td className="px-4 py-2 text-xs text-red-700">{probe.last_error ?? "—"}</td>
                  <td className="px-4 py-2 text-xs text-slate-500">
                    {fmtDateTime(probe.next_attempt_at)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </section>
      ) : null}

      <section className="overflow-hidden rounded-lg border border-slate-200 bg-white">
        <div className="border-b border-slate-200 px-4 py-3 text-sm font-semibold">Commands</div>
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="bg-slate-50 text-left text-xs uppercase tracking-wide text-slate-500">
              <tr>
                <th className="px-4 py-2">Requested</th>
                <th className="px-4 py-2">Command</th>
                <th className="px-4 py-2">Actor</th>
                <th className="px-4 py-2">Consumed</th>
                <th className="px-4 py-2">Result</th>
              </tr>
            </thead>
            <tbody>
              {status.commands.map((command) => (
                <tr key={command.id} className="border-t border-slate-100">
                  <td className="px-4 py-2 text-xs text-slate-500">
                    {fmtDateTime(command.requested_at)}
                  </td>
                  <td className="px-4 py-2 font-medium">{command.command}</td>
                  <td className="px-4 py-2 font-mono text-xs">{command.requested_by}</td>
                  <td className="px-4 py-2 text-xs">
                    {command.consumed_at ? fmtDateTime(command.consumed_at) : "pending"}
                  </td>
                  <td className="px-4 py-2">
                    <span className="text-xs">{command.result ?? "—"}</span>
                    {command.error ? (
                      <div className="text-xs text-red-700">{command.error}</div>
                    ) : null}
                  </td>
                </tr>
              ))}
              {status.commands.length === 0 ? (
                <tr>
                  <td className="px-4 py-6 text-center text-slate-500" colSpan={5}>
                    No commands yet.
                  </td>
                </tr>
              ) : null}
            </tbody>
          </table>
        </div>
      </section>
    </div>
  );
}

function Metric({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-lg border border-slate-200 bg-white p-3">
      <div className="text-xs uppercase tracking-wide text-slate-500">{label}</div>
      <div className="mt-1 text-sm font-medium tabular-nums">{value}</div>
    </div>
  );
}
