import { keyedHash } from "./crypto";
import { type Env, now } from "./env";

export interface Limit {
  readonly most: number;
  readonly seconds: number;
}

/** count adds one to the counter and returns how many seconds are left to wait, 0 while the limit allows more. */
export async function count(env: Env, key: string, limit: Limit): Promise<number> {
  const at = now();
  const row = await env.DB.prepare(
    `INSERT INTO counters (key, count, until) VALUES (?1, 1, ?2)
     ON CONFLICT (key) DO UPDATE SET count = iif(until <= ?3, 1, count + 1), until = iif(until <= ?3, ?2, until)
     RETURNING count, until`,
  )
    .bind(key, at + limit.seconds, at)
    .first<{ count: number; until: number }>();
  return row !== null && row.count > limit.most ? Math.max(1, row.until - at) : 0;
}

/** giveBack takes one off each counter again, for what turned out not to count. */
export async function giveBack(env: Env, ...keys: string[]): Promise<void> {
  await env.DB.batch(
    keys.map((key) => env.DB.prepare("UPDATE counters SET count = count - 1 WHERE key = ? AND count > 0").bind(key)),
  );
}

/** visitor names who sent the request without keeping the address. A network hands out whole /64 blocks of IPv6 addresses, so those count as one. */
export async function visitor(env: Env, request: Request): Promise<string> {
  const ip = request.headers.get("cf-connecting-ip") ?? "";
  return keyedHash(env.HASH_KEY!, `visitor:${ip.includes(":") ? network(ip) : ip}`);
}

function network(ip: string): string {
  const [head = "", tail] = ip.toLowerCase().split("::");
  const front = head === "" ? [] : head.split(":");
  const back = tail === undefined || tail === "" ? [] : tail.split(":");
  const zeros = tail === undefined ? 0 : Math.max(0, 8 - front.length - back.length);
  return [...front, ...Array<string>(zeros).fill("0"), ...back]
    .slice(0, 4)
    .map((part) => part.replace(/^0+(?=.)/, ""))
    .join(":");
}
