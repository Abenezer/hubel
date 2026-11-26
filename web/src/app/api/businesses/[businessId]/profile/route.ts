import { errorResponse, isJSON, isSameOrigin, proxyToHubel } from "@/lib/bff";

export async function GET(
  request: Request,
  { params }: { params: Promise<{ businessId: string }> },
) {
  const { businessId } = await params;
  return proxyToHubel(request, `/api/v1/businesses/${encodeURIComponent(businessId)}/profile`);
}

export async function PATCH(
  request: Request,
  { params }: { params: Promise<{ businessId: string }> },
) {
  if (!isSameOrigin(request)) {
    return errorResponse(403, "Forbidden", "Cross-origin request rejected.");
  }
  if (!isJSON(request)) {
    return errorResponse(415, "Unsupported Media Type", "Expected application/json.");
  }
  const { businessId } = await params;
  const body = await request.text();
  return proxyToHubel(
    request,
    `/api/v1/businesses/${encodeURIComponent(businessId)}/profile`,
    { method: "PATCH", body: body || undefined },
  );
}
