import { test } from "node:test";
import assert from "node:assert/strict";
import { controlModel, watchChanges } from "../control-model.js";
import { inboxRows, splitInbox } from "../inbox.js";
import { words } from "../words.js";

const now = Date.parse("2026-12-27T09:00:00Z");
const session = { id: "same", title: "Build", state: "running" };
const queue = data => inboxRows(controlModel(data, words.en, "en"), words.en);

test("one inbox row joins the daemon's reasons and searchable terms only within one host", () => {
  const rows = queue({
    hosts: ["a", "b"].map(serverId => ({ serverId, online: true, sessions: [session] })),
    needsInput: [{ serverId: "a", session, needs: [{ kind: "approval", text: "private" }] }],
    tasks: [{ serverId: "a", sessionId: "same", key: "KAJ-1", title: "release", overdue: true, state: "needs_input" }],
    ledger: [{ serverId: "b", sessionId: "same", id: "record", pullRequests: [{ checks: "failed" }] }],
    inbox: { items: [{ serverId: "a", sessionId: "same", reasons: ["approval", "overdue"] }, { serverId: "b", sessionId: "same", reasons: ["checks"] }] },
  });
  assert.deepEqual(rows.map(r => r.inbox.tags), [["approval", "overdue"], ["checks"]]);
  assert.match(rows[0].search, /release/);
  assert.doesNotMatch(rows[1].search, /release/);
  assert.doesNotMatch(JSON.stringify(rows), /private/);
});

test("the inbox shows every item of the daemon, also without a session, and nothing else", () => {
  const rows = queue({
    hosts: [{ serverId: "a", online: true, sessions: [session, { ...session, id: "failed", state: "failed" }] }],
    tasks: [{ key: "soon", state: "running", eta: new Date(now + 60000).toISOString() }, { key: "later", state: "running" }],
    ledger: [{ serverId: "a", id: "fail", status: "failed" }],
    inbox: { items: [{ serverId: "a", sessionId: "same", reasons: ["checks"] }, { taskKey: "soon", reasons: ["due"] }, { serverId: "a", recordId: "fail", reasons: ["failure"] }] },
  });
  assert.deepEqual(rows.map(r => r.inbox.tags), [["checks"], ["due"], ["failure"]]);
  assert.equal(rows[1].task, "soon");
  assert.deepEqual(queue({ hosts: [{ serverId: "a", online: true, sessions: [session] }] }), []);
});

test("snoozing ends on expiry or a different set of problems", () => {
  const deferred = new Map([["a", { until: now + 900000, reason: "wait" }]]);
  const row = { inbox: { id: "a", tags: ["wait"] } };
  assert.equal(splitInbox([row], deferred, now).later.length, 1);
  assert.equal(splitInbox([row], new Map(deferred), now + 900000).active.length, 1);
  row.inbox.tags.push("overdue");
  assert.equal(splitInbox([row], deferred, now).active.length, 1);
  assert.equal(deferred.size, 0);
});

test("reloading keeps the pin comparison without saving the title, notes or request text", () => {
  let saved;
  const tracking = watchChanges(null, s => { saved = s; });
  tracking.mark([{ key: "x", title: "private", note: "private", requests: ["private"], state: "running", percent: 0 }]);
  assert.doesNotMatch(saved, /private/);
  const loaded = watchChanges(saved);
  assert.equal(loaded.compare([{key:"x", state:"running", percent:50}], new Set(["x"]), words.en).get("x"), "0% → 50%");
  assert.doesNotThrow(() => watchChanges("invalid").compare([], new Set(), words.en));
});
