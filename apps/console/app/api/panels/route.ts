import { proxyAPI } from "@/lib/api-proxy";

export async function GET(request: Request) {
  return proxyAPI(request, "/panels");
}

export async function POST(request: Request) {
  return proxyAPI(request, "/panels", { method: "POST", body: await request.text() });
}
