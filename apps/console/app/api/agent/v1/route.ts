// Device signatures cover the exact request bytes. Never forward browser credentials.
export async function POST(request: Request) {
  const size = Number(request.headers.get("content-length"));
  if (!Number.isInteger(size) || size < 1 || size > 4096) return new Response(null, { status: 413 });
  const body = await request.arrayBuffer();
  if (body.byteLength !== size) return new Response(null, { status: 400 });
  const upstream = await fetch((process.env.CERTFLOW_API_URL ?? "http://localhost:8080") + "/api/agent/v1", {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-Agent-Signature": request.headers.get("x-agent-signature") ?? "",
      "X-Agent-Next": request.headers.get("x-agent-next") ?? "",
    },
    body,
    redirect: "error",
    cache: "no-store",
  });
  return new Response(upstream.body, {
    status: upstream.status,
    headers: { "Content-Type": "application/json", "Cache-Control": "no-store" },
  });
}
