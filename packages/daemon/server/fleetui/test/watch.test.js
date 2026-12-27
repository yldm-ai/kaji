import assert from "node:assert/strict";
import { test } from "node:test";
import { readRules, warnings } from "../watch.js";
import { alertHistory, alertKey, keepSeen } from "../alerts.js";

const at = 1000000;
const rules = { cpu: 70, memory: 80, seconds: 60 };
const metric = (key, value) => ({
  key, value, known: true, series: Array.from({ length: 7 }, (_, i) => ({ at: at - i * 10000, value })).reverse(),
});
const host = { key: "one", state: "active", metrics: [metric("cpu", 70), metric("memory", 79)] };

test("browser warnings are opt-in, validate stored rules and ignore unknown keys", () => {
  assert.deepEqual(readRules("{"), { cpu: 0, memory: 0, seconds: 0 });
  assert.deepEqual(readRules('{"cpu":101,"memory":-1,"seconds":20}'), readRules(null));
  assert.deepEqual(readRules(JSON.stringify({ ...rules, disk: 90 })), rules);
  assert.deepEqual(warnings(host, at, readRules(null)), []);
});

test("only continuous observed time above the threshold counts", () => {
  assert.deepEqual(warnings(host, at, rules), [{ key: "cpu", limit: 70, since: at - 60000 }]);
  for (const value of [null, 69]) {
    const cpu = metric("cpu", 71);
    cpu.series[4].value = value;
    assert.deepEqual(warnings({ ...host, metrics: [cpu] }, at, rules), []);
  }
  const cpu = metric("cpu", 83);
  cpu.series.splice(2, 3);
  assert.deepEqual(warnings({ ...host, metrics: [cpu] }, at, rules), []);
  assert.deepEqual(warnings(host, at, { ...rules, seconds: 300 }), []);
  assert.equal(warnings(host, at, { ...rules, memory: 50, seconds: 0 }).length, 2);
});

test("offline and missing readings do not alert and the daemon takes precedence", () => {
  for (const change of [{ state: "offline" }, { state: "failed" }, { placement: { reason: "cpu" } },
    { metrics: [{ ...metric("cpu", 95), known: false }] }]) {
    assert.deepEqual(warnings({ ...host, ...change }, at, rules), []);
  }
});

test("changing a rule re-evaluates a repeated reading without clearing real alerts", () => {
  const observe = alertHistory();
  const busy = { ...host, placement: { reason: "disk", wrong: true } };
  observe([busy], at);
  const latest = observe([{ ...busy, warnings: warnings(host, at, rules) }], at, true)[0];
  assert.equal(latest.kind, "changed");
  assert.deepEqual(latest.reasons, ["disk", "watch/cpu/70"]);
  assert.deepEqual(observe([busy], at, true)[0].reasons, ["disk"]);
});

test("read marks survive a rolling chart and reset on recovery, gaps, new episodes or clock reversal", () => {
  const h = { ...host, warnings: warnings(host, at, rules) };
  const seen = new Map([[alertKey(h, at), at]]);
  const advance = since => keepSeen([{ ...h, warnings: [{ ...h.warnings[0], since }] }], at + 90000, seen);
  assert.equal(advance(at - 10000).size, 1);
  assert.equal(advance(at + 10000).size, 0);
  assert.equal(keepSeen([], at + 5000, seen).size, 0);
  assert.equal(keepSeen([h], at - 5000, seen).size, 0);
  const episode = start => ({ ...host, placement: { reason: "cpu", wrong: true }, placementHistory: [{ reason: "cpu", start, end: at / 1000 }] });
  assert.notEqual(alertKey(episode(100), at), alertKey(episode(500), at));
});
