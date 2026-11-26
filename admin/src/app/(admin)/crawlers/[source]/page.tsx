import Link from "next/link";

import { SourceStatusPanel } from "@/components/source-status-panel";
import { StatusPill } from "@/components/status-pill";
import { adminApiJson } from "@/lib/api";
import { fmtDateTime, fmtNumber } from "@/lib/format";
import type { APIList, APIData, SourceStatus } from "@/lib/types";

export const dynamic = "force-dynamic";

type Run = { id: string; source: string; status?: string | null };

export default async function CrawlerDetailPage({
  params,
}: {
  params: Promise<{ source: string }>;
}) {
  const { source } = await params;
  const { data } = await adminApiJson<APIData<SourceStatus>>(
    `/api/v1/admin/sources/${encodeURIComponent(source)}/status`,
  );

  const runs =
    data.kind === "page"
      ? await adminApiJson<APIList<Run> & { note?: string }>(
          `/api/v1/admin/sources/${encodeURIComponent(source)}/runs?page=1&per_page=20`,
        )
      : null;

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <Link href="/crawlers" className="text-xs text-slate-500 hover:underline">
            ← Crawlers
          </Link>
          <h1 className="text-2xl font-semibold">{data.display_name}</h1>
          <p className="text-xs text-slate-500">
            {data.source} · {data.kind} · trust {data.trust_rank}
          </p>
        </div>
        <div className="flex gap-2">
          <StatusPill label={data.control.desired_state} />
          <StatusPill label={data.worker ? (data.worker.online ? "online" : "offline") : "offline"} />
        </div>
      </div>

      <SourceStatusPanel source={source} initial={data} />

      {runs ? (
        <section className="overflow-hidden rounded-lg border border-slate-200 bg-white">
          <div className="border-b border-slate-200 px-4 py-3 text-sm font-semibold">Run history</div>
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead className="bg-slate-50 text-left text-xs uppercase tracking-wide text-slate-500">
                <tr>
                  <th className="px-4 py-2">Run</th>
                  <th className="px-4 py-2">Status</th>
                </tr>
              </thead>
              <tbody>
                {runs.data.map((run) => (
                  <tr key={run.id} className="border-t border-slate-100">
                    <td className="px-4 py-2 font-mono text-xs">{run.id}</td>
                    <td className="px-4 py-2">{run.status ?? "—"}</td>
                  </tr>
                ))}
                {runs.data.length === 0 ? (
                  <tr>
                    <td className="px-4 py-6 text-center text-slate-500" colSpan={2}>
                      {runs.note ?? "No runs yet."}
                    </td>
                  </tr>
                ) : null}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}

      <p className="text-xs text-slate-500">
        Status polled every 5 seconds while this tab is visible. Last server render:{" "}
        {fmtDateTime(new Date().toISOString())} · today{" "}
        {fmtNumber(data.today.http_requests)} / {fmtNumber(data.today.budget)} requests.
      </p>
    </div>
  );
}
