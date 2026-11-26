"use client";

import { useRouter } from "next/navigation";
import { useState } from "react";

export function ClaimActions({ claimId }: { claimId: string }) {
  const router = useRouter();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function review(decision: "approve" | "reject") {
    let reason: string | undefined;
    if (decision === "reject") {
      const input = window.prompt("Rejection reason (required)");
      if (!input || !input.trim()) return;
      reason = input.trim();
    }
    setBusy(true);
    setError(null);
    try {
      const response = await fetch(`/api/admin/claims/${claimId}/review`, {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ decision, rejection_reason: reason }),
      });
      if (!response.ok) {
        const body = await response.json().catch(() => null);
        const detail =
          body?.error?.detail ?? body?.detail ?? `Request failed (${response.status})`;
        setError(String(detail));
        setBusy(false);
        return;
      }
      router.refresh();
    } catch {
      setError("Network error");
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-1">
      <div className="flex gap-2">
        <button
          type="button"
          disabled={busy}
          onClick={() => review("approve")}
          className="rounded bg-emerald-700 px-3 py-1 text-xs font-medium text-white disabled:opacity-50"
        >
          Approve
        </button>
        <button
          type="button"
          disabled={busy}
          onClick={() => review("reject")}
          className="rounded border border-red-300 px-3 py-1 text-xs font-medium text-red-700 disabled:opacity-50"
        >
          Reject
        </button>
      </div>
      {error ? <span className="text-xs text-red-700">{error}</span> : null}
    </div>
  );
}
