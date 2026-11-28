import { adminApiFetch } from "@/lib/api";
import { errorResponse, forwardResponse, isJSON, isSameOrigin } from "@/lib/bff";

type Params = { params: Promise<{ source: string; rangeId: string }> };

export async function PATCH(request: Request, { params }: Params) {
  if (!isSameOrigin(request)) {
    return errorResponse(403, "Forbidden", "Cross-origin request rejected.");
  }
  if (!isJSON(request)) {
    return errorResponse(415, "Unsupported Media Type", "Expected application/json.");
  }
  const { source, rangeId } = await params;
  const payload = (await request.json().catch(() => null)) as unknown;
  if (!payload || typeof payload !== "object" || Array.isArray(payload)) {
    return errorResponse(400, "Invalid Range", "Expected a JSON object.");
  }

  const response = await adminApiFetch(
    `/api/v1/admin/sources/${encodeURIComponent(source)}/ranges/${encodeURIComponent(rangeId)}`,
    {
      method: "PATCH",
      cookie: request.headers.get("cookie") ?? "",
      body: payload,
    },
  );
  return forwardResponse(response);
}

export async function DELETE(request: Request, { params }: Params) {
  if (!isSameOrigin(request)) {
    return errorResponse(403, "Forbidden", "Cross-origin request rejected.");
  }
  const { source, rangeId } = await params;

  const response = await adminApiFetch(
    `/api/v1/admin/sources/${encodeURIComponent(source)}/ranges/${encodeURIComponent(rangeId)}`,
    {
      method: "DELETE",
      cookie: request.headers.get("cookie") ?? "",
    },
  );
  return forwardResponse(response);
}
