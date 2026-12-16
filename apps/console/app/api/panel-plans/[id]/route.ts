import { proxyAPI } from "@/lib/api-proxy";

export async function POST(request: Request, { params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  if (!/^[a-f0-9-]{36}$/i.test(id)) return new Response(null, { status: 400 });
  return proxyAPI(request, "/panel-plans/" + id, { method: "POST", body: await request.text() });
}
