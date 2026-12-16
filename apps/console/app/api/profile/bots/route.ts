import { proxyAPI } from "@/lib/api-proxy";

const path = "/profile/bots";

export async function GET(request: Request) {
  return proxyAPI(request, path);
}

export async function PUT(request: Request) {
  return proxyAPI(request, path, { method: "PUT", body: await request.text() });
}

export async function POST(request: Request) {
  return proxyAPI(request, path, { method: "POST", body: await request.text() });
}
