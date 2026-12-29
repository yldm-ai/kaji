import { afterAll, afterEach, beforeEach, describe, expect, it } from "vite-plus/test";
import { changePage } from "../src/pages";
import { type Failure, OPERATOR, ORIGIN, Server, type Shown, type Vars } from "./server";

const usual = await Server.start();
let s = usual;
let key: string;

/** withLimits runs the rest of a test on a server with other settings. */
async function withLimits(vars: Vars): Promise<void> {
  s = await Server.start(vars);
  key = (await s.uploader()).key;
}

beforeEach(async () => {
  await s.clear();
  key = (await s.uploader()).key;
});

afterEach(async () => {
  if (s !== usual) await s.stop();
  s = usual;
});

afterAll(() => usual.stop());

const pathOf = (page: Shown): string => new URL(page.address).pathname;

describe("uploading", () => {
  it("shares a page for as long as was asked", async () => {
    const before = Date.now();
    const page = await s.share(key, { title: "売上 <b>", html: '<p title="a">日本 & "x"</p>', days: 30 });

    expect(page.address).toMatch(new RegExp(`^${ORIGIN}/p/[A-Za-z0-9_-]{22}$`));
    expect(page).toMatchObject({ views: 0, passcode: false, removed: false });
    const days = (Date.parse(page.expiresAt) - before) / 86_400_000;
    expect(days).toBeGreaterThan(29.99);
    expect(days).toBeLessThan(30.01);

    const res = await s.fetch(pathOf(page));
    expect(res.status).toBe(200);
    const text = await res.text();
    expect(text).toContain("<title>売上 &lt;b&gt;</title>");
    expect(text).toContain(
      'srcdoc="<p title=&quot;a&quot;>日本 &amp; &quot;x&quot;</p>"'
        .replaceAll("<p", "&lt;p")
        .replaceAll("</p>", "&lt;/p&gt;")
        .replace("&quot;>日本", "&quot;&gt;日本"),
    );
  });

  it("takes only what it knows how to keep", async () => {
    for (const [fields, code] of [
      [{ title: "" }, "invalid"],
      [{ title: "x".repeat(201) }, "invalid"],
      [{ html: "" }, "invalid"],
      [{ days: undefined }, "invalid"],
      [{ days: 0 }, "invalid"],
      [{ days: 91 }, "invalid"],
      [{ days: 1.5 }, "invalid"],
      [{ passcode: "1234567" }, "invalid"],
      [{ html: "x".repeat((1 << 16) + 1) }, "too_large"],
      [{ html: "é".repeat(1 << 15) + "x" }, "too_large"],
      [{ html: "x".repeat(1 << 18) }, "too_large"],
    ] as const) {
      const { body } = await s.api<Failure>(key, "POST", "/v1/pages", {
        title: "A chart",
        html: "<p>",
        days: 7,
        ...fields,
      });
      expect(body.error?.code, JSON.stringify(fields).slice(0, 60)).toBe(code);
    }
    expect(await s.stored()).toEqual([]);
    expect(await s.sql("SELECT id FROM pages")).toEqual([]);
  });

  it("takes a page of the full size however its JSON is written", async () => {
    const html = "<".repeat(1 << 16);
    const res = await s.fetch("/v1/pages", {
      method: "POST",
      headers: { authorization: `Bearer ${key}`, "content-type": "application/json" },
      body: JSON.stringify({ title: "日本", html, days: 1 }).replaceAll("<", "\\u003c"),
    });
    expect(res.status).toBe(201);
    expect((await res.json()) as Shown).toMatchObject({ bytes: 1 << 16 });
  });

  it("is for keys of this server alone", async () => {
    const page = await s.share(key);
    for (const wrong of ["", "kjp_wrong", OPERATOR]) {
      expect((await s.api(wrong, "GET", "/v1/pages")).status).toBe(401);
      expect((await s.api(wrong, "POST", "/v1/pages", { title: "t", html: "h", days: 1 })).status).toBe(401);
    }
    expect((await s.api(key, "GET", "/operator/reports")).status).toBe(401);
    expect((await s.api(key, "POST", "/operator/uploaders", { name: "x" })).status).toBe(401);

    const other = (await s.uploader("other")).key;
    expect((await s.api<{ pages: Shown[] }>(other, "GET", "/v1/pages")).body.pages).toEqual([]);
    expect((await s.api(other, "PATCH", `/v1/pages/${page.id}`, { days: 1 })).status).toBe(404);
    expect((await s.api(other, "DELETE", `/v1/pages/${page.id}`)).status).toBe(404);
    expect((await s.fetch(pathOf(page))).status).toBe(200);
  });

  it("never stores a key", async () => {
    const [row] = await s.sql("SELECT * FROM uploaders");
    expect(JSON.stringify(row)).not.toContain(key);
  });

  it("limits pages, bytes and uploads of a key", async () => {
    await withLimits({ MAX_PAGES: 2, MAX_BYTES: 1000, UPLOADS_PER_HOUR: 8 });
    const upload = (html: string) =>
      s.api<Failure>(key, "POST", "/v1/pages", { title: "t", html, days: 1 }).then((r) => r.body.error?.code);

    const first = await s.share(key, { html: "x".repeat(400) });
    expect(await upload("x".repeat(601))).toBe("no_space");
    expect(await upload("x".repeat(600))).toBeUndefined();
    expect(await upload("x")).toBe("too_many_pages");
    const change = (html: string) => s.api<Failure>(key, "PATCH", `/v1/pages/${first.id}`, { title: "t", html });
    expect((await change("x".repeat(401))).body.error.code).toBe("no_space");
    expect((await change("x".repeat(399))).status).toBe(200);

    await s.api(key, "DELETE", `/v1/pages/${first.id}`);
    expect(await upload("x")).toBeUndefined();
    expect((await s.uploader()).key).toBeTruthy();
    const { status, body } = await s.api<Failure>(key, "POST", "/v1/pages", { title: "t", html: "x", days: 1 });
    expect([status, body.error.code]).toEqual([409, "too_many_pages"]);
    const res = await s.fetch("/v1/pages", { method: "POST", headers: { authorization: `Bearer ${key}` }, body: "{}" });
    expect(res.status).toBe(429);
    expect(Number(res.headers.get("retry-after"))).toBeGreaterThan(3000);
    // Another key is not held up by it.
    await s.share((await s.uploader("other")).key);
  });

  it("lets two uploads at once not share the last place", async () => {
    await withLimits({ MAX_PAGES: 1 });
    const codes = await Promise.all(
      Array.from({ length: 6 }, () => s.api(key, "POST", "/v1/pages", { title: "t", html: "x", days: 1 })),
    );
    expect(codes.filter((r) => r.status === 201)).toHaveLength(1);
    expect(await s.stored()).toHaveLength(1);
  });
});

