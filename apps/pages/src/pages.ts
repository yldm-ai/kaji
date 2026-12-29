import { hashPasscode, randomName, sameText, sha256 } from "./crypto";
import { DAY, type Env, HOUR, now } from "./env";

export interface PageRow {
  id: string;
  uploader: string;
  state: "new" | "live" | "gone" | "removed";
  bytes: number;
  sha256: string;
  pass_salt: string | null;
  pass_hash: string | null;
  views: number;
  created_at: number;
  updated_at: number;
  expires_at: number;
}

export interface Content {
  readonly title: string;
  readonly html: string;
}

const COLUMNS = "id, uploader, state, bytes, sha256, pass_salt, pass_hash, views, created_at, updated_at, expires_at";

/** Refused is a request that cannot be done, with what the app tells apart. */
export class Refused extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    readonly retryAfter = 0,
  ) {
    super(message);
  }
}

export const unauthorized = () => new Refused(401, "unauthorized", "the key is not valid on this server");

const unavailable = () => new Refused(404, "not_found", "there is no such page");

const contentKey = (id: string): string => `pages/${id}`;

export const isPageID = (id: string): boolean => /^[A-Za-z0-9_-]{22}$/.test(id);

/** openPage returns a page that visitors may see. */
export async function openPage(env: Env, id: string): Promise<PageRow | null> {
  if (!isPageID(id)) return null;
  return env.DB.prepare(`SELECT ${COLUMNS} FROM pages WHERE id = ? AND state = 'live' AND expires_at > ?`)
    .bind(id, now())
    .first<PageRow>();
}

export async function readContent(env: Env, id: string): Promise<Content | null> {
  const object = await env.CONTENT.get(contentKey(id));
  if (object === null) return null;
  return { title: decodeURIComponent(object.customMetadata?.["title"] ?? ""), html: await object.text() };
}

async function writeContent(env: Env, id: string, content: Content): Promise<void> {
  // The headers that carry the title take only ASCII.
  await env.CONTENT.put(contentKey(id), content.html, { customMetadata: { title: encodeURIComponent(content.title) } });
}

const bytesOf = (content: Content): number => new TextEncoder().encode(content.html).byteLength;

async function refuseBlocked(env: Env, hash: string): Promise<void> {
  const row = await env.DB.prepare("SELECT 1 FROM blocked WHERE sha256 = ?").bind(hash).first();
  if (row !== null) throw new Refused(451, "blocked", "the operator of this server blocked this content");
}

const usedBytes = "(SELECT coalesce(sum(bytes), 0) FROM pages WHERE uploader = ?1 AND id != ?2 AND expires_at > ?3)";
const usedPages = "(SELECT count(*) FROM pages WHERE uploader = ?1 AND state IN ('new', 'live') AND expires_at > ?3)";
const known = "EXISTS (SELECT 1 FROM uploaders WHERE id = ?1)";

async function refuseFull(env: Env, uploader: string): Promise<never> {
  const row = await env.DB.prepare(`SELECT ${usedPages} AS pages, ?2 AS id, ${known} AS known`)
    .bind(uploader, "", now())
    .first<{ pages: number; known: number }>();
  if (row?.known === 0) throw unauthorized();
  if (row !== null && row.pages >= env.MAX_PAGES) {
    throw new Refused(409, "too_many_pages", `this key has ${env.MAX_PAGES} pages, the most it may have at a time`);
  }
  throw noSpace(env);
}

const noSpace = (env: Env): Refused =>
  new Refused(409, "no_space", `the pages of this key would take more than ${env.MAX_BYTES} bytes`);

