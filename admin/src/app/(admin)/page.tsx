import Link from "next/link";

import { StatCard } from "@/components/stat-card";
import { StatusPill } from "@/components/status-pill";
import { adminApiJson } from "@/lib/api";
import { fmtNumber, fmtPercent } from "@/lib/format";
import type { APIData, Overview } from "@/lib/types";

export const dynamic = "force-dynamic";

export default async function OverviewPage() {
  const { data } = await adminApiJson<APIData<Overview>>("/api/v1/admin/overview");

  return (
    <div className="space-y-8">
      <div>
        <h1 className="text-2xl font-semibold">Overview</h1>
        <p className="text-sm text-slate-600">Company coverage and crawler health.</p>
      </div>

      <section className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <StatCard label="Active businesses" value={fmtNumber(data.businesses.total)} />
        <StatCard
          label="Claimed"
          value={fmtNumber(data.businesses.claimed)}
          hint={fmtPercent(data.businesses.claimed, data.businesses.total)}
        />
        <StatCard label="Unclaimed" value={fmtNumber(data.businesses.unclaimed)} />
        <StatCard label="Added today" value={fmtNumber(data.businesses.added_today)} />
        <StatCard label="Pending claims" value={fmtNumber(data.claims.pending)} />
        <StatCard label="Open conflicts" value={fmtNumber(data.conflicts.open)} />
        <StatCard label="Resolved (7d)" value={fmtNumber(data.conflicts.resolved_last_7d)} />
        <StatCard label="Approved claims" value={fmtNumber(data.claims.approved)} />
      </section>

      <section className="rounded-lg border border-slate-200 bg-white">
        <div className="border-b border-slate-200 px-4 py-3">
          <h2 className="text-sm font-semibold">Crawlers</h2>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="bg-slate-50 text-left text-xs uppercase tracking-wide text-slate-500">
              <tr>
                <th className="px-4 py-2">Source</th>
                <th className="px-4 py-2">Desired</th>
                <th className="px-4 py-2">Worker</th>
                <th className="px-4 py-2">Current activity</th>
                <th className="px-4 py-2">Today</th>
              </tr>
            </thead>
            <tbody>
              {data.sources.map((source) => (
                <tr key={source.source} className="border-t border-slate-100">
                  <td className="px-4 py-2">
                    <Link className="hover:underline" href={`/crawlers/${source.source}`}>
                      {source.display_name}
                    </Link>
                    <div className="text-xs text-slate-500">{source.kind}</div>
                  </td>
                  <td className="px-4 py-2">
                    <StatusPill label={source.desired_state} />
                  </td>
                  <td className="px-4 py-2">
                    {source.worker ? (
                      <div className="flex flex-col gap-1">
                        <StatusPill label={source.worker.online ? "online" : "offline"} />
                        <span className="text-xs text-slate-500">
                          mode {source.worker.mode}
                          {source.worker.env_enabled ? "" : " · env disabled"}
                        </span>
                      </div>
                    ) : (
                      <span className="text-slate-500">never reported</span>
                    )}
                  </td>
                  <td className="px-4 py-2 text-slate-600">
                    {source.worker?.current_item || source.worker?.note || "—"}
                  </td>
                  <td className="px-4 py-2 tabular-nums">
                    {fmtNumber(source.today_http_requests)} / {fmtNumber(source.daily_budget)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>

      <section className="grid grid-cols-1 gap-6 lg:grid-cols-2">
        <div className="rounded-lg border border-slate-200 bg-white">
          <div className="border-b border-slate-200 px-4 py-3 text-sm font-semibold">By source</div>
          <ul className="divide-y divide-slate-100 text-sm">
            {data.by_source.map((row) => (
              <li key={row.source} className="flex justify-between px-4 py-2">
                <span>{row.source}</span>
                <span className="tabular-nums">{fmtNumber(row.count)}</span>
              </li>
            ))}
          </ul>
        </div>
        <div className="rounded-lg border border-slate-200 bg-white">
          <div className="border-b border-slate-200 px-4 py-3 text-sm font-semibold">
            By operational status
          </div>
          <ul className="divide-y divide-slate-100 text-sm">
            {data.by_operational_status.map((row) => (
              <li key={row.status} className="flex justify-between px-4 py-2">
                <span>{row.status}</span>
                <span className="tabular-nums">{fmtNumber(row.count)}</span>
              </li>
            ))}
          </ul>
        </div>
      </section>
    </div>
  );
}