describe("a shared page", () => {
  it("stands apart from everything, may not be indexed or kept, and sets no cookie", async () => {
    const page = await s.share(key, { html: '<meta http-equiv="Content-Security-Policy" content="default-src *">' });
    const res = await s.fetch(pathOf(page));
    const policy = res.headers.get("content-security-policy")!;
    const rules = policy.split("; ");
    for (const rule of [
      "sandbox allow-scripts",
      "default-src 'none'",
      "img-src data:",
      "connect-src 'none'",
      "form-action 'none'",
      "frame-ancestors 'none'",
    ]) {
      expect(rules).toContain(rule);
    }
    expect(policy).not.toMatch(/allow-same-origin|allow-popups|allow-forms|allow-top-navigation/);
    expect(await res.text()).toContain('<iframe sandbox="allow-scripts" ');
    expect(res.headers.get("cache-control")).toBe("no-store");
    expect(res.headers.get("x-robots-tag")).toContain("noindex");
    expect(res.headers.get("referrer-policy")).toBe("no-referrer");
    expect(res.headers.get("set-cookie")).toBeNull();
  });

  it("counts views, not requests for the head", async () => {
    const page = await s.share(key);
    await (await s.fetch(pathOf(page))).text();
    await (await s.fetch(pathOf(page))).text();
    await s.fetch(pathOf(page), { method: "HEAD" });
    await expect
      .poll(async () => (await s.api<{ pages: Shown[] }>(key, "GET", "/v1/pages")).body.pages[0]!.views)
      .toBe(2);
  });

  it("keeps its address when it changes", async () => {
    const page = await s.share(key);
    const { body } = await s.api<Shown>(key, "PATCH", `/v1/pages/${page.id}`, { title: "New", html: "<p>newer</p>" });
    expect(body).toMatchObject({ address: page.address, expiresAt: page.expiresAt, bytes: 12 });
    const text = await (await s.fetch(pathOf(page))).text();
    expect(text).toContain("newer");
    expect(text).not.toContain("hello");
    expect((await s.api(key, "PATCH", `/v1/pages/${page.id}`, { title: "only" })).status).toBe(400);
  });

  it("stays as it was when new content cannot be stored", async () => {
    const page = await s.share(key);
    const { id } = page;
    const before = await s.sql<{ uploader: string }>("SELECT * FROM pages");
    const CONTENT = { put: () => Promise.reject(new Error("no storage")) } as unknown as R2Bucket;
    const change = changePage({ ...(await s.env()), CONTENT }, before[0]!.uploader, id, {
      content: { title: "New", html: "<p>newer and longer</p>" },
    });
    await expect(change).rejects.toThrow("no storage");
    expect(await s.sql("SELECT * FROM pages")).toEqual(before);
    expect(await (await s.fetch(pathOf(page))).text()).toContain("hello");
  });

  it("speaks the visitor's language", async () => {
    const page = await s.share(key);
    const report = async (lang: string) =>
      (await s.fetch(`/report/${page.id}`, { headers: { "accept-language": lang } })).text();
    expect(await report("ja,en;q=0.5")).toContain("このページを報告");
    expect(await report("fr, zh-CN;q=0.9")).toContain("举报此页面");
    expect(await report("fr")).toContain("Report this page");
  });

  it("is gone when it expires, and swept away", async () => {
    const page = await s.share(key);
    const kept = await s.share(key);
    await s.sql("UPDATE pages SET expires_at = unixepoch() WHERE id = ?", page.id);
    expect((await s.fetch(pathOf(page))).status).toBe(404);
    expect((await s.api(key, "PATCH", `/v1/pages/${page.id}`, { days: 7 })).status).toBe(404);
    expect((await s.api<{ pages: Shown[] }>(key, "GET", "/v1/pages")).body.pages.map((p) => p.id)).toEqual([kept.id]);
    await s.sweep();
    expect(await s.stored()).toEqual([`pages/${kept.id}`]);
    expect(await s.sql("SELECT id FROM pages")).toEqual([{ id: kept.id }]);
  });

  it("looks the same whether it was stopped or never there", async () => {
    const page = await s.share(key);
    await s.api(key, "DELETE", `/v1/pages/${page.id}`);
    const texts = await Promise.all(
      [pathOf(page), `/p/${"A".repeat(22)}`, "/p/..%2f..", "/p/"].map(async (path) => {
        const res = await s.fetch(path);
        expect(res.status).toBe(404);
        return res.text();
      }),
    );
    expect(new Set(texts).size).toBe(1);
  });
});