export async function createPage(
  env: Env,
  uploader: string,
  content: Content,
  days: number,
  passcode: string | null,
): Promise<PageRow> {
  const hash = await sha256(content.html);
  await refuseBlocked(env, hash);
  const id = randomName();
  const salt = passcode === null ? null : randomName();
  const passHash = passcode === null ? null : await hashPasscode(env.HASH_KEY!, passcode, salt!);
  const at = now();
  // One statement checks the limits and takes the place, or two uploads at once would both find room. It looks for the key again, which may have been withdrawn while the page was on its way.
  const added = await env.DB.prepare(
    `INSERT INTO pages (uploader, id, created_at, updated_at, state, stored, bytes, sha256, pass_salt, pass_hash, expires_at)
     SELECT ?1, ?2, ?3, ?3, 'new', 1, ?4, ?5, ?6, ?7, ?8 WHERE ${known} AND ${usedPages} < ?9 AND ${usedBytes} + ?4 <= ?10`,
  )
    .bind(uploader, id, at, bytesOf(content), hash, salt, passHash, at + days * DAY, env.MAX_PAGES, env.MAX_BYTES)
    .run();
  if (added.meta.changes === 0) await refuseFull(env, uploader);
  try {
    await writeContent(env, id, content);
  } catch (err) {
    // The place is free again at once, and sweep deletes what may have arrived.
    await env.DB.prepare("UPDATE pages SET state = 'gone', bytes = 0 WHERE id = ?").bind(id).run();
    throw err;
  }
  const row = await env.DB.prepare(
    `UPDATE pages SET state = 'live' WHERE id = ? AND state = 'new' RETURNING ${COLUMNS}`,
  )
    .bind(id)
    .first<PageRow>();
  if (row === null) {
    // The key was withdrawn in the meantime.
    await erase(env, [id]);
    throw unavailable();
  }
  return row;
}

export interface PageChange {
  readonly content?: Content;
  readonly days?: number;
  /** passcode is null to take it away. */
  readonly passcode?: string | null;
}

export async function changePage(env: Env, uploader: string, id: string, change: PageChange): Promise<PageRow> {
  const old = await openPage(env, id);
  if (old === null || old.uploader !== uploader) throw unavailable();
  const at = now();
  const salt = typeof change.passcode === "string" ? randomName() : null;
  const passHash = salt === null ? null : await hashPasscode(env.HASH_KEY!, change.passcode!, salt);
  if (change.content !== undefined) {
    const hash = await sha256(change.content.html);
    await refuseBlocked(env, hash);
    const taken = await env.DB.prepare(
      `UPDATE pages SET bytes = ?4, sha256 = ?5, updated_at = ?3 WHERE uploader = ?1 AND id = ?2 AND state = 'live' AND ${usedBytes} + ?4 <= ?6`,
    )
      .bind(uploader, id, at, bytesOf(change.content), hash, env.MAX_BYTES)
      .run();
    if (taken.meta.changes === 0) {
      if ((await openPage(env, id)) === null) throw unavailable();
      throw noSpace(env);
    }
    // A new passcode is there before the content it protects; one that is taken away goes after the old content did.
    if (salt !== null) {
      await env.DB.prepare("UPDATE pages SET pass_salt = ?, pass_hash = ? WHERE id = ? AND state = 'live'")
        .bind(salt, passHash, id)
        .run();
    }
    try {
      await writeContent(env, id, change.content);
    } catch (err) {
      // The old content is still there, so the row describes it again. A new passcode stays, in case the new content did arrive.
      await env.DB.prepare(
        "UPDATE pages SET bytes = ?, sha256 = ?, updated_at = ? WHERE id = ? AND state = 'live' AND sha256 = ?",
      )
        .bind(old.bytes, old.sha256, old.updated_at, id, hash)
        .run();
      throw err;
    }
  }
  const sets = ["updated_at = ?"];
  const values: (string | number | null)[] = [at];
  if (change.days !== undefined) {
    sets.push("expires_at = ?");
    values.push(at + change.days * DAY);
  }
  if (change.passcode !== undefined) {
    sets.push("pass_salt = ?", "pass_hash = ?");
    values.push(salt, passHash);
  }
  const row = await env.DB.prepare(
    `UPDATE pages SET ${sets.join(", ")} WHERE id = ? AND state = 'live' RETURNING ${COLUMNS}`,
  )
    .bind(...values, id)
    .first<PageRow>();
  if (row === null) {
    // Sharing was stopped while the new content was on its way.
    await erase(env, [id]);
    throw unavailable();
  }
  return row;
}

export async function listPages(env: Env, uploader: string): Promise<PageRow[]> {
  const { results } = await env.DB.prepare(
    `SELECT ${COLUMNS} FROM pages WHERE uploader = ? AND state IN ('live', 'removed') AND expires_at > ? ORDER BY updated_at DESC, id`,
  )
    .bind(uploader, now())
    .all<PageRow>();
  return results;
}

