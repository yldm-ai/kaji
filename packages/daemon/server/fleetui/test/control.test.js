import assert from "node:assert/strict";
import { test } from "node:test";
import { breakdown, controlModel, groups, lookupCommand, pullRequestURL, relatedWork, watchChanges, watchlist } from "../control-model.js";
import { words } from "../words.js";

const online = { serverId: "a", name: "Build", online: true, placement: { load: { slots: 3, running: 1 } } };
const offline = { ...online, serverId: "b", name: "Away", online: false };
const session = (id, state) => ({ id, title: id, state, provider: "Codex" });
const wait = (serverId, id, ageSeconds) => ({ serverId, session: { id }, ageSeconds, stuck: true });
const titles = list => list.map(row => row.title);

test("priority is per host, includes requests from running sessions and never repeats a session", () => {
  const data = {
    hosts: [
      { ...online, sessions: [session("failed", "failed"), session("short", "needs_input"), session("long", "running")] },
      { ...offline, sessions: [session("short", "needs_input"), session("previous", "running")] },
    ],
    tasks: [{ key: "KAJ-57", serverId: "a", sessionId: "short" }],
    needsInput: [wait("a", "short", 15), wait("a", "long", 300), wait("b", "short", 500)],
  };
  const { sessions, summary } = controlModel(data, words.en, "en");
  assert.deepEqual(summary, { online: 1, hosts: 2, slots: 3, running: 1, attention: ["failed", "short", "long"] });
  const { urgent, current, past } = groups(sessions, null, "");
  assert.deepEqual(titles(groups(sessions, null, "", "needs_input").urgent), ["long", "short"]);
  assert.deepEqual(titles(urgent), ["long", "short", "failed"]);
  assert.match(urgent[1].info, /KAJ-57/);
  assert.match(urgent[1].alert, /15s/);
  assert.deepEqual(titles(current), ["short", "previous"]);
  assert.match(current[0].info, /last known/);
  assert.doesNotMatch(current[0].info, /KAJ-57/);
  assert.ok(!current[0].alert && !past.length);
});

test("search looks inside finished work, within a host, without indexing private fields", () => {
  const done = { ...session("abc", "done"), title: "Check build", kept: { cause: "open_pr", pullRequest: 42 } };
  const { sessions } = controlModel({ hosts: [{ ...online, sessions: [done] }, { ...offline, sessions: [done] }] }, words.en, "en");
  assert.equal(groups(sessions, null, "").past.length, 2);
  const match = groups(sessions, "a", " ABC  CoDex  #42 ");
  assert.equal(match.past.length, 0);
  assert.deepEqual(titles(match.current), ["Check build"]);
  assert.deepEqual(groups(sessions, "b", "KAJ-57").current, []);
  const { ledger } = controlModel({ ledger: [{ id: "t", status: "failed", failure: "sensitive", prompt: "sensitive" }] }, words.en, "en");
  assert.doesNotMatch(JSON.stringify(ledger), /sensitive/);
});

