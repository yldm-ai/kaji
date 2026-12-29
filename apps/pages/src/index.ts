import { randomName, sameText, sha256 } from "./crypto";
import { type Env, HOUR, now } from "./env";
import { count, giveBack, visitor } from "./limits";
import {
  changePage,
  createPage,
  listPages,
  openPage,
  type PageChange,
  type PageRow,
  readContent,
  Refused,
  rightPasscode,
  stopPage,
  sweep,
  takeDown,
  unauthorized,
  withdraw,
} from "./pages";
import { isReason, textsFor } from "./texts";
import { contentPage, messagePage, passcodePage, reportPage, SECURITY_HEADERS } from "./view";

// A passcode has at least 8 letters, so at these limits a page is not opened by trying within the 90 days it may live.
const TRIES_OF_VISITOR = { most: 10, seconds: HOUR };
const TRIES_OF_PAGE = { most: 60, seconds: HOUR };
const REPORTS_OF_VISITOR = { most: 5, seconds: HOUR };
const REPORTS_OF_PAGE = 20;
const FORM_BYTES = 16 << 10;

const json = (body: unknown, status = 200): Response => Response.json(body, { status, headers: SECURITY_HEADERS });

const invalid = (message: string): Refused => new Refused(400, "invalid", message);

/** readText reads a body of at most so many bytes; without a limit it would lie in memory whole before anything looks at it. */
async function readText(request: Request, most: number): Promise<string> {
  const decoder = new TextDecoder();
  let text = "";
  let size = 0;
  for await (const chunk of request.body ?? []) {
    size += chunk.byteLength;
    if (size > most) throw new Refused(413, "too_large", `a request may have at most ${most} bytes`);
    text += decoder.decode(chunk, { stream: true });
  }
  return text + decoder.decode();
}

async function readJSON(request: Request, most: number): Promise<Record<string, unknown>> {
  const text = await readText(request, most);
  let body: unknown;
  try {
    body = JSON.parse(text);
  } catch {
    throw invalid("the request is not JSON");
  }
  if (typeof body !== "object" || body === null || Array.isArray(body)) throw invalid("the request is not an object");
  return body as Record<string, unknown>;
}

function pageFields(env: Env, body: Record<string, unknown>): PageChange {
  const { title, html, days, passcode } = body;
  const change: { -readonly [K in keyof PageChange]: PageChange[K] } = {};
  if (title !== undefined || html !== undefined) {
    if (typeof title !== "string" || title.trim() === "" || title.length > 200 || !title.isWellFormed()) {
      throw invalid("a page needs a title of at most 200 letters");
    }
    if (typeof html !== "string" || html === "") throw invalid("a page needs its HTML");
    if (new TextEncoder().encode(html).byteLength > env.MAX_PAGE_BYTES) {
      throw new Refused(413, "too_large", `a page may have at most ${env.MAX_PAGE_BYTES} bytes`);
    }
    change.content = { title, html };
  }
  if (days !== undefined) {
    if (typeof days !== "number" || !Number.isInteger(days) || days < 1 || days > env.MAX_DAYS) {
      throw invalid(`a page is shared for 1 to ${env.MAX_DAYS} days`);
    }
    change.days = days;
  }
  if (passcode === null) {
    change.passcode = null;
  } else if (passcode !== undefined) {
    if (typeof passcode !== "string" || passcode.length < 8 || passcode.length > 128) {
      throw invalid("a passcode has 8 to 128 letters");
    }
    change.passcode = passcode;
  }
  return change;
}

const time = (seconds: number): string => new Date(seconds * 1000).toISOString();

const shown = (url: URL, p: PageRow) => ({
  id: p.id,
  address: `${url.origin}/p/${p.id}`,
  bytes: p.bytes,
  views: p.views,
  passcode: p.pass_hash !== null,
  removed: p.state === "removed",
  createdAt: time(p.created_at),
  updatedAt: time(p.updated_at),
  expiresAt: time(p.expires_at),
});

const bearer = (request: Request): string =>
  /^Bearer (\S+)$/i.exec(request.headers.get("authorization") ?? "")?.[1] ?? "";

async function uploaderOf(request: Request, env: Env): Promise<string> {
  const key = bearer(request);
  const row =
    key === ""
      ? null
      : await env.DB.prepare("SELECT id FROM uploaders WHERE key_hash = ?")
          .bind(await sha256(key))
          .first<{ id: string }>();
  if (row === null) throw unauthorized();
  return row.id;
}

async function requireOperator(request: Request, env: Env): Promise<void> {
  if (!(await sameText(bearer(request), env.OPERATOR_KEY!))) throw unauthorized();
}

