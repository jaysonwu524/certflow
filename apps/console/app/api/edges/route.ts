import { proxyAPI } from "@/lib/api-proxy";

export async function GET(request: Request) {
  return proxyAPI(request, "/edges");
}

export async function POST(request: Request) {
  return proxyAPI(request, "/edges", { method: "POST", body: await request.text() });
}
