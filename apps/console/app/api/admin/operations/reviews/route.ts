import { proxyAPI } from "@/lib/api-proxy";

const path = "/admin/operations/reviews";

export function GET(request: Request) {
  const offset = new URL(request.url).searchParams.get("offset") ?? "0";
  return proxyAPI(request, path + "?offset=" + encodeURIComponent(offset));
}

export async function POST(request: Request) {
  return proxyAPI(request, path, { method: "POST", body: await request.text() });
}
