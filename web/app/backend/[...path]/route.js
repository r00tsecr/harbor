const API = process.env.API_ORIGIN || "http://127.0.0.1:8080";

async function proxy(req, ctx) {
  const { path } = await ctx.params;
  const incoming = new URL(req.url);
  const target = `${API}/${path.join("/")}${incoming.search}`;
  const headers = new Headers();
  const contentType = req.headers.get("content-type");
  if (contentType) headers.set("content-type", contentType);
  const authorization = req.headers.get("authorization");
  if (authorization) headers.set("authorization", authorization);
  const accept = req.headers.get("accept");
  if (accept) headers.set("accept", accept);

  const init = { method: req.method, headers, redirect: "manual" };
  if (req.method !== "GET" && req.method !== "HEAD") {
    init.body = Buffer.from(await req.arrayBuffer());
  }
  const res = await fetch(target, init);
  const out = new Headers();
  const responseType = res.headers.get("content-type");
  if (responseType) out.set("content-type", responseType);
  const disposition = res.headers.get("content-disposition");
  if (disposition) out.set("content-disposition", disposition);
  return new Response(await res.arrayBuffer(), { status: res.status, headers: out });
}

export const GET = proxy;
export const POST = proxy;
export const dynamic = "force-dynamic";
