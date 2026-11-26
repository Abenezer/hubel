import Link from "next/link";

import { Pagination } from "@/components/pagination";
import { StatusPill } from "@/components/status-pill";
import { adminApiJson } from "@/lib/api";
import { fmtDateTime, fmtNumber } from "@/lib/format";
import type { APIList, CompanyListItem } from "@/lib/types";

export const dynamic = "force-dynamic";

type SearchParams = Promise<Record<string, string | string[] | undefined>>;

function one(value: string | string[] | undefined): string {
  return Array.isArray(value) ? value[0] ?? "" : value ?? "";
}

export default async function CompaniesPage({
  searchParams,
}: {
  searchParams: SearchParams;
}) {
  const sp = await searchParams;
  const q = one(sp.q);
  const claimed = one(sp.claimed);
  const source = one(sp.source);
  const status = one(sp.status);
  const page = Math.max(1, Number(one(sp.page) || "1"));

  const query = new URLSearchParams({ page: String(page), per_page: "50" });
  if (q) query.set("q", q);
  if (claimed) query.set("claimed", claimed);
  if (source) query.set("source", source);
  if (status) query.set("status", status);

  const body = await adminApiJson<APIList<CompanyListItem>>(
    `/api/v1/admin/companies?${query.toString()}`,
  );

  return (
    <div className="space-y-4">
      <div>
        <h1 className="text-2xl font-semibold">Companies</h1>
        <p className="text-sm text-slate-600">Coverage and provenance for canonical businesses.</p>
      </div>

      <form className="flex flex-wrap items-end gap-3 rounded-lg border border-slate-200 bg-white p-4">
        <label className="flex flex-col gap-1 text-xs text-slate-600">
          Search name or TIN
          <input
            name="q"
            defaultValue={q}
            className="rounded border border-slate-300 px-3 py-1.5 text-sm"
            placeholder="Alpha Trading or 1000000001"
          />
        </label>
        <label className="flex flex-col gap-1 text-xs text-slate-600">
          Claimed
          <select name="claimed" defaultValue={claimed} className="rounded border border-slate-300 px-3 py-1.5 text-sm">
            <option value="">Any</option>
            <option value="true">Claimed</option>
            <option value="false">Unclaimed</option>
          </select>
        </label>
        <label className="flex flex-col gap-1 text-xs text-slate-600">
          Source
          <select name="source" defaultValue={source} className="rounded border border-slate-300 px-3 py-1.5 text-sm">
            <option value="">Any</option>
            <option value="etrade">eTrade</option>
            <option value="addisbiz">AddisBiz</option>
            <option value="manual">Manual</option>
          </select>
        </label>
        <label className="flex flex-col gap-1 text-xs text-slate-600">
          Operational status
          <select name="status" defaultValue={status} className="rounded border border-slate-300 px-3 py-1.5 text-sm">
            <option value="">Any</option>
            <option value="active">Active</option>
            <option value="inactive">Inactive</option>
            <option value="suspended">Suspended</option>
            <option value="closed">Closed</option>
            <option value="unknown">Unknown</option>
          </select>
        </label>
        <button className="rounded bg-slate-900 px-4 py-1.5 text-sm text-white" type="submit">
          Apply
        </button>
      </form>

      <div className="overflow-hidden rounded-lg border border-slate-200 bg-white">
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="bg-slate-50 text-left text-xs uppercase tracking-wide text-slate-500">
              <tr>
                <th className="px-4 py-2">Name</th>
                <th className="px-4 py-2">TIN</th>
                <th className="px-4 py-2">Source</th>
                <th className="px-4 py-2">Claimed</th>
                <th className="px-4 py-2">Conflicts</th>
                <th className="px-4 py-2">Status</th>
                <th className="px-4 py-2">Updated</th>
              </tr>
            </thead>
            <tbody>
              {body.data.map((company) => (
                <tr key={company.id} className="border-t border-slate-100">
                  <td className="px-4 py-2">
                    <Link className="hover:underline" href={`/companies/${company.id}`}>
                      {company.registered_name}
                    </Link>
                    {company.trade_name ? (
                      <div className="text-xs text-slate-500">{company.trade_name}</div>
                    ) : null}
                  </td>
                  <td className="px-4 py-2 font-mono text-xs">{company.tin || "—"}</td>
                  <td className="px-4 py-2">{company.data_source}</td>
                  <td className="px-4 py-2">
                    {company.claimed ? (
                      <StatusPill label="approved" />
                    ) : company.pending_claim ? (
                      <StatusPill label="pending" />
                    ) : (
                      <span className="text-xs text-slate-500">unclaimed</span>
                    )}
                  </td>
                  <td className="px-4 py-2 tabular-nums">{fmtNumber(company.open_conflicts)}</td>
                  <td className="px-4 py-2">{company.operational_status}</td>
                  <td className="px-4 py-2 text-xs text-slate-500">{fmtDateTime(company.updated_at)}</td>
                </tr>
              ))}
              {body.data.length === 0 ? (
                <tr>
                  <td className="px-4 py-6 text-center text-slate-500" colSpan={7}>
                    No companies match these filters.
                  </td>
                </tr>
              ) : null}
            </tbody>
          </table>
        </div>
        <Pagination
          basePath="/companies"
          params={{ q, claimed, source, status }}
          page={body.meta.page}
          perPage={body.meta.per_page}
          total={body.meta.total}
        />
      </div>
    </div>
  );
}
