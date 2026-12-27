import { test } from "node:test";
import assert from "node:assert/strict";
import { controlModel, watchChanges } from "../control-model.js";
import { inboxRows, splitInbox } from "../inbox.js";
import { words } from "../words.js";

const now = Date.parse("2026-12-27T09:00:00Z");
const session = { id: "same", title: "Build", state: "running" };
const queue = data => inboxRows(controlModel(data, words.en, "en"), now, words.en);

test("one inbox row joins related reasons and searchable terms only within one host", () => {
  const rows = queue({
    hosts: ["a", "b"].map(serverId => ({ serverId, online: true, sessions: [session] })),
    needsInput: [{ serverId: "a", session, needs: [{ kind: "approval", text: "private" }] }],
    tasks: [{ serverId: "a", sessionId: "same", key: "KAJ-1", title: "release", overdue: true, state: "needs_input" }],
    ledger: [{ serverId: "b", sessionId: "same", id: "record", pullRequests: [{ checks: "failed" }] }],
  });
  assert.deepEqual(rows.map(r => r.inbox.tags), [["approval", "overdue"], ["checks"]]);
  assert.match(rows[0].search, /release/);
  assert.doesNotMatch(rows[1].search, /release/);
  assert.doesNotMatch(JSON.stringify(rows), /private/);
});

test("only pending deadlines in the next hour, live failures and current tests enter the queue", () => {
  const rows = queue({
    hosts: [{ serverId: "old", online: false, sessions: [{ ...session, state: "failed" }] },
      { serverId: "a", online: true, sessions: [{ ...session, progress: { tests: { failed: 2 } } }] }],
    tasks: [60, 61].map(n => ({ key: String(n), state: "running", eta: new Date(now + n * 60000).toISOString() })),
    ledger: [{ id: "past", status: "archived", pullRequests: [{ checks: "failed" }] }, { id: "fail", status: "failed" }],
  });
  assert.deepEqual(rows.map(r => r.inbox.tags), [["checks"], ["due"], ["failure"]]);
  assert.equal(rows[1].task, "60");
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
