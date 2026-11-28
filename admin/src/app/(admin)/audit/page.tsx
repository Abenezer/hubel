import { Pagination } from "@/components/pagination";
import { adminApiJson } from "@/lib/api";
import { fmtCommandResult, fmtDateTime } from "@/lib/format";
import type { APIList, CommandRow } from "@/lib/types";

export const dynamic = "force-dynamic";

type SearchParams = Promise<Record<string, string | string[] | undefined>>;

function one(value: string | string[] | undefined): string {
  return Array.isArray(value) ? value[0] ?? "" : value ?? "";
}

export default async function AuditPage({ searchParams }: { searchParams: SearchParams }) {
  const sp = await searchParams;
  const source = one(sp.source);
  const actor = one(sp.actor);
  const page = Math.max(1, Number(one(sp.page) || "1"));

  const query = new URLSearchParams({ page: String(page), per_page: "50" });
  if (source) query.set("source", source);
  if (actor) query.set("actor", actor);

  const body = await adminApiJson<APIList<CommandRow>>(
    `/api/v1/admin/commands?${query.toString()}`,
  );

  return (
    <div className="space-y-4">
      <div>
        <h1 className="text-2xl font-semibold">Command journal</h1>
        <p className="text-sm text-slate-600">Every crawler command, who asked, and what happened.</p>
      </div>

      <form className="flex flex-wrap items-end gap-3 rounded-lg border border-slate-200 bg-white p-4">
        <label className="flex flex-col gap-1 text-xs text-slate-600">
          Source
          <select name="source" defaultValue={source} className="rounded border border-slate-300 px-3 py-1.5 text-sm">
            <option value="">Any</option>
            <option value="addisbiz">AddisBiz</option>
            <option value="etrade">eTrade</option>
          </select>
        </label>
        <label className="flex flex-col gap-1 text-xs text-slate-600">
          Actor
          <input name="actor" defaultValue={actor} className="rounded border border-slate-300 px-3 py-1.5 text-sm" />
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
                <th className="px-4 py-2">Requested</th>
                <th className="px-4 py-2">Source</th>
                <th className="px-4 py-2">Command</th>
                <th className="px-4 py-2">Actor</th>
                <th className="px-4 py-2">Consumed</th>
                <th className="px-4 py-2">Result</th>
              </tr>
            </thead>
            <tbody>
              {body.data.map((command) => (
                <tr key={command.id} className="border-t border-slate-100">
                  <td className="px-4 py-2 text-xs text-slate-500">{fmtDateTime(command.requested_at)}</td>
                  <td className="px-4 py-2">{command.source}</td>
                  <td className="px-4 py-2 font-medium">{command.command}</td>
                  <td className="px-4 py-2 font-mono text-xs">{command.requested_by}</td>
                  <td className="px-4 py-2 text-xs">
                    {command.consumed_at ? fmtDateTime(command.consumed_at) : "pending"}
                  </td>
                  <td className="px-4 py-2">
                    <span className="text-xs">{fmtCommandResult(command.result)}</span>
                    {command.error ? (
                      <div className="text-xs text-red-700">{command.error}</div>
                    ) : null}
                  </td>
                </tr>
              ))}
              {body.data.length === 0 ? (
                <tr>
                  <td className="px-4 py-6 text-center text-slate-500" colSpan={6}>
                    No commands recorded.
                  </td>
                </tr>
              ) : null}
            </tbody>
          </table>
        </div>
        <Pagination
          basePath="/audit"
          params={{ source, actor }}
          page={body.meta.page}
          perPage={body.meta.per_page}
          total={body.meta.total}
        />
      </div>
    </div>
  );
}
