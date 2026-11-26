import { proxyToHubel } from "@/lib/bff";

export async function GET(
  request: Request,
  { params }: { params: Promise<{ businessId: string }> },
) {
  const { businessId } = await params;
  return proxyToHubel(
    request,
    `/api/v1/businesses/${encodeURIComponent(businessId)}/profile/completion`,
  );
}
