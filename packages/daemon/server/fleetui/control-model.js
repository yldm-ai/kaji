// Only fields intended for the read-only page enter the list or its search index.
import { advice, blockedBy, duration, recovery, room } from "./model.js";

const join = (...parts) => parts.filter(Boolean).join(" · ");
const hostKey = h => h.serverId || h.hostId || "";
const sessionKey = (h, id) => JSON.stringify([hostKey(h), id]);
const label = (dict, key) => Object.hasOwn(dict, key) ? dict[key] : key;
const finished = state => ["done", "closed", "archived"].includes(state);

function currentLoad(h) {
  return h.online && !["no_answer", "outdated"].includes(h.placement?.reason) ? h.placement?.load : null;
}

// Keep changing readings out of the inspector's comparison so a new sample
// does not remove the copy button or selection underneath the reader.
function hostReadings(load, t) {
  const readings = [];
  if (load) {
    for (const [key, value, cap] of [["cpu", load.cpuPercent, load.caps?.maxCpuPercent], ["memory", load.memoryPercent, load.caps?.maxMemoryPercent]]) {
      if (Number.isFinite(value)) readings.push({ label: t[key], value: Math.round(value) + "%", limit: cap > 0 ? t.limitLine(cap + "%") : "", over: value >= cap && cap > 0 });
    }
    if (Number.isFinite(load.load1)) readings.push({ label: t.load1, value: load.load1.toFixed(2), limit: load.cores > 0 ? t.cores + " " + load.cores : "" });
  }
  return readings;
}

function hostInfo(h, t) {
  const w = t.work, p = h.placement, load = p?.load;
  const ready = h.online && !p?.reason && load;
  const estimate = ready && load.slots == null ? room(load, t) : null;
  const slots = ready ? load.slots ?? estimate.slots : 0;
  let capacity = w.unreachable;
  if (h.online) {
    capacity = p?.reason || !load
      ? w.noRoom + blockedBy(p?.reason || "no_answer", load, t)
      : estimate?.title ?? w.room((load.running || 0) + (load.reserved || 0), slots);
  }
  const pressure = h.online && h.load?.level, kind = h.load?.pressure?.kind;
  const short = ["warning", "severe"].includes(pressure);
  const current = currentLoad(h);
  const resource = short ? kind : p?.reason;
  return {
    key: hostKey(h), name: h.name, online: h.online,
    capacity, slots,
    warning: short ? w.pressure[pressure](w.resource[kind] || w.resource.other) : "",
    recovery: recovery(p?.reason, current, t),
    action: h.online && ["cpu", "memory", "disk"].includes(resource) ? advice(resource, current, t, h.sessions?.some(s => s.state === "running")) : "", error: h.error,
  };
}

