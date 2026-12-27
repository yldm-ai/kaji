import assert from "node:assert/strict";
import { test } from "node:test";
import { comparisons, historyOf, samplesCSV, plotSpan, readingAt } from "../trends.js";

const end = Date.parse("2026-12-26T12:00:00Z");
const sample = (seconds, value) => ({ at: end - seconds * 1000, value });
const series = [sample(301, 91), sample(300, 0), sample(20, null), sample(0, 18), sample(-1, 99)];
const host = { key: "one", name: "Desk", metrics: [{ key: "cpu", known: true, series }] };

test("comparisons use one time range and count zero but preserve missing readings", () => {
  const [row] = historyOf([host], "cpu", end, 5);
  assert.equal(row.average, 9);
  assert.equal(row.peak, 18);
  assert.deepEqual(row.series, series.slice(1, 4));
  assert.equal(historyOf([host], "cpu", end, 15)[0].peak, 91);
  assert.equal(historyOf([host], "cpu", end + 3600000, 30)[0].average, null);
});

test("a comparison leaves out stale hosts and missing metrics", () => {
  const hosts = [{ ...host, state: "offline" }, { ...host, state: "failed" },
    { ...host, metrics: [{ key: "cpu", known: false, series }] }];
  assert.deepEqual(historyOf(hosts, "cpu", end, 5), []);
  assert.deepEqual(historyOf([host], "sessions", end, 5), []);
});

test("CSV quotes host names, guards formula prefixes and leaves gaps blank", () => {
  const rows = historyOf([{ ...host, name: '=x,"A"' }], "cpu", end, 5);
  assert.deepEqual(samplesCSV(rows, "cpu").split("\r\n"), [
    '"host","time","cpu"',
    `"'=x,""A""","2026-12-26T11:55:00.000Z","0"`,
    `"'=x,""A""","2026-12-26T11:59:40.000Z",""`,
    `"'=x,""A""","2026-12-26T12:00:00.000Z","18"`,
  ]);
});

test("a short history fills a common axis that grows up to the selected range", () => {
  const a = { series: [sample(10, 1)] }, b = { series: [sample(91, 0)] };
  assert.equal(plotSpan([a], end, 5), 40000);
  assert.equal(plotSpan([a, b], end, 5), 120000);
  assert.equal(plotSpan([{ series }], end, 5), 300000);
});

test("peak time is the most recent match in the window, even for zero", () => {
  const data = [{ ...host, metrics: [{ key: "cpu", known: true, series: [sample(10, 0), sample(0, 0)] }] }];
  const [row] = historyOf(data, "cpu", end, 5);
  assert.equal(row.peakAt, end);
  assert.equal(row.peak, 0);
  assert.equal(historyOf(data, "cpu", end + 600000, 5)[0].peakAt, null);
});

test("a locked time reads the closest sample without filling missing values", () => {
  assert.equal(readingAt(series, end - 300000), 0);
  assert.equal(readingAt(series, end - 13000), null);
  assert.equal(readingAt(series, end - 120000), null);
  assert.equal(readingAt(series, end), 18);
  assert.equal(readingAt([], end), null);
});

test("one host compares simultaneous resources, multiple hosts compare one resource", () => {
  const desk = { ...host, metrics: [...host.metrics, { key: "memory", known: true, series: [sample(20, 60), sample(0, 30)] },
    { key: "sessions", known: true, series: [sample(20, 0), sample(0, 1)] }] };
  const rows = historyOf([desk], "cpu", end, 5);
  const entries = comparisons([desk], rows, end, 5);
  assert.deepEqual(entries.map(r => r.metric), ["cpu", "memory", "sessions"]);
  assert.deepEqual(entries.map(r => readingAt(r.series, entries[1].peakAt)), [null, 60, 0]);
  assert.equal(rows[0].name, "Desk");
  assert.equal(comparisons([desk, host], rows, end, 5), rows);
});
