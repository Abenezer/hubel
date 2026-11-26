import { proxyToHubel } from "@/lib/bff";

export async function GET(
  request: Request,
  { params }: { params: Promise<{ tin: string }> },
) {
  const { tin } = await params;
  return proxyToHubel(request, `/api/v1/businesses/tin/${encodeURIComponent(tin)}`);
}
