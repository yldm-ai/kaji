import { el, button, icon, keyed, put, say } from "./dom.js";
import { createReview } from "./review.js";

const down = h => h.state === "failed" || h.state === "offline";
const id = h => h.serverId || h.key;

function problems(h) {
  if (down(h)) return [h.state];
  const reasons = [];
  if (h.placement?.wrong) reasons.push(h.placement.reason);
  if (h.rollout?.state === "failed") reasons.push("updateFailed");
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
  function observe(hosts, at) {
    if (last === at) return events;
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
    if (["failed", "offline", "updateFailed"].includes(key)) return t[key];
    if (Object.hasOwn(t.trouble, key)) return t.trouble[key];
    return Object.hasOwn(t.reasons, key) ? t.reasons[key] : t.blocked;
  }).join(" · ");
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
export function createAlerts(open) {
  const review = createReview(open, describe);
  const record = alertHistory(), parts = new Map(), logParts = new Map();
  const label = el("span"), count = el("b"), toggleLabel = el("span");
  const list = el("div", "alerts-list"), log = el("div", "alert-log"), note = el("span");
  const limits = el("div", "nearest-list"), limitParts = new Map(), caption = el("h3");
  const clear = el("div", "alerts-clear", el("div", "all-clear", icon("done").el, note), caption, limits);
  const history = button("events-toggle", () => { past = !past; draw(); }, icon("clock").el, toggleLabel);
  const head = el("h2", "", icon("bell").el, label, count, history);
  const root = el("section", "alerts", head, list, clear, log);
  let past = false, t, active, events, hosts, clock;
  function create() {
    let current;
    const stamp = el("span");
    const inspect = button("review-action", () => review.show(record.active(id(current))), icon("pulse").el, stamp);
    const name = el("b"), state = el("span"), value = el("span"), limit = el("small");
    const item = button("incident", () => open(current), el("i"), el("span", "", name, state),
      el("strong", "", value, limit));
    return {
      el: el("div", "incident-row", item, inspect),
      update(h) {
        current = h;
        const event = record.active(id(h));
        inspect.hidden = !event;
        if (event) {
          const time = clock.format(event.at);
          say(stamp, time);
          put(inspect, "title", [t.panel.review, h.name, time].join(" · "));
          put(inspect, "aria-label", inspect.title);
        }
        const metric = h.metrics.find(m => m.key === h.placement?.reason);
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
    root.classList.toggle("healthy", !active.length);
    root.classList.toggle("has-log", !!events.length);
    keyed(list, parts, active, create, (part, h) => part.update(h));
    if (past) keyed(log, logParts, events, createEvent, (part, e) => part.update(e));
  }
  return {
    el: root, dialog: review.dialog, warn: review.warn,
    update(fleet, texts) {
      t = texts;
      clock = new Intl.DateTimeFormat(document.documentElement.lang, { timeStyle: "medium", hourCycle: "h23" });
      hosts = new Map(fleet.hosts.map(h => [id(h), h]));
      active = fleet.hosts.filter(h => h.attention).sort((a, b) => Number(down(b)) - Number(down(a)));
      events = record(fleet.hosts, fleet.collectedAt);
      review.update(events, hosts, t, record.active);
      if (!events.length) past = false;
      draw();
    },
  };
}
