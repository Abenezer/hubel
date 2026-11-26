import { adminApiFetch } from "@/lib/api";
import { forwardResponse } from "@/lib/bff";

export async function GET(
  request: Request,
  { params }: { params: Promise<{ source: string }> },
) {
  const { source } = await params;
  const response = await adminApiFetch(
    `/api/v1/admin/sources/${encodeURIComponent(source)}/status`,
    { cookie: request.headers.get("cookie") ?? "" },
  );
  return forwardResponse(response);
}
