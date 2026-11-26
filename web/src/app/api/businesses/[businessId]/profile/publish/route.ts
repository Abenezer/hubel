import { errorResponse, isJSON, isSameOrigin, proxyToHubel } from "@/lib/bff";

export async function POST(
  request: Request,
  { params }: { params: Promise<{ businessId: string }> },
) {
  if (!isSameOrigin(request)) {
    return errorResponse(403, "Forbidden", "Cross-origin request rejected.");
  }
  const hasBody = request.headers.get("content-length") !== "0";
  const contentType = request.headers.get("content-type");
  if (hasBody && contentType && !isJSON(request)) {
    return errorResponse(415, "Unsupported Media Type", "Expected application/json.");
  }
  const { businessId } = await params;
  const body = await request.text();
  return proxyToHubel(
    request,
    `/api/v1/businesses/${encodeURIComponent(businessId)}/profile/publish`,
    { method: "POST", body: body || undefined },
  );
}
