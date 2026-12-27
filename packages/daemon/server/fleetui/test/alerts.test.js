import assert from "node:assert/strict";
import { test } from "node:test";
import { alertHistory, closestLimits } from "../alerts.js";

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