describe("stopping", () => {
  it("deletes the content and every trace of it", async () => {
    const page = await s.share(key, { title: "Quarterly plan", passcode: "correct horse" });
    expect(JSON.stringify(await s.sql("SELECT * FROM pages"))).not.toContain("Quarterly");
    const { status, body } = await s.api(key, "DELETE", `/v1/pages/${page.id}`);
    expect([status, body]).toEqual([200, { deleted: true }]);
    expect(await s.stored()).toEqual([]);
    expect(await s.sql("SELECT * FROM pages")).toEqual([]);
    expect((await s.api(key, "DELETE", `/v1/pages/${page.id}`)).status).toBe(404);
  });

  it("finishes later what a failure left", async () => {
    const page = await s.share(key);
    const half = await s.share(key);
    await s.sql("UPDATE pages SET state = 'gone' WHERE id = ?", page.id);
    await s.sql("UPDATE pages SET state = 'new', created_at = created_at - 7200 WHERE id = ?", half.id);
    expect((await s.fetch(pathOf(page))).status).toBe(404);
    expect((await s.fetch(pathOf(half))).status).toBe(404);
    await s.sweep();
    expect(await s.stored()).toEqual([]);
    expect(await s.sql("SELECT * FROM pages")).toEqual([]);
  });
});

