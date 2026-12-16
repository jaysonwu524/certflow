import { proxyAPI } from "@/lib/api-proxy";

export async function GET(request: Request) {
  return proxyAPI(request, "/panel-plans");
}

export async function POST(request: Request) {
  return proxyAPI(request, "/panel-plans", { method: "POST", body: await request.text() });
}
