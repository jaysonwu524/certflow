import { proxyAPI } from "@/lib/api-proxy";

export function GET(request: Request) {
  const period = new URL(request.url).searchParams.get("period") ?? "30";
  return proxyAPI(request, "/admin/operations?period=" + encodeURIComponent(period));
}