test("limits, task deadlines and ledger outcomes survive filtering and translation", () => {
  const data = {
    hosts: [{ ...online, placement: { reason: "cpu", load: { slots: 7, cpuPercent: 97, caps: { maxCpuPercent: 90 } } },
      load: { level: "severe", pressure: { kind: "cpu" } } }],
    tasks: [{ key: "T1", pending: true, overdue: true }],
    ledger: [
      { id: "a", status: "running", progress: { done: 2, total: 5 }, branch: "feature", pullRequests: [{ number: 3, state: "merged", rollout: { version: "v2" } }] },
      { id: "b", status: "archived", outcome: "failed", acceptance: { status: "rejected" } },
    ],
  };
  for (const [language, t] of Object.entries(words)) {
    const { hosts, tasks, ledger, summary } = controlModel(data, t, language);
    assert.equal(summary.slots, 0);
    assert.match(hosts[0].capacity, /97%.*90%/);
    assert.equal(hosts[0].action, t.check.cpu);
    assert.equal(tasks[0].label, t.work.pending);
    assert.equal(tasks[0].alert, t.work.overdue);
    const { current, past } = groups(ledger, null, "");
    assert.match(current[0].info, /2\/5.*feature.*#3.*v2/);
    assert.ok(past[0].label.includes(t.work.states.failed));
    assert.ok(past[0].info.includes(t.work.rejected));
  }
});

test("a host with no slot gets the same explanation as on Status", () => {
  const placement = { reason: "no_slot", load: { running: 1 } };
  const { hosts } = controlModel({ hosts: [{ ...online, placement }] }, words.zh, "zh");
  assert.equal(hosts[0].capacity, words.zh.work.noRoom + words.zh.reasons.no_slot);
});

test("state filters reveal finished work and exclude stale activity", () => {
  const sessions = [session("active", "running"), session("closed", "closed")];
  const m = controlModel({ hosts: [{ ...online, sessions }, { ...offline, sessions }] }, words.en, "en");
  assert.deepEqual(titles(groups(m.sessions, null, "", "running").current), ["active"]);
  assert.deepEqual(titles(groups(m.sessions, "a", "", "finished").current), ["closed"]);
});

test("related work follows a session on one server, even if IDs repeat on another", () => {
  const data = {
    hosts: [online, offline].map(h => ({ ...h, sessions: [session("se-1", "running")] })),
    tasks: [{ serverId: "a", sessionId: "se-1", key: "issue" }, { key: "pending" }],
    ledger: ["a", "b"].map(serverId => ({ serverId, id: "tk-1", sessionId: "se-1", status: "running" })),
  };
  const m = controlModel(data, words.en, "en");
  assert.deepEqual(relatedWork(m, m.sessions[0]), [m.tasks[0], m.ledger[0]]);
  assert.deepEqual(relatedWork(m, m.ledger[1]), [m.sessions[1]]);
  assert.deepEqual(relatedWork(m, m.tasks[1]), []);
});

test("progress prefers a reported zero, falls back to steps or todos and keeps only test counts", () => {
  const sessions = [
    { percent: 0, step: 1, steps: 2, tests: { passed: 4, failed: 2, summary: "sensitive" }, phase: "testing" },
    { step: 1, steps: 4 }, { todo: { done: 2, total: 3 } }, { todo: { total: 0 } },
  ].map((progress, i) => ({ ...session("s" + i, "running"), progress }));
  const m = controlModel({ hosts: [{ ...online, sessions }] }, words.zh, "zh");
  assert.deepEqual(m.sessions.map(r => r.percent), [0, 25, 67, null]);
  assert.deepEqual(m.sessions[0].tests, { passed: 4, failed: 2, skipped: 0 });
  assert.doesNotMatch(JSON.stringify(m), /sensitive/);
  assert.equal(groups(m.sessions, null, "测试中").current.length, 1);
});

test("pinned work stays visible and recent order uses the reported time", () => {
  const sessions = ["running", "done", "running"].map((state, i) =>
    ({ ...session("s" + i, state), progressAt: "2026-12-26T12:00:0" + i + "Z" }));
  const m = controlModel({ hosts: [{ ...online, sessions }] }, words.en, "en");
  const pins = new Set([m.sessions[1].key]);
  assert.deepEqual(titles(groups(m.sessions, null, "", "all", true, pins).current), ["s1", "s2", "s0"]);
  assert.deepEqual(titles(groups(m.sessions, null, "", "pinned", false, pins).current), ["s1"]);
});

test("only a plain ID can enter a command and only a GitHub pull request becomes a link", () => {
  assert.equal(lookupCommand({ session: "se-1" }), "kaji-cli control sessions se-1");
  assert.equal(lookupCommand({ record: "tk-1", session: "se-1" }), "kaji-cli tasks show tk-1");
  for (const session of ["-flag", "name with spaces", "x;echo", "$(echo)", "id\ncmd"]) assert.equal(lookupCommand({ session }), "");
  const url = "https://github.com/team/kaji/pull/12";
  assert.equal(pullRequestURL(url), url);
  for (const value of ["javascript:alert(1)", url + "?x", "https://github.com.example/team/kaji/pull/12"]) assert.equal(pullRequestURL(value), "");
});

test("capacity uses the same estimate for older hosts and excludes offline hosts", () => {
  const placement = { load: { running: 2, caps: { maxSessions: 6 } } };
  const m = controlModel({ hosts: [{ ...online, placement }, { ...offline, placement }] }, words.en, "en");
  assert.equal(m.summary.slots, 4);
  assert.equal(m.hosts[0].capacity, words.en.room(4));
});

test("a reader can find requests by kind without indexing what was asked", () => {
  const needs = [{ kind: "approval", text: "sensitive" }, { kind: "approval" }, { kind: "sensitive" }];
  const m = controlModel({ hosts: [{ ...online, sessions: [session("a", "running")] }],
    needsInput: [{ ...wait("a", "a", 310), needs }] }, words.zh, "zh");
  assert.equal(groups(m.sessions, null, "审批", "stuck").urgent.length, 1);
  assert.equal(m.sessions[0].waitingFor, "审批");
  assert.doesNotMatch(JSON.stringify(m), /sensitive/);
});

test("an overdue task brings its session to the front on its own host", () => {
  const hosts = ["a", "b"].map(serverId => ({ ...online, serverId, sessions: [session("same", "running")] }));
  const tasks = [{ serverId: "b", sessionId: "same", key: "late", state: "running", overdue: true }];
  const m = controlModel({ hosts, tasks }, words.en, "en");
  assert.deepEqual(groups(m.sessions, null, "").urgent, [m.sessions[1]]);
  assert.equal(m.sessions[1].alert, words.en.panel.late);
  assert.equal(groups(m.tasks, null, "", "late").urgent.length, 1);
});

test("the segments count each session once and filter the matching rows", () => {
  const m = controlModel({
    hosts: [{ ...online, sessions: ["running", "failed", "waiting_input", "needs_input", "done", "queued"].map(state => session(state, state)) },
      { ...offline, sessions: [session("running", "running")] }],
    needsInput: [wait("a", "running", 500)],
  }, words.en, "en");
  const counts = breakdown(m.sessions, null);
  assert.deepEqual(counts, { running: 1, waiting: 2, failed: 1, finished: 1, stale: 1, other: 1 });
  assert.equal(breakdown(m.sessions, "b").running, 0);
  for (const [state, n] of Object.entries(counts)) {
    const match = groups(m.sessions, null, "", state);
    assert.equal(match.urgent.length + match.current.length, n);
  }
});

test("the watchlist joins the three types of work without mixing IDs or hosts", () => {
  const m = controlModel({
    hosts: [online, offline].map(h => ({ ...h, sessions: [session("same", "done")] })),
    tasks: [{ serverId: "a", key: "same", state: "running" }],
    ledger: [{ serverId: "a", id: "same", status: "archived" }],
  }, words.en, "en");
  const rows = [m.sessions[1], m.tasks[0], m.ledger[0]], pins = new Set(rows.map(r => r.key));
  assert.deepEqual(watchlist(m, pins), rows);
  assert.equal(groups(watchlist(m, pins), null, "", "all", false, pins).past.length, 0);
  pins.delete(m.tasks[0].key);
  assert.deepEqual(watchlist(m, pins), [m.sessions[1], m.ledger[0]]);
});

test("watch changes ignore age and language but compare progress and tests with the last mark", () => {
  const tracking = watchChanges(), pins = new Set(["a"]);
  const row = { key: "a", state: "running", percent: 0, tests: { failed: 0 } };
  assert.equal(tracking.compare([row], pins, words.zh).size, 0);
  assert.equal(tracking.compare([{ ...row, age: 15, alert: "wait" }], pins, words.en).size, 0);
  const updated = { ...row, percent: 50, tests: { failed: 1 } };
  const changes = tracking.compare([updated], pins, words.en);
  assert.equal(changes.get("a"), "0% → 50% · Failed tests 0 → 1");
  assert.equal(tracking.compare([{ ...updated, percent: 70 }], pins, words.zh).get("a"), "0% → 70% · 测试失败 0 → 1");
  tracking.mark([updated]);
  assert.equal(tracking.compare([updated], pins, words.zh).size, 0);
  assert.equal(tracking.compare([{ ...updated, percent: 75 }], pins, words.zh).get("a"), "50% → 75%");
});

test("marking one host leaves the other alone and removing a pin drops its baseline", () => {
  const tracking = watchChanges(), pins = new Set(["a", "b"]);
  const rows = [...pins].map(key => ({ key, state: "running" }));
  tracking.compare(rows, pins, words.en);
  const updated = rows.map(row => ({ ...row, state: "done" }));
  tracking.mark([updated[0]]);
  assert.deepEqual([...tracking.compare(updated, pins, words.en).keys()], ["b"]);
  tracking.compare([updated[0]], new Set(["a"]), words.en);
  assert.equal(tracking.compare(updated, pins, words.en).size, 0);
});

test("a disappeared row is not completion, and stale work reports only the connectivity change", () => {
  const tracking = watchChanges(), pins = new Set(["a"]), row = { key: "a", state: "running" };
  tracking.mark([row]);
  assert.equal(tracking.compare([], pins, words.en).size, 0);
  assert.equal(tracking.compare([{ ...row, old: true, state: "done" }], pins, words.en).get("a"), "Online → Offline");
  assert.equal(tracking.compare([{ ...row, needsAnswer: true }], pins, words.en).get("a"), "Needs an answer");
});

test("Control explains a placement block even without a separate pressure warning", () => {
  const load = { running: 0, reserved: 1, cpuPercent: 98, memoryPercent: 62, load1: 42, cores: 20, caps: { maxCpuPercent: 80 } };
  for (const [lang, t] of Object.entries(words)) {
    const host = extra => {
      const model = controlModel({ hosts: [{ ...online, placement: { load, reason: "cpu" }, ...extra }] }, t, lang);
      return { ...model.hosts[0], readings: model.readings.get(online.serverId) };
    };
    const idle = host({});
    assert.equal(idle.action, t.idle + t.unitSpace + t.check.cpu);
    assert.equal(idle.recovery, t.clears(t.cpu, "70%"));
    assert.deepEqual(idle.readings.map(r => r.value), ["98%", "62%", "42.00"]);
    assert.equal(host({ sessions: [{ id: "a", state: "running" }] }).action, t.check.cpu);
    assert.equal(host({ online: false }).action, "");
    for (const stale of [host({ online: false }), host({ placement: { load, reason: "no_answer" } })]) {
      assert.deepEqual(stale.readings, []);
      assert.equal(stale.recovery, "");
    }
  }
});

test("a blocked session asks for attention without counting as needing an answer", () => {
  const model = controlModel({ hosts: [{ ...online, sessions: [session("stopped", "blocked"), session("asks", "needs_input")] }],
    needsInput: [wait("a", "asks", 60)], blocked: [wait("a", "stopped", 300)] }, words.en, "en");
  assert.deepEqual(groups(model.sessions, null, "", "needs_input").urgent.map(r => r.title), ["asks"]);
  assert.deepEqual(groups(model.sessions, null, "", "blocked").urgent.map(r => r.title), ["stopped"]);
  assert.equal(model.sessions.find(r => r.title === "stopped").attention, true);
  assert.equal(breakdown(model.sessions, null).waiting, 2);
});
