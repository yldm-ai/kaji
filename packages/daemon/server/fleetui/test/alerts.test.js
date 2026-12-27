import assert from "node:assert/strict";
import { test } from "node:test";
import { alertSummary, alertHistory, closestLimits } from "../alerts.js";
import { reviewMetric } from "../review.js";
import { words } from "../words.js";

const h = { serverId: "x", name: "Desk", state: "active" };
const busy = { ...h, placement: { wrong: true, reason: "cpu" } };
const offline = { ...h, state: "offline" };

test("a redraw or a repeat reading does not add another event", () => {
  const observe = alertHistory();
  assert.equal(observe([busy], 1).length, 1);
  assert.equal(observe([busy], 1).length, 1);
  assert.equal(observe([{ ...busy, name: "Renamed", metrics: [{ value: 97 }] }], 2).length, 1);
  assert.equal(observe([busy, { ...busy, serverId: "y" }], 3).length, 2);
});

test("recovery requires a reading from the same host and keeps the previous reasons", () => {
  const observe = alertHistory();
  observe([busy], 1);
  observe([offline], 2);
  observe([{ ...busy, rollout: { state: "failed" } }], 3);
  const events = observe([h], 4);
  assert.deepEqual(events.map(e => e.kind), ["cleared", "changed", "changed", "detected"]);
  assert.deepEqual(events[0].reasons, ["cpu", "updateFailed"]);
  assert.equal(events[0].at, 4);
  observe([offline], 5);
  observe([], 6);
  assert.equal(observe([h], 7).length, 5);
});

test("the page bounds its log and resets when the clock goes back", () => {
  const observe = alertHistory();
  for (let i = 1; i <= 60; i++) observe([i % 2 ? busy : h], i);
  assert.equal(observe([h], 61).length, 50);
  assert.deepEqual(observe([h], 1), []);
});

test("the healthy overview compares relative headroom and ignores missing limits", () => {
  const cpu = (value, limit) => [{ key: "cpu", known: true, value, limit, limitText: limit + "%" }];
  const hosts = [{ ...h, name: "high reading", metrics: cpu(60, 90) }, { ...h, name: "nearer", metrics: cpu(36, 40) },
    { ...offline, metrics: cpu(99, 100) }, { ...h, metrics: [{ ...cpu(90, 90)[0], limitText: "–" }] }];
  const [nearest] = closestLimits(hosts);
  assert.equal(nearest.host.name, "nearer");
  assert.equal(nearest.share, .9);
  assert.deepEqual(closestLimits([{ ...h, metrics: cpu(null, 95) }]), []);
});

test("a change keeps its own readings, limits and five minutes of history", () => {
  const observe = alertHistory(), at = 1000000;
  const series = [{ at: at - 300001, value: 3 }, { at: at - 300000, value: 0 },
    { at: at - 10000, value: null }, { at, value: 146 }];
  const metric = { key: "cpu", known: true, value: 146, limit: 80, limitText: "80%", series };
  const [event] = observe([{ ...busy, metrics: [metric] }], at);
  assert.equal(observe.active("x"), event);
  metric.value = 40;
  series.at(-1).value = 40;
  metric.limit = 95;
  observe([{ ...busy, metrics: [metric] }], at + 1000);
  assert.equal(observe.active("x"), event);
  const [recovery] = observe([{ ...h, metrics: [metric] }], at + 2000);
  assert.equal(observe.active("x"), undefined);
  assert.equal(recovery.metrics[0].value, 40);
  const reading = reviewMetric(event.metrics[0], event.at, words.zh);
  assert.equal(reading.text, "146%");
  assert.equal(reading.limit, 80);
  assert.ok(reading.max >= 146);
  assert.deepEqual(reading.series.map(p => p.value), [0, null, 146]);
});

test("offline history leaves the gap to the observation blank and omits a missing limit", () => {
  const metric = { key: "sessions", known: true, value: 7, limit: 8, limitText: "–",
    series: [{ at: 80000, value: 4 }, { at: 100000, value: 7 }] };
  const [event] = alertHistory()([{ ...offline, metrics: [metric] }], 100000);
  const reading = reviewMetric(event.metrics[0], event.at, words.en);
  assert.equal(reading.text, "–");
  assert.equal(reading.limitText, "–");
  assert.deepEqual(reading.series, [{ at: -200000, value: null }, { at: 80000, value: 4 }, { at: 100000, value: null }]);
});

test("an active issue remains reviewable after it rolls out of the change log", () => {
  const observe = alertHistory(), [initial] = observe([busy], 1);
  for (let i = 2; i <= 55; i++) observe([busy, { ...(i % 2 ? busy : h), serverId: "y" }], i);
  assert.equal(observe.active("x"), initial);
  observe([], 56);
  assert.equal(observe.active("x"), undefined);
});

test("a copied alert records the observation without raw errors, IDs or stale measurements", () => {
  const metrics = [{ label: "CPU", known: true, value: 98, text: "98%", limitText: "80%" }];
  const summary = alertSummary([{ ...busy, serverId: "private", metrics },
    { ...offline, name: "Other", error: "sensitive", metrics }], 1000, words.en);
  assert.match(summary, /1970-01-01T00:00:01.000Z/);
  assert.match(summary, /Desk · CPU busy\nCPU 98% \/ 80%/);
  assert.match(summary, /Other · Offline$/);
  assert.doesNotMatch(summary, /private|sensitive/);
});