export function controlModel(data, t, language) {
  const w = t.work, hosts = data.hosts || [], tasks = data.tasks || [];
  const taskOf = new Map(tasks.filter(k => k.sessionId).map(k => [sessionKey(k, k.sessionId), k.key]));
  const overdue = new Set(tasks.filter(k => k.overdue && k.sessionId).map(k => sessionKey(k, k.sessionId)));
  const waitOf = new Map([...(data.needsInput || []), ...(data.blocked || [])].map(n => [sessionKey(n, n.session.id), n]));
  const date = new Intl.DateTimeFormat(language, { dateStyle: "short", timeStyle: "short" });
  const when = at => Date.parse(at) > 0 ? date.format(new Date(at)) : "";
  const entry = (h, id, title, state, info, alert, old, extra = "") => ({
    key: sessionKey(h, id), host: hostKey(h), title, state, info, alert, old,
    label: label(w.states, state), finished: finished(state),
    search: [id, title, info, state, label(w.states, state), extra].join(" ").toLowerCase(),
  });
  // Show the kinds of requests without putting their text in the search index.
  const needs = list => [...new Set((list || []).map(n => n.kind).filter(k => Object.hasOwn(w.requestKinds, k)))];
  const sessions = hosts.flatMap(h => (h.sessions || []).map(s => {
    const key = sessionKey(h, s.id), wait = waitOf.get(key);
    const age = wait && duration(wait.ageSeconds || 0, t), stuck = wait?.stuck && h.online;
    const kept = s.kept && Object.hasOwn(w.kept, s.kept.cause) && w.kept[s.kept.cause](s.kept.commits ?? s.kept.pullRequest ?? s.kept.branch);
    const info = join(h.name, !h.online && w.last, age && !stuck && w.waited(age), taskOf.get(key), s.provider, s.model, kept);
    const row = entry(h, s.id, s.title || w.untitled, s.state, info, join(stuck && w.stuck(age), overdue.has(key) && t.panel.late), !h.online);
    const p = s.progress || {};
    row.session = s.id;
    row.note = kept;
    row.provider = join(s.provider, s.model);
    row.repository = s.repository;
    row.branch = s.branch;
    row.phase = p.phase;
    row.percent = p.percent ?? (p.steps ? Math.round(100 * (p.step || 0) / p.steps) : percentage(p.todo));
    row.changed = s.progressAt || p.reportedAt || p.todo?.at;
    row.stuck = !!stuck;
    row.overdueTask = overdue.has(key);
    if (p.tests) row.tests = { passed: p.tests.passed || 0, failed: p.tests.failed || 0, skipped: p.tests.skipped || 0 };
    row.prs = [...new Set([...(s.pullRequests || []), p.pullRequest].filter(Boolean))].map(url => ({ url }));
    row.requests = needs(wait?.needs || p.needs);
    row.needsAnswer = s.state !== "blocked" && (!!wait || s.state === "needs_input");
    row.blocked = s.state === "blocked";
    row.attention = h.online && (row.needsAnswer || row.blocked || row.overdueTask || s.state === "failed");
    row.wait = age && w.waited(age);
    row.age = wait?.ageSeconds || 0;
    return row;
  }));
  const registered = tasks.map(k => {
    const state = k.pending ? "needs_input" : k.state || "unknown";
    const info = join(k.hostName, k.hostOffline && w.stale, k.eta && w.eta(when(k.eta)));
    const row = entry(k, k.key, join(k.key, k.title), state, info, k.overdue && w.overdue, k.hostOffline, k.sessionId);
    row.session = k.sessionId;
    row.task = k.key;
    row.changed = k.registeredAt;
    row.eta = k.eta;
    row.late = !!k.overdue;
    row.attention = row.late;
    if (k.pending) row.label = w.pending;
    return row;
  });
  const ledger = (data.ledger || []).map(k => {
    const state = (k.status || "unknown").replace("-", "_"), pr = k.pullRequests?.at(-1);
    const progress = !finished(state) && k.progress?.total && `${k.progress.done || 0}/${k.progress.total}`;
    const info = join(k.hostName, k.hostOffline && w.stale, k.needs?.length && w.needs(duration(k.needs[0].ageSeconds || 0, t)),
      progress, k.branch, pr && join(`#${pr.number} ${w[pr.state] || ""}`.trim(), pr.rollout && w.carried(pr.rollout.version)),
      k.acceptance && w[k.acceptance.status], when(k.updatedAt));
    const row = entry(k, k.id, join(k.key, k.title || w.untitled), state, info, "", k.hostOffline, k.sessionId);
    row.session = k.sessionId;
    row.task = k.key;
    row.record = k.id;
    row.requests = needs(k.needs);
    row.note = k.acceptance && w[k.acceptance.status];
    row.wait = k.needs?.length ? w.needs(duration(k.needs[0].ageSeconds || 0, t)) : "";
    row.provider = join(k.provider, k.model);
    row.branch = k.branch;
    row.percent = percentage(k.progress);
    row.changed = k.updatedAt;
    row.created = k.createdAt;
    row.ended = k.finishedAt;
    row.phase = k.phase;
    row.prs = (k.pullRequests || []).map(({ url, number, state, checks, rollout }) => ({ url, number, state, checks, version: rollout?.version }));
    if (state === "archived" && k.outcome) row.label = join(row.label, label(w.states, k.outcome));
    return row;
  });
  for (const [kind, rows] of Object.entries({ sessions, tasks: registered, ledger })) {
    for (const row of rows) {
      row.kind = kind;
      row.key = kind + ":" + row.key;
      row.waitingFor = row.requests?.map(k => w.requestKinds[k]).join(" · ");
      row.search += " " + [row.waitingFor, row.repository, row.branch, row.provider, row.phase, t.work.phases[row.phase], row.task].filter(Boolean).join(" ").toLowerCase();
    }
  }
  const info = hosts.map(h => hostInfo(h, t));
  const online = info.filter(h => h.online);
  return {
    hosts: info, sessions, tasks: registered, ledger,
    // The reasons of each item by the ID that inbox.js gives its rows.
    inbox: new Map((data.inbox?.items || []).map(i => [
      i.sessionId ? sessionKey(i, i.sessionId) : i.taskKey ? "tasks:" + sessionKey(i, i.taskKey) : "ledger:" + sessionKey(i, i.recordId), i.reasons])),
    readings: new Map(hosts.map(h => [hostKey(h), hostReadings(currentLoad(h), t)])),
    summary: {
      hosts: hosts.length, online: online.length,
      slots: online.reduce((n, h) => n + (h.slots || 0), 0),
      attention: sessions.filter(s => s.attention).map(s => s.title),
      running: sessions.filter(s => !s.old && s.state === "running").length,
    },
  };
}

// Each row belongs to one segment. A running session that asks for input
// remains running here, but also matches the separate needs-input filter.
export function workState(row) {
  if (row.finished) return "finished";
  if (row.old) return "stale";
  if (row.state === "running" || row.state === "failed") return row.state;
  if (["needs_input", "blocked", "waiting", "waiting_input", "waiting_reset"].includes(row.state)) return "waiting";
  return "other";
}

export const segments = ["running", "waiting", "failed", "finished", "stale", "other"];

export function breakdown(rows, host) {
  const counts = Object.fromEntries(segments.map(k => [k, 0]));
  for (const row of rows) if (host === null || host === row.host) counts[workState(row)]++;
  return counts;
}

