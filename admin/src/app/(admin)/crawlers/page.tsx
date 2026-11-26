import Link from "next/link";

import { StatusPill } from "@/components/status-pill";
import { adminApiJson } from "@/lib/api";
import { fmtDateTime, fmtNumber } from "@/lib/format";
import type { APIData, CrawlerSource } from "@/lib/types";

export const dynamic = "force-dynamic";

export default async function CrawlersPage() {
  const { data } = await adminApiJson<APIData<CrawlerSource[]>>("/api/v1/admin/sources");

  return (
    <div className="space-y-4">
      <div>
        <h1 className="text-2xl font-semibold">Crawlers</h1>
        <p className="text-sm text-slate-600">
          Operator intent and the worker that is actually reporting it.
        </p>
      </div>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        {data.map((source) => (
          <Link
            key={source.source}
            href={`/crawlers/${source.source}`}
            className="rounded-lg border border-slate-200 bg-white p-4 hover:border-slate-300"
          >
            <div className="flex items-center justify-between gap-3">
              <div>
                <h2 className="text-lg font-semibold">{source.display_name}</h2>
                <p className="text-xs text-slate-500">
                  {source.source} · {source.kind} · trust {source.trust_rank}
                </p>
              </div>
              <StatusPill label={source.desired_state} />
            </div>
            <dl className="mt-4 grid grid-cols-2 gap-3 text-sm">
              <div>
                <dt className="text-xs uppercase tracking-wide text-slate-500">Worker</dt>
                <dd className="mt-1">
                  {source.worker ? (
                    <span className="flex items-center gap-2">
                      <StatusPill label={source.worker.online ? "online" : "offline"} />
                      <span className="text-xs text-slate-500">{source.worker.mode}</span>
                    </span>
                  ) : (
                    "never reported"
                  )}
                </dd>
              </div>
              <div>
                <dt className="text-xs uppercase tracking-wide text-slate-500">Last seen</dt>
                <dd className="mt-1 text-xs text-slate-600">
                  {fmtDateTime(source.worker?.last_seen)}
                </dd>
              </div>
              <div>
                <dt className="text-xs uppercase tracking-wide text-slate-500">Today</dt>
                <dd className="mt-1 tabular-nums">
                  {fmtNumber(source.today_http_requests)} / {fmtNumber(source.daily_budget)}
                </dd>
              </div>
              <div>
                <dt className="text-xs uppercase tracking-wide text-slate-500">Capabilities</dt>
                <dd className="mt-1 text-xs text-slate-600">
                  retry {source.supports_retry ? "yes" : "no"} · reindex{" "}
                  {source.supports_reindex ? "yes" : "no"}
                </dd>
              </div>
            </dl>
            {source.worker?.env_enabled === false ? (
              <p className="mt-3 rounded bg-red-50 px-2 py-1 text-xs text-red-700">
                Disabled by CRAWLER_ENABLED in the worker environment.
              </p>
            ) : null}
          </Link>
        ))}
      </div>
    </div>
  );
}
