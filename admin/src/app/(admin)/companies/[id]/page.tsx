import Link from "next/link";

import { StatusPill } from "@/components/status-pill";
import { adminApiJson } from "@/lib/api";
import { fmtDate, fmtDateTime, fmtValue } from "@/lib/format";
import type { APIList, APIData, CompanyDetail, SourceRecord } from "@/lib/types";

export const dynamic = "force-dynamic";

export default async function CompanyDetailPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  const { data } = await adminApiJson<APIData<CompanyDetail>>(
    `/api/v1/admin/companies/${encodeURIComponent(id)}`,
  );
  const company = data.business;
  const records = await adminApiJson<APIList<SourceRecord>>(
    `/api/v1/admin/companies/${encodeURIComponent(id)}/source-records?page=1&per_page=20`,
  );

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <Link href="/companies" className="text-xs text-slate-500 hover:underline">
            ← Companies
          </Link>
          <h1 className="text-2xl font-semibold">{company.registered_name}</h1>
          <p className="font-mono text-xs text-slate-500">{company.id}</p>
        </div>
        <div className="flex gap-2">
          {company.claimed ? <StatusPill label="approved" /> : null}
          {company.pending_claim ? <StatusPill label="pending" /> : null}
          <StatusPill label={company.operational_status} />
        </div>
      </div>

      <section className="grid grid-cols-1 gap-4 rounded-lg border border-slate-200 bg-white p-4 md:grid-cols-3">
        <Field label="TIN" value={company.tin || "—"} mono />
        <Field label="Trade name" value={company.trade_name ?? "—"} />
        <Field label="Amharic name" value={company.registered_name_am ?? "—"} />
        <Field label="Business type" value={company.business_type} />
        <Field label="Data source" value={company.data_source} />
        <Field label="Registered" value={fmtDate(company.registration_date)} />
        <Field label="Phone" value={company.contact_phone ?? "—"} />
        <Field label="Email" value={company.contact_email ?? "—"} />
        <Field label="Website" value={company.website ?? "—"} />
        <Field label="Address" value={company.address || "—"} />
        <Field label="Created" value={fmtDateTime(company.created_at)} />
        <Field label="Updated" value={fmtDateTime(company.updated_at)} />
      </section>

      <Section title="Sources">
        <table className="w-full text-sm">
          <thead className="bg-slate-50 text-left text-xs uppercase tracking-wide text-slate-500">
            <tr>
              <th className="px-4 py-2">Source</th>
              <th className="px-4 py-2">Status</th>
              <th className="px-4 py-2">Linked by</th>
              <th className="px-4 py-2">Confidence</th>
              <th className="px-4 py-2">Last synced</th>
            </tr>
          </thead>
          <tbody>
            {data.sources.map((source) => (
              <tr key={source.source} className="border-t border-slate-100">
                <td className="px-4 py-2">{source.display_name}</td>
                <td className="px-4 py-2">{source.status}</td>
                <td className="px-4 py-2">{source.link_method}</td>
                <td className="px-4 py-2 tabular-nums">{source.confidence ?? "—"}</td>
                <td className="px-4 py-2 text-xs text-slate-500">{fmtDateTime(source.last_synced_at)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </Section>

      <Section title="Source records">
        <ul className="divide-y divide-slate-100 text-sm">
          {records.data.map((record) => (
            <li key={record.id} className="px-4 py-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span>
                  <span className="font-medium">{record.source}</span>{" "}
                  <span className="text-xs text-slate-500">
                    {record.kind} · {record.external_key} · {record.publish_status}
                  </span>
                </span>
                <span className="text-xs text-slate-500">
                  seen {fmtDateTime(record.last_seen_at)}
                </span>
              </div>
              <details className="mt-1">
                <summary className="cursor-pointer text-xs text-slate-500">payload</summary>
                <pre className="mt-1 max-h-64 overflow-auto rounded bg-slate-50 p-2 text-xs">
                  {JSON.stringify(record.payload, null, 2)}
                </pre>
              </details>
            </li>
          ))}
          {records.data.length === 0 ? (
            <li className="px-4 py-3 text-slate-500">No raw source records.</li>
          ) : null}
        </ul>
      </Section>

      <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
        <Section title="Claims">
          <ul className="divide-y divide-slate-100 text-sm">
            {data.claims.map((claim) => (
              <li key={claim.id} className="px-4 py-2">
                <div className="flex items-center justify-between gap-3">
                  <span className="font-mono text-xs">{claim.requester_user_id}</span>
                  <StatusPill label={claim.status} />
                </div>
                <div className="text-xs text-slate-500">
                  requested {fmtDateTime(claim.requested_at)}
                  {claim.reviewed_at ? ` · reviewed ${fmtDateTime(claim.reviewed_at)}` : ""}
                </div>
                {claim.rejection_reason ? (
                  <div className="text-xs text-red-700">{claim.rejection_reason}</div>
                ) : null}
              </li>
            ))}
            {data.claims.length === 0 ? <li className="px-4 py-3 text-slate-500">No claims.</li> : null}
          </ul>
        </Section>

        <Section title="Open conflicts">
          <ul className="divide-y divide-slate-100 text-sm">
            {data.conflicts.map((conflict) => (
              <li key={conflict.id} className="px-4 py-2">
                <div className="font-medium">{conflict.field}</div>
                <div className="text-xs text-slate-600">
                  candidate {conflict.candidate_source}: {fmtValue(conflict.candidate_value)}
                </div>
                <div className="text-xs text-slate-600">
                  chosen {conflict.chosen_source}: {fmtValue(conflict.chosen_value)}
                </div>
              </li>
            ))}
            {data.conflicts.length === 0 ? (
              <li className="px-4 py-3 text-slate-500">No open conflicts.</li>
            ) : null}
          </ul>
        </Section>

        <Section title="Phones">
          <ul className="divide-y divide-slate-100 text-sm">
            {data.phones.map((phone) => (
              <li key={`${phone.source}-${phone.number}`} className="flex justify-between px-4 py-2">
                <span>{phone.number}</span>
                <span className="text-xs text-slate-500">
                  {phone.kind ?? "other"} · {phone.source}
                  {phone.is_primary ? " · primary" : ""}
                </span>
              </li>
            ))}
            {data.phones.length === 0 ? <li className="px-4 py-3 text-slate-500">No phones.</li> : null}
          </ul>
        </Section>

        <Section title="Categories">
          <ul className="divide-y divide-slate-100 text-sm">
            {data.categories.map((category) => (
              <li
                key={`${category.source}-${category.sector_slug}-${category.category_slug}`}
                className="px-4 py-2"
              >
                <div>{category.category_label}</div>
                <div className="text-xs text-slate-500">
                  {category.sector_label} · {category.source}
                  {category.sector_id ? "" : " · unmapped"}
                </div>
              </li>
            ))}
            {data.categories.length === 0 ? (
              <li className="px-4 py-3 text-slate-500">No categories.</li>
            ) : null}
          </ul>
        </Section>

        <Section title="Captured attributes">
          <ul className="divide-y divide-slate-100 text-sm">
            {data.attributes.map((attribute) => (
              <li key={`${attribute.source}-${attribute.key}`} className="px-4 py-2">
                <div className="flex flex-wrap justify-between gap-2">
                  <span className="font-medium">{attribute.label || attribute.key}</span>
                  <span className="text-xs text-slate-500">{attribute.source}</span>
                </div>
                {attribute.value ? (
                  <div className="whitespace-pre-wrap text-slate-700">{attribute.value}</div>
                ) : null}
                <details className="mt-1">
                  <summary className="cursor-pointer text-xs text-slate-500">
                    {attribute.key}
                  </summary>
                  <pre className="mt-1 overflow-auto rounded bg-slate-50 p-2 text-xs text-slate-600">
                    {JSON.stringify(attribute.raw, null, 2)}
                  </pre>
                </details>
              </li>
            ))}
            {data.attributes.length === 0 ? (
              <li className="px-4 py-3 text-slate-500">No captured attributes.</li>
            ) : null}
          </ul>
        </Section>

        <Section title="Licences">
          <ul className="divide-y divide-slate-100 text-sm">
            {data.licenses.map((license) => (
              <li key={license.id} className="px-4 py-2">
                <div className="font-mono text-xs">{license.license_number ?? "—"}</div>
                <div className="text-xs text-slate-500">
                  {license.status_description ?? license.status ?? "—"}
                  {license.renewed_to ? ` · renewed to ${fmtDate(license.renewed_to)}` : ""}
                </div>
              </li>
            ))}
            {data.licenses.length === 0 ? (
              <li className="px-4 py-3 text-slate-500">No licences.</li>
            ) : null}
          </ul>
        </Section>

        <Section title="Managers">
          <ul className="divide-y divide-slate-100 text-sm">
            {data.managers.map((manager, index) => (
              <li key={`${manager.position ?? "manager"}-${index}`} className="px-4 py-2">
                <div>{manager.name_en ?? manager.name ?? "—"}</div>
                <div className="text-xs text-slate-500">{manager.position ?? "—"}</div>
              </li>
            ))}
            {data.managers.length === 0 ? (
              <li className="px-4 py-3 text-slate-500">No managers.</li>
            ) : null}
          </ul>
        </Section>
      </div>
    </div>
  );
}

function Field({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
  return (
    <div>
      <div className="text-xs uppercase tracking-wide text-slate-500">{label}</div>
      <div className={`mt-0.5 text-sm ${mono ? "font-mono" : ""}`}>{value}</div>
    </div>
  );
}

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section className="overflow-hidden rounded-lg border border-slate-200 bg-white">
      <div className="border-b border-slate-200 px-4 py-3 text-sm font-semibold">{title}</div>
      <div className="overflow-x-auto">{children}</div>
    </section>
  );
}