async function limitUploads(env: Env, uploader: string): Promise<void> {
  const wait = await count(env, `upload:${uploader}`, { most: env.UPLOADS_PER_HOUR, seconds: HOUR });
  if (wait > 0) throw new Refused(429, "too_often", "this key uploaded too often in the last hour", wait);
}

/** uploads is the API for those who have a key. */
async function uploads(request: Request, env: Env, url: URL, id: string | undefined): Promise<Response> {
  const uploader = await uploaderOf(request, env);
  // JSON may write each letter of the page with six, as Go does with the < and > of its tags.
  const most = env.MAX_PAGE_BYTES * 6 + FORM_BYTES;
  if (id === undefined) {
    if (request.method === "GET") {
      const pages = await listPages(env, uploader);
      return json({
        pages: pages.map((p) => shown(url, p)),
        limits: { pages: env.MAX_PAGES, bytes: env.MAX_BYTES, pageBytes: env.MAX_PAGE_BYTES, days: env.MAX_DAYS },
      });
    }
    if (request.method === "POST") {
      await limitUploads(env, uploader);
      const { content, days, passcode } = pageFields(env, await readJSON(request, most));
      if (content === undefined) throw invalid("a page needs a title and its HTML");
      if (days === undefined) throw invalid("a page needs the number of days it is shared for");
      return json(shown(url, await createPage(env, uploader, content, days, passcode ?? null)), 201);
    }
  } else {
    if (request.method === "PATCH") {
      const change = pageFields(env, await readJSON(request, most));
      if (change.content !== undefined) await limitUploads(env, uploader);
      return json(shown(url, await changePage(env, uploader, id, change)));
    }
    if (request.method === "DELETE") return json({ deleted: await stopPage(env, uploader, id) });
  }
  throw new Refused(405, "method", "this address does not take that method");
}

/** operate is the API for the one who runs the server. */
async function operate(request: Request, env: Env, what: string, id: string | undefined): Promise<Response> {
  await requireOperator(request, env);
  switch (`${request.method} ${what}${id === undefined ? "" : "/id"}`) {
    case "GET uploaders": {
      const { results } = await env.DB.prepare(
        `SELECT u.id, u.name, u.created_at, count(p.id) AS pages, coalesce(sum(p.bytes), 0) AS bytes
         FROM uploaders u LEFT JOIN pages p ON p.uploader = u.id GROUP BY u.id ORDER BY u.created_at, u.id`,
      ).all<{ id: string; name: string; created_at: number; pages: number; bytes: number }>();
      return json({ uploaders: results.map(({ created_at, ...u }) => ({ ...u, createdAt: time(created_at) })) });
    }
    case "POST uploaders": {
      const { name } = await readJSON(request, FORM_BYTES);
      if (typeof name !== "string" || name.trim() === "" || name.length > 100) throw invalid("a key needs a name");
      const uploader = { id: randomName(), name, key: `kjp_${randomName(32)}` };
      await env.DB.prepare("INSERT INTO uploaders (id, name, key_hash, created_at) VALUES (?, ?, ?, ?)")
        .bind(uploader.id, name, await sha256(uploader.key), now())
        .run();
      return json(uploader, 201);
    }
    case "DELETE uploaders/id":
      return json({ deleted: await withdraw(env, id!) });
    case "GET reports": {
      const { results } = await env.DB.prepare(
        `SELECT r.page, r.uploader, u.name, r.reason, r.details, r.created_at,
           EXISTS (SELECT 1 FROM pages p WHERE p.id = r.page AND p.state = 'live') AS live
         FROM reports r LEFT JOIN uploaders u ON u.id = r.uploader ORDER BY r.id DESC LIMIT 500`,
      ).all<{ live: number; created_at: number }>();
      return json({
        reports: results.map(({ created_at, live, ...r }) => ({ ...r, live: live === 1, createdAt: time(created_at) })),
      });
    }
    case "DELETE reports/id":
      await env.DB.prepare("DELETE FROM reports WHERE page = ?").bind(id!).run();
      return json({ deleted: true });
    case "DELETE pages/id":
      return json({ deleted: await takeDown(env, id!, new URL(request.url).searchParams.has("block")) });
  }
  throw new Refused(404, "not_found", "there is nothing at this address");
}

const readForm = async (request: Request): Promise<URLSearchParams> =>
  new URLSearchParams(await readText(request, FORM_BYTES));

