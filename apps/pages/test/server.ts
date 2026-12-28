import { createTestHarness } from "wrangler";
import type { Env } from "../src/env";

export const ORIGIN = "http://localhost";
export const OPERATOR = "operator-key-of-the-test";

export interface Shown {
  id: string;
  address: string;
  bytes: number;
  views: number;
  passcode: boolean;
  removed: boolean;
  createdAt: string;
  updatedAt: string;
  expiresAt: string;
}

export interface Failure {
  error: { code: string; message: string };
}

export type Vars = Partial<Omit<Env, "DB" | "CONTENT">>;

/** Server runs the bundle that a deploy would upload in workerd, under the same configuration and with an empty database and bucket. */
export class Server {
  private constructor(readonly harness: ReturnType<typeof createTestHarness>) {}

  static async start({ OPERATOR_KEY = OPERATOR, HASH_KEY = "hash-key-of-the-test", ...vars }: Vars = {}) {
    const harness = createTestHarness({
      root: `${import.meta.dirname}/..`,
      workers: [
        {
          configPath: "wrangler.jsonc",
          prebuiltWorkerDir: "dist",
          vars: { MAX_BYTES: 1 << 20, MAX_PAGE_BYTES: 1 << 16, ...vars },
          secrets: { OPERATOR_KEY, HASH_KEY },
        },
      ],
    });
    await harness.listen();
    await harness.getWorker<Env>().applyD1Migrations("DB");
    return new Server(harness);
  }

  /** clear empties the database and the bucket, which is quicker than another server. */
  async clear(): Promise<void> {
    const { DB, CONTENT } = await this.env();
    await DB.batch(
      ["uploaders", "pages", "reports", "blocked", "counters"].map((table) => DB.prepare(`DELETE FROM ${table}`)),
    );
    await CONTENT.delete(await this.stored());
  }

  async stop(): Promise<void> {
    await this.harness.close();
  }

  fetch(
    path: string,
    init: { method?: string; headers?: Record<string, string>; body?: string; redirect?: "manual" } = {},
  ) {
    return this.harness.fetch(ORIGIN + path, { redirect: "manual", ...init });
  }

  /** api calls an address with a key and returns the status and the answer. */
  async api<T>(key: string, method: string, path: string, body?: unknown): Promise<{ status: number; body: T }> {
    const res = await this.fetch(path, {
      method,
      headers: { authorization: `Bearer ${key}`, "content-type": "application/json" },
      ...(body === undefined ? {} : { body: JSON.stringify(body) }),
    });
    return { status: res.status, body: (await res.json()) as T };
  }

  async uploader(name = "somebody"): Promise<{ id: string; key: string }> {
    return (await this.api<{ id: string; key: string }>(OPERATOR, "POST", "/operator/uploaders", { name })).body;
  }

  async share(key: string, fields: Record<string, unknown> = {}): Promise<Shown> {
    const { status, body } = await this.api<Shown>(key, "POST", "/v1/pages", {
      title: "A chart",
      html: "<p>hello</p>",
      days: 7,
      ...fields,
    });
    if (status !== 201) throw new Error(`the upload answered ${status}: ${JSON.stringify(body)}`);
    return body;
  }

  /** form posts a form as a browser of the visitor would. */
  form(path: string, fields: Record<string, string>, ip = "192.0.2.1") {
    return this.fetch(path, {
      method: "POST",
      headers: { "content-type": "application/x-www-form-urlencoded", "cf-connecting-ip": ip },
      body: new URLSearchParams(fields).toString(),
    });
  }

  private env(): Promise<Env> {
    return this.harness.getWorker<Env>().getEnv();
  }

  async sql<T = Record<string, unknown>>(statement: string, ...values: unknown[]): Promise<T[]> {
    const { results } = await (
      await this.env()
    ).DB.prepare(statement)
      .bind(...values)
      .all<T>();
    return results;
  }

  /** stored lists what the bucket holds. */
  async stored(): Promise<string[]> {
    return (await (await this.env()).CONTENT.list()).objects.map((o) => o.key);
  }

  async sweep(): Promise<void> {
    await this.harness.getWorker().scheduled({ cron: "17 * * * *" });
  }
}
