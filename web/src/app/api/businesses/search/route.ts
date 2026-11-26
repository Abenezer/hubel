import { proxyToHubel } from "@/lib/bff";

export async function GET(request: Request) {
  return proxyToHubel(request, "/api/v1/businesses/search");
}