describe("a passcode", () => {
  it("opens the page without a cookie, and nothing shows before", async () => {
    const page = await s.share(key, { title: "Quarterly plan", passcode: "correct horse" });
    expect(page.passcode).toBe(true);
    const asked = await s.fetch(pathOf(page));
    const question = await asked.text();
    expect(question).toContain('name="passcode"');
    expect(question).not.toMatch(/Quarterly|hello/);
    expect(asked.headers.get("content-security-policy")).toContain("form-action 'self'");

    const wrong = await s.form(pathOf(page), { passcode: "wrong horse" });
    expect(wrong.status).toBe(401);
    expect(await wrong.text()).not.toMatch(/Quarterly|hello/);

    const right = await s.form(pathOf(page), { passcode: "correct horse" });
    expect(right.status).toBe(200);
    expect(right.headers.get("set-cookie")).toBeNull();
    expect(await right.text()).toContain("hello");
    expect(await (await s.fetch(pathOf(page))).text()).not.toContain("hello");
  });

  it("is stored as a hash that needs the server's secret, and can change or go", async () => {
    const page = await s.share(key, { passcode: "correct horse" });
    const [before] = await s.sql<{ pass_hash: string }>("SELECT * FROM pages");
    expect(JSON.stringify(before)).not.toContain("correct horse");
    await s.api(key, "PATCH", `/v1/pages/${page.id}`, { passcode: "battery staple" });
    expect((await s.form(pathOf(page), { passcode: "correct horse" })).status).toBe(401);
    expect((await s.form(pathOf(page), { passcode: "battery staple" })).status).toBe(200);
    await s.api(key, "PATCH", `/v1/pages/${page.id}`, { days: 3 });
    expect((await s.form(pathOf(page), { passcode: "battery staple" })).status).toBe(200);
    const { body } = await s.api<Shown>(key, "PATCH", `/v1/pages/${page.id}`, { passcode: null });
    expect(body.passcode).toBe(false);
    expect((await s.fetch(pathOf(page))).status).toBe(200);
    expect((await s.form(pathOf(page), { passcode: "battery staple" })).status).toBe(303);
  });

  it("cannot be tried without end", async () => {
    const page = await s.share(key, { passcode: "correct horse" });
    const attempt = async (passcode: string, ip: string) => (await s.form(pathOf(page), { passcode }, ip)).status;
    for (let i = 0; i < 10; i++) expect(await attempt("wrong horse", "2001:db8:0:1::1")).toBe(401);
    // The whole network of the visitor waits, others do not.
    expect(await attempt("correct horse", "2001:db8:0:1:ffff::9")).toBe(429);
    expect(await attempt("correct horse", "2001:db8:0:2::1")).toBe(200);
    // The tries of all visitors together have a limit as well.
    await s.sql("UPDATE counters SET count = 60 WHERE key = ?", `try:${page.id}`);
    expect(await attempt("correct horse", "198.51.100.7")).toBe(429);
    const other = await s.share(key, { passcode: "correct horse" });
    expect((await s.form(pathOf(other), { passcode: "correct horse" }, "198.51.100.7")).status).toBe(200);
    await s.sql("UPDATE counters SET until = unixepoch()");
    expect(await attempt("correct horse", "198.51.100.7")).toBe(200);
    expect(JSON.stringify(await s.sql("SELECT * FROM counters"))).not.toMatch(/198\.51|2001:/);
  });
});