/** stopPage makes a page unreachable and deletes it. It returns false if the content could not be deleted yet, which sweep does later. */
export async function stopPage(env: Env, uploader: string, id: string): Promise<boolean> {
  const { meta } = await env.DB.prepare("UPDATE pages SET state = 'gone' WHERE id = ? AND uploader = ?")
    .bind(id, uploader)
    .run();
  if (meta.changes === 0) throw unavailable();
  return eraseNow(env, [id]);
}

/** takeDown deletes the content of a page and keeps its row until it would have expired, so that its uploader sees what happened and cannot fill it again. */
export async function takeDown(env: Env, id: string, block: boolean): Promise<boolean> {
  const row = await env.DB.prepare(
    "UPDATE pages SET state = 'removed', bytes = 0, updated_at = ? WHERE id = ? AND state != 'gone' RETURNING sha256",
  )
    .bind(now(), id)
    .first<{ sha256: string }>();
  if (row === null) throw unavailable();
  await env.DB.batch([
    env.DB.prepare("DELETE FROM reports WHERE page = ?").bind(id),
    ...(block
      ? [env.DB.prepare("INSERT OR IGNORE INTO blocked (sha256, created_at) VALUES (?, ?)").bind(row.sha256, now())]
      : []),
  ]);
  return eraseNow(env, [id]);
}

/** withdraw takes a key back and deletes every page shared with it. The database does both or neither: without the key nobody could list or stop a page that is left. */
export async function withdraw(env: Env, uploader: string): Promise<boolean> {
  const [key, pages] = await env.DB.batch<{ id: string }>([
    env.DB.prepare("DELETE FROM uploaders WHERE id = ?").bind(uploader),
    env.DB.prepare("UPDATE pages SET state = 'gone' WHERE uploader = ? RETURNING id").bind(uploader),
  ]);
  if (key!.meta.changes === 0) throw new Refused(404, "not_found", "there is no such key");
  return eraseNow(
    env,
    pages!.results.map((r) => r.id),
  );
}

async function eraseNow(env: Env, ids: string[]): Promise<boolean> {
  try {
    await erase(env, ids);
    return true;
  } catch (err) {
    console.error("a page is unreachable, and its content waits to be deleted", err);
    return false;
  }
}

/** erase deletes the content of pages that visitors can no longer open, and then the rows. */
async function erase(env: Env, ids: string[]): Promise<void> {
  if (ids.length === 0) return;
  await env.CONTENT.delete(ids.map(contentKey));
  const list = JSON.stringify(ids);
  const at = now();
  await env.DB.batch([
    env.DB.prepare(
      "DELETE FROM pages WHERE id IN (SELECT value FROM json_each(?)) AND (state != 'removed' OR expires_at <= ?)",
    ).bind(list, at),
    env.DB.prepare("UPDATE pages SET stored = 0 WHERE id IN (SELECT value FROM json_each(?))").bind(list),
  ]);
}

/** sweep deletes what has expired and what an earlier deletion left. */
export async function sweep(env: Env): Promise<void> {
  const at = now();
  // R2 deletes up to 1000 objects at once.
  for (;;) {
    const { results } = await env.DB.prepare(
      `SELECT id FROM pages WHERE expires_at <= ?1 OR state = 'gone' OR (state = 'new' AND created_at <= ?2) OR (state = 'removed' AND stored = 1) LIMIT 1000`,
    )
      .bind(at, at - HOUR)
      .all<{ id: string }>();
    await erase(
      env,
      results.map((r) => r.id),
    );
    if (results.length < 1000) break;
  }
  await env.DB.batch([
    env.DB.prepare("DELETE FROM counters WHERE until <= ?").bind(at),
    env.DB.prepare("DELETE FROM reports WHERE created_at <= ?").bind(at - 90 * DAY),
  ]);
}

export async function rightPasscode(env: Env, page: PageRow, passcode: string): Promise<boolean> {
  if (page.pass_hash === null || page.pass_salt === null || passcode.length > 128) return false;
  return sameText(await hashPasscode(env.HASH_KEY!, passcode, page.pass_salt), page.pass_hash);
}
