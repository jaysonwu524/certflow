import { proxyAPI } from "@/lib/api-proxy";

export async function PUT(request: Request) {
  return proxyAPI(request, "/admin/operations/cost", { method: "PUT", body: await request.text() });
}
