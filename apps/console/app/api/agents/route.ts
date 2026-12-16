import { proxyAPI } from "@/lib/api-proxy";

export async function GET(request: Request) {
  return proxyAPI(request, "/agents");
}

export async function POST(request: Request) {
  return proxyAPI(request, "/agents", { method: "POST", body: await request.text() });
}