describe("many readers", () => {
  it("open a page with its passcode from one address in the same hour", async () => {
    const page = await s.share(key, { passcode: "correct horse" });
    const attempt = async (passcode: string) => (await s.form(pathOf(page), { passcode })).status;
    for (let i = 0; i < 12; i++) expect(await attempt("correct horse")).toBe(200);
    await s.sql("UPDATE counters SET count = 59 WHERE key = ?", `try:${page.id}`);
    expect(await attempt("correct horse")).toBe(200);
    expect(await attempt("correct horse")).toBe(200);
    // Wrong ones count as before.
    await s.sql("UPDATE counters SET count = 0");
    for (let i = 0; i < 10; i++) expect(await attempt("wrong horse")).toBe(401);
    expect(await attempt("correct horse")).toBe(429);
  });
});

describe("the operator", () => {
  const reports = async () =>
    (await s.api<{ reports: { page: string; reason: string; live: boolean }[] }>(OPERATOR, "GET", "/operator/reports"))
      .body.reports;

  it("reads reports, takes a page down for good and blocks its content", async () => {
    const page = await s.share(key, { html: "<p>bad</p>" });
    expect(await (await s.fetch(`/report/${page.id}`)).text()).toContain('<option value="fraud">');
    const sent = await s.form(`/report/${page.id}`, { reason: "fraud", details: "<script>" });
    expect(await sent.text()).toContain("Thank you");
    await s.form(`/report/${page.id}`, { reason: "made up" });
    expect(await reports()).toMatchObject([
      { page: page.id, name: "somebody", reason: "fraud", details: "<script>", live: true },
    ]);

    expect((await s.api(OPERATOR, "DELETE", `/operator/pages/${page.id}?block`)).status).toBe(200);
    expect(await s.stored()).toEqual([]);
    expect(await reports()).toEqual([]);
    expect((await s.fetch(pathOf(page))).status).toBe(404);
    const { body } = await s.api<{ pages: Shown[] }>(key, "GET", "/v1/pages");
    expect(body.pages).toMatchObject([{ id: page.id, removed: true, bytes: 0 }]);
    const again = { title: "t", html: "<p>fine</p>" };
    expect((await s.api(key, "PATCH", `/v1/pages/${page.id}`, again)).status).toBe(404);
    const blocked = await s.api<Failure>(key, "POST", "/v1/pages", { title: "t", html: "<p>bad</p>", days: 1 });
    expect([blocked.status, blocked.body.error.code]).toEqual([451, "blocked"]);
    const swapped = await s.share(key);
    expect((await s.api(key, "PATCH", `/v1/pages/${swapped.id}`, { title: "t", html: "<p>bad</p>" })).status).toBe(451);
  });

  it("still sees a report when sharing was stopped", async () => {
    const page = await s.share(key);
    await s.form(`/report/${page.id}`, { reason: "fraud" });
    await s.api(key, "DELETE", `/v1/pages/${page.id}`);
    expect(await reports()).toMatchObject([{ page: page.id, live: false }]);
    await s.api(OPERATOR, "DELETE", `/operator/reports/${page.id}`);
    expect(await reports()).toEqual([]);
  });

  it("is not flooded with reports", async () => {
    const page = await s.share(key);
    for (let i = 0; i < 5; i++) {
      expect((await s.form(`/report/${page.id}`, { reason: "other" }, "192.0.2.9")).status).toBe(200);
    }
    expect((await s.form(`/report/${page.id}`, { reason: "other" }, "192.0.2.9")).status).toBe(429);
    for (let i = 10; i < 30; i++) await s.form(`/report/${page.id}`, { reason: "other" }, `192.0.2.${i}`);
    expect(await reports()).toHaveLength(20);
  });

  it("withdraws a key with all its pages", async () => {
    const other = await s.uploader("other");
    await s.share(other.key);
    const page = await s.share(other.key);
    const mine = await s.share(key);
    expect((await s.api(OPERATOR, "DELETE", `/operator/uploaders/${other.id}`)).body).toEqual({ deleted: true });
    expect((await s.api(other.key, "GET", "/v1/pages")).status).toBe(401);
    expect((await s.fetch(pathOf(page))).status).toBe(404);
    expect(await s.stored()).toEqual([`pages/${mine.id}`]);
    const { body } = await s.api<{ uploaders: object[] }>(OPERATOR, "GET", "/operator/uploaders");
    expect(body.uploaders).toMatchObject([{ name: "somebody", pages: 1, bytes: 12 }]);
    expect(JSON.stringify(body)).not.toContain("kjp_");
  });

  it("leaves no page of a key that is withdrawn while one is uploaded", async () => {
    // The upload is counted after its key was looked up and before the page is stored.
    await s.sql(
      "CREATE TRIGGER withdrawn AFTER INSERT ON counters WHEN new.key LIKE 'upload:%' BEGIN DELETE FROM uploaders; END",
    );
    try {
      const { status, body } = await s.api<Failure>(key, "POST", "/v1/pages", { title: "t", html: "x", days: 1 });
      expect([status, body.error?.code]).toEqual([401, "unauthorized"]);
    } finally {
      await s.sql("DROP TRIGGER withdrawn");
    }
    expect(await s.sql("SELECT id FROM pages")).toEqual([]);
    expect(await s.stored()).toEqual([]);
  });

  it("can withdraw a key again after a failure", async () => {
    const other = await s.uploader("other");
    const page = await s.share(other.key);
    await s.sql(
      "CREATE TRIGGER broken BEFORE UPDATE OF state ON pages BEGIN SELECT RAISE(ABORT, 'the database is broken'); END",
    );
    try {
      expect((await s.api(OPERATOR, "DELETE", `/operator/uploaders/${other.id}`)).status).toBe(500);
    } finally {
      await s.sql("DROP TRIGGER broken");
    }
    expect((await s.api(OPERATOR, "DELETE", `/operator/uploaders/${other.id}`)).status).toBe(200);
    expect((await s.fetch(pathOf(page))).status).toBe(404);
    expect((await s.api(OPERATOR, "DELETE", `/operator/uploaders/${other.id}`)).status).toBe(404);
  });

  it("has only encrypted connections", async () => {
    // Not through the harness's own proxy, which writes its scheme into the answer.
    const res = await s.harness.getWorker().fetch("http://pages.example/p/x?y", { redirect: "manual" });
    expect([res.status, res.headers.get("location")]).toEqual([308, "https://pages.example/p/x?y"]);
    expect((await s.fetch("/")).headers.get("strict-transport-security")).toContain("max-age=");
    expect((await s.harness.getWorker().fetch("http://127.pages.example/", { redirect: "manual" })).status).toBe(308);
  });

  it("answers on its own computer without encryption", async () => {
    for (const host of ["localhost:8787", "127.0.0.1:8787", "[::1]:8787"]) {
      const res = await s.harness.getWorker().fetch(`http://${host}/`, { redirect: "manual" });
      expect(res.status, host).toBe(404);
    }
  });

  it("has to set the server up first", async () => {
    s = await Server.start({ OPERATOR_KEY: "" });
    expect((await s.api("", "GET", "/operator/reports")).status).toBe(503);
    await s.stop();
    s = await Server.start({ HASH_KEY: "" });
    expect((await s.api(OPERATOR, "GET", "/operator/reports")).status).toBe(503);
  });
});