async function visit(request: Request, env: Env, ctx: ExecutionContext, id: string): Promise<Response> {
  const t = textsFor(request);
  const row = await openPage(env, id);
  if (row === null) return messagePage(t, t.goneTitle, t.gone, 404);
  if (row.pass_hash !== null) {
    if (request.method !== "POST") return passcodePage(t, "", 200);
    const passcode = (await readForm(request)).get("passcode") ?? "";
    const ofPage = `try:${id}`;
    const ofVisitor = `${ofPage}:${await visitor(env, request)}`;
    // The visitor's own limit comes first, so that one of them cannot use up the tries of all.
    const wait = (await count(env, ofVisitor, TRIES_OF_VISITOR)) || (await count(env, ofPage, TRIES_OF_PAGE));
    if (wait > 0) {
      const refused = passcodePage(t, t.wait, 429);
      refused.headers.set("retry-after", String(wait));
      return refused;
    }
    if (!(await rightPasscode(env, row, passcode))) return passcodePage(t, t.wrong, 401);
    // Many who know the passcode may read the page in one hour, and from behind one address.
    await giveBack(env, ofVisitor, ofPage);
  } else if (request.method === "POST") {
    // The passcode was taken away while the question was open.
    return new Response(null, { status: 303, headers: { ...SECURITY_HEADERS, location: `/p/${id}` } });
  }
  const content = await readContent(env, id);
  if (content === null) return messagePage(t, t.goneTitle, t.gone, 404);
  if (request.method !== "HEAD") {
    ctx.waitUntil(env.DB.prepare("UPDATE pages SET views = views + 1 WHERE id = ?").bind(id).run());
  }
  return contentPage(t, id, content);
}

async function report(request: Request, env: Env, id: string): Promise<Response> {
  const t = textsFor(request);
  const row = await openPage(env, id);
  if (row === null) return messagePage(t, t.goneTitle, t.gone, 404);
  if (request.method !== "POST") return reportPage(t);
  const form = await readForm(request);
  const reason = form.get("reason") ?? "";
  if (!isReason(reason)) return reportPage(t);
  if ((await count(env, `report:${await visitor(env, request)}`, REPORTS_OF_VISITOR)) > 0) {
    return messagePage(t, t.reportTitle, t.wait, 429);
  }
  await env.DB.prepare(
    `INSERT INTO reports (page, uploader, reason, details, created_at)
     SELECT ?1, ?2, ?3, ?4, ?5 WHERE (SELECT count(*) FROM reports WHERE page = ?1) < ?6`,
  )
    .bind(id, row.uploader, reason, (form.get("details") ?? "").slice(0, 1000), now(), REPORTS_OF_PAGE)
    .run();
  return messagePage(t, t.reportTitle, t.thanks, 200);
}

/** isLocal tells the names of the server's own computer, where a browser needs no encryption. */
const isLocal = ({ hostname }: URL): boolean =>
  hostname === "localhost" || hostname === "[::1]" || /^127(\.\d+){3}$/.test(hostname);

async function route(request: Request, env: Env, ctx: ExecutionContext): Promise<Response> {
  if (!env.OPERATOR_KEY || !env.HASH_KEY) {
    throw new Refused(503, "not_set_up", "the server needs its secrets OPERATOR_KEY and HASH_KEY");
  }
  const url = new URL(request.url);
  if (url.protocol === "http:" && !isLocal(url)) {
    url.protocol = "https:";
    return new Response(null, { status: 308, headers: { ...SECURITY_HEADERS, location: url.href } });
  }
  const [, first = "", second, third, ...rest] = url.pathname.split("/");
  if (rest.length === 0) {
    if (first === "v1" && second === "pages") return uploads(request, env, url, third);
    if (first === "operator" && second !== undefined) return operate(request, env, second, third);
    if (second !== undefined && third === undefined && ["GET", "HEAD", "POST"].includes(request.method)) {
      if (first === "p") return visit(request, env, ctx, second);
      if (first === "report") return report(request, env, second);
    }
  }
  const t = textsFor(request);
  return messagePage(t, t.goneTitle, "", 404);
}

export default {
  async fetch(request, env, ctx) {
    try {
      return await route(request, env, ctx);
    } catch (err) {
      if (!(err instanceof Refused)) {
        console.error("the request failed", err);
        return json({ error: { code: "failed", message: "the server could not do that" } }, 500);
      }
      const answer = json({ error: { code: err.code, message: err.message } }, err.status);
      if (err.retryAfter > 0) answer.headers.set("retry-after", String(err.retryAfter));
      return answer;
    }
  },
  async scheduled(_event, env) {
    await sweep(env);
  },
} satisfies ExportedHandler<Env>;
