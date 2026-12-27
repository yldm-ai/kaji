import { test } from "node:test";
import assert from "node:assert/strict";
import { hourlyImpact, incidentCSV, selectIncidents, timeline } from "../timeline.js";

const at = 100000000;
const span = (start, end, reason) => ({ start, end, reason });
const host = (key, placementHistory) => ({ key, name: key, placementHistory });

test("a gap ends observation without implying recovery or counting sleeping time", () => {
  const h = host("a", [span(90000, 98000, "cpu"), span(99000, 99500, "memory"), span(99500, 99990)]);
  const result = timeline([h], at, 1);
  assert.equal(result.rows[0].observed, 2590);
  assert.equal(result.rows[0].seconds, 2100);
  assert.deepEqual(result.incidents.map(s => [s.from, s.seconds, s.state]), [[96400, 1600, "interrupted"], [99000, 500, "ended"]]);
  assert.equal(result.rows[0].spans.at(-1).state, "ongoing");
});

test("cause, host and duration filters preserve the full source history", () => {
  const report = timeline([host("one", [span(98000, 98200, "no_answer"), span(98200, 99000, "offline"), span(99000, 99999, "off")]),
    host("two", [span(98000, 99000, "cpu"), span(99000, 100000, "no_slot")]), host("legacy")], at, 6);
  assert.equal(report.incidents.length, 3);
  assert.equal(selectIncidents(report.incidents, "one", "offline", "longest")[0].seconds, 800);
  assert.equal(selectIncidents(report.incidents, null, "cpu", "recent").length, 1);
  assert.equal(report.rows[2].observed, 0);
  assert.equal(report.incidents[0].seconds, 200);
});

test("the hourly preview counts a host once per hour and preserves unknown hours", () => {
  const hours = hourlyImpact(timeline([host("a", [span(97600, 98100, "cpu"), span(98100, 99000, "memory")]),
    host("b", [span(96500, 99999)])], at, 24));
  assert.equal(hours.length, 24);
  assert.deepEqual(hours.at(-1), { start: 96400, observed: 2, affected: 1 });
  assert.equal(hours.at(-2).observed, 0);
});

test("incident export quotes host names and separates window limits from original readings", () => {
  const report = timeline([host('=a,"b"', [{ ...span(94000, 97500, "disk"), value: 0, limit: 10 }])], at, 1);
  const row = incidentCSV(report.incidents).split("\r\n")[1];
  assert.match(row, /^"'=a,""b""","disk"/);
  assert.match(row, /"1100","interrupted","0","10","GiB"$/);
});
