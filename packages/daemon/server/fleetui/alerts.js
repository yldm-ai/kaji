import { duration } from "./model.js";
import { timeline } from "./timeline.js";
import { stored } from "./storage.js";
import { el, button, icon, keyed, put, say } from "./dom.js";
import { createReview } from "./review.js";

const down = h => h.state === "failed" || h.state === "offline";
const id = h => h.serverId || h.key;

function problems(h) {
  if (down(h)) return [h.state];
  const reasons = [];
  if (h.placement?.wrong) reasons.push(h.placement.reason);
  if (h.rollout?.state === "failed") reasons.push("updateFailed");
  for (const warning of h.warnings || []) reasons.push("watch/" + warning.key + "/" + warning.limit);
  return reasons;
}

// Keep only the measurements visible at the change. Live series roll over
// and the last sample can disappear on the very next poll.
function snapshot(h, at) {
  return (h.metrics || []).map(m => ({
    key: m.key, value: down(h) || !m.known ? null : m.value,
    limit: m.limitText && m.limitText !== "–" ? m.limit : null,
    series: (m.series || []).filter(p => p.at >= at - 300000 && p.at <= at && !(down(h) && p.at === at))
      .slice(-32).map(({ at, value }) => ({ at, value })),
  }));
}

// Record transitions observed in this page only. Do not infer that a host
// recovered from its disappearance, or from gaps in the polling history.
export function alertHistory() {
  let previous = new Map(), events = [], sequence = 0, last = null;
  function observe(hosts, at, rulesChanged = false) {
    if (!rulesChanged && last === at) return events;
    if (last !== null && at < last) {
      previous.clear();
      events = [];
    }
    last = at;
    const current = new Map(), changes = [];
    for (const h of hosts) {
      const host = id(h), before = previous.get(host), now = problems(h);
      if (!before && !now.length) continue;
      if (before && before.reasons.join() === now.join()) {
        current.set(host, before);
        continue;
      }
      const kind = !before ? "detected" : now.length ? "changed" : "cleared";
      const event = { key: ++sequence, host, name: h.name, at, kind,
        reasons: now.length ? now : before.reasons, metrics: snapshot(h, at) };
      if (now.length) current.set(host, event);
      changes.push(event);
    }
    previous = current;
    events = [...changes, ...events].slice(0, 50);
    return events;
  }
  observe.active = host => previous.get(host);
  return observe;
}

function describe(reasons, t) {
  return reasons.map(key => {
    if (key.startsWith("watch/")) {
      const [, metric, limit] = key.split("/");
      return t.warning + " · " + t[metric] + " ≥ " + limit + "%";
    }
    if (["failed", "offline", "updateFailed"].includes(key)) return t[key];
    if (Object.hasOwn(t.trouble, key)) return t.trouble[key];
    return Object.hasOwn(t.reasons, key) ? t.reasons[key] : t.blocked;
  }).join(" · ");
}

function nextStep(h) {
  return h.action || (h.placement?.wrong && h.placement.action) || h.rollout?.action;
}

// Only include visible status data, never a link, raw error or credential.
export function alertSummary(active, at, t) {
  const lines = active.map(h => {
    const readings = down(h) ? [] : h.metrics.filter(m => m.known && m.value !== null)
      .map(m => m.label + " " + m.text + (m.limitText === "–" ? "" : " / " + m.limitText));
    return [[h.name, describe(problems(h), t)].join(" · "), readings.join(" · "),
      h.placement?.recovery, nextStep(h)].filter(Boolean).join("\n");
  });
  return [t.panel.alerts + " · " + new Date(at).toISOString(), ...lines].join("\n\n");
}

// The busiest CPU need not be the one nearest its configured limit.
export function closestLimits(hosts) {
  const highest = new Map();
  for (const host of hosts) {
    if (down(host)) continue;
    for (const m of host.metrics) {
      if (!m.known || m.limitText === "–" || !(m.limit > 0) || !Number.isFinite(m.value)) continue;
      const share = m.value / m.limit;
      if (!highest.has(m.key) || highest.get(m.key).share < share) highest.set(m.key, { key: m.key, host, metric: m, share });
    }
  }
  return [...highest.values()];
}

function createLimit(open) {
  let current;
  const name = el("b"), reading = el("span"), fill = el("i");
  const item = button("nearest", () => open(current), name, reading, el("span", "bar", fill));
  return {
    el: item,
    update({ host, metric, share }) {
      current = host;
      item.dataset.metric = metric.key;
      say(name, metric.label + " · " + host.name);
      put(item, "title", name.textContent);
      say(reading, metric.text + " / " + metric.limitText);
      fill.style.width = Math.min(100, Math.max(0, share * 100)) + "%";
    },
  };
}

