import Link from "next/link";

import { ClaimActions } from "@/components/claim-actions";
import { Pagination } from "@/components/pagination";
import { StatusPill } from "@/components/status-pill";
import { adminApiJson } from "@/lib/api";
import { fmtDateTime } from "@/lib/format";
import type { APIList, ClaimListItem } from "@/lib/types";

export const dynamic = "force-dynamic";

type SearchParams = Promise<Record<string, string | string[] | undefined>>;

function one(value: string | string[] | undefined): string {
  return Array.isArray(value) ? value[0] ?? "" : value ?? "";
}

const statuses = ["pending", "approved", "rejected", "revoked"] as const;

export default async function ClaimsPage({ searchParams }: { searchParams: SearchParams }) {
  const sp = await searchParams;
  const status = one(sp.status) || "pending";
  const page = Math.max(1, Number(one(sp.page) || "1"));
  const body = await adminApiJson<APIList<ClaimListItem>>(
    `/api/v1/admin/claims?status=${encodeURIComponent(status)}&page=${page}&per_page=50`,
  );

  return (
    <div className="space-y-4">
      <div>
        <h1 className="text-2xl font-semibold">Claims</h1>
        <p className="text-sm text-slate-600">
          Review ownership claims. Approval creates the owner membership.
        </p>
      </div>

      <nav className="flex gap-2 border-b border-slate-200 text-sm">
        {statuses.map((tab) => (
          <Link
            key={tab}
            href={`/claims?status=${tab}`}
            className={`-mb-px border-b-2 px-3 py-2 capitalize ${
              tab === status
                ? "border-slate-900 font-medium text-slate-950"
                : "border-transparent text-slate-500 hover:text-slate-800"
            }`}
          >
            {tab}
          </Link>
        ))}
      </nav>

      <div className="overflow-hidden rounded-lg border border-slate-200 bg-white">
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="bg-slate-50 text-left text-xs uppercase tracking-wide text-slate-500">
              <tr>
                <th className="px-4 py-2">Business</th>
                <th className="px-4 py-2">Requester</th>
                <th className="px-4 py-2">Requested</th>
                <th className="px-4 py-2">Prior claims</th>
                <th className="px-4 py-2">Status</th>
                <th className="px-4 py-2">Review</th>
              </tr>
            </thead>
            <tbody>
              {body.data.map((claim) => (
                <tr key={claim.id} className="border-t border-slate-100">
                  <td className="px-4 py-2">
                    <Link className="hover:underline" href={`/companies/${claim.business_id}`}>
                      {claim.business_name}
                    </Link>
                    <div className="font-mono text-xs text-slate-500">{claim.tin || "—"}</div>
                  </td>
                  <td className="px-4 py-2 font-mono text-xs">{claim.requester_user_id}</td>
                  <td className="px-4 py-2 text-xs text-slate-500">{fmtDateTime(claim.requested_at)}</td>
                  <td className="px-4 py-2 tabular-nums">{claim.prior_claims}</td>
                  <td className="px-4 py-2">
                    <StatusPill label={claim.status} />
                    {claim.rejection_reason ? (
                      <div className="mt-1 text-xs text-red-700">{claim.rejection_reason}</div>
                    ) : null}
                  </td>
                  <td className="px-4 py-2">
                    {claim.status === "pending" ? (
                      <ClaimActions claimId={claim.id} />
                    ) : (
                      <span className="text-xs text-slate-500">
                        {claim.reviewed_by_user_id ?? "—"}
                      </span>
                    )}
                  </td>
                </tr>
              ))}
              {body.data.length === 0 ? (
                <tr>
                  <td className="px-4 py-6 text-center text-slate-500" colSpan={6}>
                    No {status} claims.
                  </td>
                </tr>
              ) : null}
            </tbody>
          </table>
        </div>
        <Pagination
          basePath="/claims"
          params={{ status }}
          page={body.meta.page}
          perPage={body.meta.per_page}
          total={body.meta.total}
        />
      </div>
    </div>
  );
}
