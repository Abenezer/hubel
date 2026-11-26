import { errorResponse, isJSON, isSameOrigin, proxyToHubel } from "@/lib/bff";

export async function POST(
  request: Request,
  { params }: { params: Promise<{ businessId: string }> },
) {
  if (!isSameOrigin(request)) {
    return errorResponse(403, "Forbidden", "Cross-origin request rejected.");
  }
  const body = await request.text();
  if (body && !isJSON(request)) {
    return errorResponse(415, "Unsupported Media Type", "Expected application/json.");
  }
  const { businessId } = await params;
  return proxyToHubel(
    request,
    `/api/v1/businesses/${encodeURIComponent(businessId)}/profile/publish`,
    { method: "POST", body: body || undefined },
  );
}
