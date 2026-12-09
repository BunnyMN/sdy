import type { NextRequest } from "next/server";

/**
 * Public invitation pages are static files under public/urilga/<slug>/.
 * Next serves public/ by exact file path only, so the short address a guest is
 * sent — e-sdy.mn/urilga/silver-rose?to=Name — is redirected here to the page's
 * index.html, keeping the query (the guest's name). The Location is relative
 * so it stays on whatever host nginx was reached by.
 */
export async function GET(req: NextRequest, ctx: { params: Promise<{ slug: string }> }) {
  const { slug } = await ctx.params;
  if (!/^[a-z0-9-]{1,64}$/.test(slug)) return new Response("Not found", { status: 404 });
  return new Response(null, {
    status: 308,
    headers: { Location: `/urilga/${slug}/index.html${req.nextUrl.search}`, "Cache-Control": "public, max-age=300" },
  });
}
