import { adminApiFetch } from "@/lib/api";
import { errorResponse, forwardResponse, isJSON, isSameOrigin } from "@/lib/bff";

export async function POST(
  request: Request,
  { params }: { params: Promise<{ claimId: string }> },
) {
  if (!isSameOrigin(request)) {
    return errorResponse(403, "Forbidden", "Cross-origin request rejected.");
  }
  if (!isJSON(request)) {
    return errorResponse(415, "Unsupported Media Type", "Expected application/json.");
  }
  const { claimId } = await params;
  const payload = (await request.json().catch(() => null)) as {
    decision?: unknown;
    rejection_reason?: unknown;
  } | null;
  if (!payload || typeof payload.decision !== "string") {
    return errorResponse(400, "Invalid Request", "decision is required.");
  }

  const response = await adminApiFetch(
    `/api/v1/admin/claims/${encodeURIComponent(claimId)}/review`,
    {
      method: "POST",
      cookie: request.headers.get("cookie") ?? "",
      body: {
        decision: payload.decision,
        rejection_reason:
          typeof payload.rejection_reason === "string" ? payload.rejection_reason : undefined,
      },
    },
  );
  return forwardResponse(response);
}
