import Link from "next/link";

import { Pagination } from "@/components/pagination";
import { StatusPill } from "@/components/status-pill";
import { adminApiJson } from "@/lib/api";
import { fmtDateTime, fmtValue } from "@/lib/format";
import type { APIList, ConflictListItem } from "@/lib/types";

export const dynamic = "force-dynamic";

type SearchParams = Promise<Record<string, string | string[] | undefined>>;

function one(value: string | string[] | undefined): string {
  return Array.isArray(value) ? value[0] ?? "" : value ?? "";
}

export default async function ConflictsPage({ searchParams }: { searchParams: SearchParams }) {
  const sp = await searchParams;
  const status = one(sp.status) || "open";
  const field = one(sp.field);
  const source = one(sp.source);
  const page = Math.max(1, Number(one(sp.page) || "1"));

  const query = new URLSearchParams({ status, page: String(page), per_page: "50" });
  if (field) query.set("field", field);
  if (source) query.set("source", source);

  const body = await adminApiJson<APIList<ConflictListItem>>(
    `/api/v1/admin/conflicts?${query.toString()}`,
  );

  return (
    <div className="space-y-4">
      <div>
        <h1 className="text-2xl font-semibold">Conflicts</h1>
        <p className="text-sm text-slate-600">Read-only field disagreements and the chosen value.</p>
      </div>

      <form className="flex flex-wrap items-end gap-3 rounded-lg border border-slate-200 bg-white p-4">
        <label className="flex flex-col gap-1 text-xs text-slate-600">
          Status
          <select name="status" defaultValue={status} className="rounded border border-slate-300 px-3 py-1.5 text-sm">
            <option value="open">Open</option>
            <option value="resolved">Resolved</option>
          </select>
        </label>
        <label className="flex flex-col gap-1 text-xs text-slate-600">
          Field
          <input name="field" defaultValue={field} className="rounded border border-slate-300 px-3 py-1.5 text-sm" />
        </label>
        <label className="flex flex-col gap-1 text-xs text-slate-600">
          Source
          <select name="source" defaultValue={source} className="rounded border border-slate-300 px-3 py-1.5 text-sm">
            <option value="">Any</option>
            <option value="etrade">eTrade</option>
            <option value="addisbiz">AddisBiz</option>
            <option value="manual">Manual</option>
            <option value="owner">Owner</option>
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
                <th className="px-4 py-2">Business</th>
                <th className="px-4 py-2">Field</th>
                <th className="px-4 py-2">Candidate</th>
                <th className="px-4 py-2">Chosen</th>
                <th className="px-4 py-2">Rule</th>
                <th className="px-4 py-2">Status</th>
                <th className="px-4 py-2">Created</th>
              </tr>
            </thead>
            <tbody>
              {body.data.map((conflict) => (
                <tr key={conflict.id} className="border-t border-slate-100 align-top">
                  <td className="px-4 py-2">
                    <Link className="hover:underline" href={`/companies/${conflict.business_id}`}>
                      {conflict.business_name}
                    </Link>
                  </td>
                  <td className="px-4 py-2">{conflict.field}</td>
                  <td className="px-4 py-2 text-xs">
                    <div className="text-slate-500">{conflict.candidate_source}</div>
                    {fmtValue(conflict.candidate_value)}
                  </td>
                  <td className="px-4 py-2 text-xs">
                    <div className="text-slate-500">{conflict.chosen_source}</div>
                    {fmtValue(conflict.chosen_value)}
                  </td>
                  <td className="px-4 py-2 text-xs">{conflict.rule ?? "—"}</td>
                  <td className="px-4 py-2">
                    <StatusPill label={conflict.status} />
                  </td>
                  <td className="px-4 py-2 text-xs text-slate-500">{fmtDateTime(conflict.created_at)}</td>
                </tr>
              ))}
              {body.data.length === 0 ? (
                <tr>
                  <td className="px-4 py-6 text-center text-slate-500" colSpan={7}>
                    No conflicts match these filters.
                  </td>
                </tr>
              ) : null}
            </tbody>
          </table>
        </div>
        <Pagination
          basePath="/conflicts"
          params={{ status, field, source }}
          page={body.meta.page}
          perPage={body.meta.per_page}
          total={body.meta.total}
        />
      </div>
    </div>
  );
}