// Active alerts always cover the whole fleet, including filtered-out hosts.
export function alertKey(h, at) {
  const span = h.placementHistory?.at(-1);
  const observed = span?.reason && Math.abs(at / 1000 - span.end) <= 30 ? span.start : null;
  return JSON.stringify([id(h), problems(h), observed]);
}

// The oldest visible high sample advances as the chart rolls. An overlap
// with the last acknowledged reading keeps the mark across that shift.
export function keepSeen(active, at, seen) {
  const kept = new Map();
  for (const h of active) {
    const key = alertKey(h, at), last = seen.get(key);
    if (Number.isFinite(last) && last <= at && !h.warnings?.some(w => w.since > last)) kept.set(key, at);
  }
  return kept;
}

const marks = "kaji-seen-alerts";
function restored() {
  try {
    const saved = JSON.parse(stored.get("sessionStorage", marks));
    return new Map(Array.isArray(saved) ? saved : []);
  } catch { return new Map(); }
}

export function createAlerts(open, watch, showHistory) {
  let seen = restored(), onlyNew = false, previousRules;
  const saveSeen = () => stored.set("sessionStorage", marks, seen.size ? JSON.stringify([...seen]) : "");
  const review = createReview(open, describe);
  const record = alertHistory(), parts = new Map(), logParts = new Map();
  const label = el("span"), count = el("b"), toggleLabel = el("span");
  const list = el("div", "alerts-list"), log = el("div", "alert-log"), note = el("span");
  const limits = el("div", "nearest-list"), limitParts = new Map(), caption = el("h3");
  const clear = el("div", "alerts-clear", el("div", "all-clear", icon("done").el, note), caption, limits);
  const history = button("events-toggle", () => { past = !past; draw(); }, icon("clock").el, toggleLabel);
  const head = el("h2", "", icon("bell").el, label, count, history);
  const recovery = el("strong"), action = el("p"), load = el("span");
  const diagnosis = el("div", "diagnosis", recovery, load, action);
  const impact = el("div", "impact", ...Array.from({ length: 3 }, () => el("div", "", el("span"), el("b"))));
  const manual = el("textarea", "summary-text");
  manual.readOnly = manual.hidden = true;
  let at, timer, visible;
  const copy = button("jump", async () => {
    const summary = alertSummary(visible, at, t);
    clearTimeout(timer);
    try {
      await navigator.clipboard.writeText(summary);
      say(copy.lastChild, t.panel.copied);
    } catch {
      // Plain HTTP over a LAN has no clipboard API. Keep the selected
      // snapshot stable while new samples arrive.
      manual.value = summary;
      manual.hidden = false;
      manual.focus();
      manual.select();
      say(copy.lastChild, t.panel.manual);
    }
    timer = setTimeout(() => say(copy.lastChild, t.copyAlerts), 2200);
  }, icon("copy").el, el("span"));
  manual.addEventListener("blur", () => { manual.hidden = true; manual.value = ""; });
  const tools = el("div", "alert-tools", copy, manual);
  const unread = button("unread-toggle", () => { onlyNew = !onlyNew; draw(); });
  const root = el("section", "alerts", head, watch.el, unread, list, diagnosis, impact, tools, clear, log);
  let past = false, t, active, events, hosts, clock;
  function create() {
    let current;
    const stamp = el("span"), period = button("past-host", () => showHistory(current), icon("clock").el);
    const mark = button("mark-alert", () => {
      const key = alertKey(current, at);
      if (seen.has(key)) seen.delete(key); else seen.set(key, at);
      saveSeen();
      draw();
    }, icon("done").el, el("span"));
    const actions = el("div", "alert-actions", period, mark);
    const inspect = button("review-action", () => review.show(record.active(id(current))), icon("pulse").el, stamp);
    const name = el("b"), state = el("span"), value = el("span"), limit = el("small");
    const item = button("incident", () => open(current), el("i"), el("span", "", name, state),
      el("strong", "", value, limit));
    return {
      el: el("div", "incident-row", item, inspect, actions),
      update(h) {
        current = h;
        const read = seen.has(alertKey(h, at));
        item.parentNode.classList.toggle("seen", read);
        put(mark, "aria-pressed", String(read));
        put(mark, "aria-label", t.markAlert + " · " + h.name);
        put(mark, "title", read ? t.seenAlert : t.markAlert);
        say(mark.lastChild, read ? t.seenAlert : t.markAlert);
        period.hidden = !h.placementHistory.length;
        put(period, "data-label", t.showHistory);
        put(period, "title", t.showHistory + " · " + h.name);
        put(period, "aria-label", period.title);
        const event = record.active(id(h));
        inspect.hidden = !event;
        if (event) {
          const time = clock.format(event.at);
          say(stamp, time);
          put(inspect, "title", [t.panel.review, h.name, time].join(" · "));
          put(inspect, "aria-label", inspect.title);
        }
        const metric = h.metrics.find(m => m.key === h.placement?.reason) || h.metrics.find(m => m.key === h.warnings?.[0]?.key);
        item.classList.toggle("critical", down(h) || h.rollout?.state === "failed");
        say(name, h.name);
        say(state, describe(problems(h), t));
        say(value, metric?.text || "");
        say(limit, metric?.limitText && metric.limitText !== "–" ? t.limitLine(metric.limitText) : "");
        put(item, "title", [h.name, h.problem || h.placement?.detail || h.stateLabel].join(" · "));
      },
    };
  }
  function createEvent() {
    let event;
    const time = el("time"), name = el("b"), description = el("span");
    const item = button("event", () => review.show(event), time, el("span", "", name, description), icon("arrow").el);
    return {
      el: item,
      update(e) {
        event = e;
        put(item, "title", t.panel.review);
        item.dataset.kind = e.kind;
        time.dateTime = new Date(e.at).toISOString();
        put(time, "title", new Date(e.at).toLocaleString(document.documentElement.lang));
        say(time, clock.format(e.at));
        say(name, e.name);
        say(description, t.panel[e.kind] + " · " + describe(e.reasons, t));
      },
    };
  }
  function draw() {
    const pending = active.filter(h => !seen.has(alertKey(h, at)));
    if (!pending.length || pending.length === active.length) onlyNew = false;
    visible = onlyNew ? pending : active;
    document.title = (pending.length ? "(" + pending.length + ") " : "") + t.title + " · Kaji";
    unread.hidden = past || !pending.length || pending.length === active.length;
    say(unread, onlyNew ? t.allAlerts : t.unread + " · " + pending.length);
    put(unread, "aria-pressed", String(onlyNew));
    say(label, past ? t.panel.events : t.panel.alerts);
    say(count, String(past ? events.length : active.length));
    say(toggleLabel, past ? t.panel.alerts + " " + active.length : t.panel.events);
    history.hidden = !events.length;
    put(history, "aria-pressed", String(past));
    say(note, t.panel.noAlerts);
    clear.hidden = past || !!active.length;
    if (!clear.hidden) {
      const rows = closestLimits(hosts.values());
      caption.hidden = !rows.length;
      say(caption, t.panel.nearest);
      keyed(limits, limitParts, rows, () => createLimit(open), (part, row) => part.update(row));
    }
    list.hidden = past || !active.length;
    log.hidden = !past;
    tools.hidden = list.hidden;
    if (tools.hidden) { manual.hidden = true; manual.value = ""; }
    if (document.activeElement !== copy && manual.hidden) say(copy.lastChild, t.copyAlerts);
    put(manual, "aria-label", t.panel.alerts);
    const h = !past && visible.length === 1 && visible[0];
    const next = h && (nextStep(h) || (h.warnings?.length && t.check[h.warnings[0].key]));
    diagnosis.hidden = !next;
    if (next) {
      say(recovery, h.placement?.recovery || h.problem || (h.placement?.wrong ? h.placement.detail : ""));
      say(load, down(h) ? "" : h.facts.filter(f => ["load1", "cores", "queued"].includes(f.key))
        .map(f => f.label + " " + f.value).join(" · "));
      say(action, next);
    }
    impact.hidden = !h || !h.placementHistory.length;
    if (!impact.hidden) {
      const report = timeline([h], at, 24), row = report.rows[0];
      impact.hidden = row.observed === 0;
      const totals = [[t.history.incidents, report.incidents.length], [t.history.affected, duration(row.seconds, t)], [t.history.observed, duration(row.observed, t)]];
      totals.forEach(([label, value], i) => {
        say(impact.children[i].firstChild, label);
        say(impact.children[i].lastChild, String(value));
      });
    }
    root.classList.toggle("healthy", !active.length);
    root.classList.toggle("has-log", !!events.length);
    keyed(list, parts, visible, create, (part, h) => part.update(h));
    if (past) keyed(log, logParts, events, createEvent, (part, e) => part.update(e));
  }
  return {
    el: root, dialog: review.dialog, warn: review.warn,
    dispose() { seen.clear(); saveSeen(); review.dialog.close(); },
    update(fleet, texts) {
      t = texts;
      at = fleet.collectedAt;
      clock = new Intl.DateTimeFormat(document.documentElement.lang, { timeStyle: "medium", hourCycle: "h23" });
      hosts = new Map(fleet.hosts.map(h => [id(h), h]));
      active = fleet.hosts.filter(h => h.attention).sort((a, b) => Number(down(b)) - Number(down(a)));
      const rules = JSON.stringify(watch.rules);
      events = record(fleet.hosts, fleet.collectedAt, rules !== previousRules);
      previousRules = rules;
      const kept = keepSeen(active, at, seen);
      const changed = seen.size !== kept.size || [...kept.keys()].some(key => seen.get(key) !== at);
      seen = kept;
      if (changed) saveSeen();
      review.update(events, hosts, t, record.active);
      if (!events.length) past = false;
      draw();
    },
  };
}