export function watchlist(model, pins) {
  return [model.sessions, model.tasks, model.ledger].flatMap(list => list.filter(row => pins.has(row.key)));
}

function matchesState(row, filter) {
  if (filter === "all") return true;
  if (filter === "attention") return row.attention;
  if (filter === "stuck") return row.stuck;
  if (filter === "late") return row.late;
  if (segments.includes(filter)) return workState(row) === filter;
  if (row.old) return false;
  // A session can ask for an answer while it is still running.
  return row.state === filter || (filter === "needs_input" && row.needsAnswer);
}

export function groups(rows, host, query, filter = "all", recent = false, pins = new Set()) {
  const terms = query.toLowerCase().split(/\s+/).filter(Boolean);
  const result = { urgent: [], current: [], past: [] };
  for (const row of rows) {
    if (host !== null && host !== row.host) continue;
    if (filter === "pinned" ? !pins.has(row.key) : !matchesState(row, filter)) continue;
    if (!terms.every(term => row.search.includes(term))) continue;
    if (row.attention) result.urgent.push(row);
    else if (row.finished && !terms.length && filter === "all" && !pins.has(row.key)) result.past.push(row);
    else result.current.push(row);
  }
  result.urgent.sort((a, b) => Number(a.state === "failed") - Number(b.state === "failed") || b.age - a.age);
  for (const group of Object.values(result)) {
    group.sort((a, b) => Number(pins.has(b.key)) - Number(pins.has(a.key)) ||
      (recent ? (Date.parse(b.changed) || 0) - (Date.parse(a.changed) || 0) : 0));
  }
  return result;
}

function percentage(p) {
  return p?.total > 0 ? Math.round(100 * (p.done || 0) / p.total) : null;
}

export function relatedWork(model, row) {
  if (!row.session) return [];
  return [model.sessions, model.tasks, model.ledger].flatMap(list =>
    list.filter(other => other.key !== row.key && other.host === row.host && other.session === row.session));
}

// Only daemon-generated, single-argument identifiers are suitable for a
// pasteable command. In particular a task key is arbitrary user text.
export function lookupCommand(row) {
  const id = row.record || row.session;
  if (!id || !/^[a-zA-Z0-9][a-zA-Z0-9._-]*$/.test(id)) return "";
  return (row.record ? "kaji-cli tasks show " : "kaji-cli control sessions ") + id;
}

export function pullRequestURL(value) {
  return /^https:\/\/github\.com\/[\w.-]+\/[\w.-]+\/pull\/\d+\/?$/.test(value) ? value : "";
}

// A watch baseline is local to this tab. Never retain titles, requests,
// identifiers from other rows or the free text that grows with the wait age.
function checkpoint(row) {
  return {
    state: row.state, old: !!row.old, percent: row.percent, phase: row.phase,
    late: !!(row.late || row.overdueTask), stuck: !!row.stuck, answer: !!row.needsAnswer,
    tests: row.tests?.failed, checks: row.prs?.at(-1)?.checks,
  };
}

export function watchChanges(saved, persist = () => {}) {
  const seen = new Map();
  try {
    for (const [key, value] of JSON.parse(saved || "[]")) {
      if (typeof key === "string" && value && typeof value === "object" &&
          Object.values(value).every(v => ["boolean", "number", "string"].includes(typeof v))) seen.set(key, value);
    }
  } catch { seen.clear(); }
  const save = () => persist(seen.size ? JSON.stringify([...seen]) : "");
  function mark(rows) {
    for (const row of rows) seen.set(row.key, checkpoint(row));
    save();
  }
  function compare(rows, pins, t) {
    let dirty = false;
    for (const key of seen.keys()) if (!pins.has(key)) dirty = seen.delete(key);
    const changes = new Map();
    for (const row of rows) {
      const before = seen.get(row.key);
      if (!before) { seen.set(row.key, checkpoint(row)); dirty = true; continue; }
      const now = checkpoint(row), parts = [];
      const delta = (key, format, prefix = "") => {
        if (before[key] === now[key]) return;
        const text = v => v == null ? "–" : format(v);
        parts.push(prefix + text(before[key]) + " → " + text(now[key]));
      };
      delta("old", v => v ? t.offline : t.online);
      if (!now.old && !before.old) {
        delta("state", v => label(t.work.states, v));
        delta("percent", v => v + "%");
        delta("phase", v => label(t.work.phases, v));
        delta("tests", String, t.panel.testFailures + " ");
        delta("checks", v => ({ passed: t.panel.passed, failed: t.work.states.failed, pending: t.work.states.waiting })[v] || v, "PR ");
        if (before.late !== now.late) parts.push(now.late ? t.panel.late : t.panel.noLongerLate);
        if (before.answer !== now.answer && before.state === now.state) parts.push(now.answer ? t.work.states.needs_input : t.panel.answered);
        if (!before.stuck && now.stuck) parts.push(t.panel.stuck);
      }
      if (parts.length) changes.set(row.key, parts.join(" · "));
    }
    if (dirty) save();
    return changes;
  }
  return { mark, compare };
}
