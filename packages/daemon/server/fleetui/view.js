// The design half of the page: builds the DOM once and updates it in place, so that focus, hover, scroll and open details survive each new reading. Everything a daemon reports goes in as text, never as markup.
import { hostLink } from "./scope.js";
import { createChart, minutesOf, svg } from "./charts.js";
import { el, say as text, icon, button, keyed } from "./dom.js";

// whole also gives the whole text as the title, for a text that may be cut.
function whole(e, s) {
  text(e, s);
  if (e.title !== s) e.title = s;
}

const ring = "M14.25 8a6.25 6.25 0 1 1-12.5 0 6.25 6.25 0 0 1 12.5 0Z";
const drawings = {
  active: ["M12.5 8a4.5 4.5 0 1 1-9 0 4.5 4.5 0 0 1 9 0Z"],
  draining: [ring, "M8 4.9v6M5.6 8.7 8 11.1l2.4-2.4"],
  updating: ["M13.6 8.6a5.7 5.7 0 1 1-1.5-4.6l1.6 1.6M13.9 2.4v3.3h-3.3"],
  standby: [ring, "M8 4.8V8l2.1 1.4"],
  failed: [ring, "m5.9 5.9 4.2 4.2M10.1 5.9l-4.2 4.2"],
  offline: [ring, "m3.7 3.7 8.6 8.6"],
  ready: [ring, "m5.3 8.2 1.9 1.9 3.6-4"],
  waiting: [ring, "M8 4.8V8l2.1 1.4"],
  trouble: ["M8 2.2 14.3 13.3H1.7Z", "M8 6.4v3.2M8 11.4v.1"],
};
const sameDrawing = { running: "updating", done: "ready" }; // the states of a rollout

// createIcon is a drawing next to words that say the same, so it is hidden from a screen reader.
function createIcon(name = "") {
  const a = svg("path"), b = svg("path"), root = svg("svg", { class: "icon", viewBox: "0 0 16 16", "aria-hidden": "true" }, a, b);
  let shown = null;
  const set = state => {
    if (shown === state) return;
    shown = state;
    const kind = sameDrawing[state] || (Object.hasOwn(drawings, state) ? state : "standby"), d = drawings[kind];
    a.setAttribute("d", d[0]); b.setAttribute("d", d[1] || "");
    root.setAttribute("class", `icon is-${kind}`);
  };
  if (name) set(name);
  return { el: root, set };
}

// createMeter is a bar that turns to the warning colour when it is full.
function createMeter() {
  const fill = el("div", "fill"), root = el("div", "meter", fill);
  root.setAttribute("role", "meter");
  root.setAttribute("aria-valuemin", "0");
  root.setAttribute("aria-valuemax", "100");
  return {
    el: root,
    set(share, label) {
      const percent = Math.round(Math.min(1, Math.max(0, share || 0)) * 100);
      fill.style.width = `${percent}%`;
      root.classList.toggle("over", share >= 1);
      root.setAttribute("aria-valuenow", percent);
      root.setAttribute("aria-label", label);
    },
  };
}

function createMetric() {
  const label = el("span", "label"), value = el("b"), limit = el("span", "of"), chart = createChart();
  const root = el("div", "metric", el("div", "reading", label, el("div", "value", value, limit)), chart.el);
  return {
    el: root,
    update(m, t) {
      root.classList.toggle("over", m.over);
      root.dataset.metric = m.key;
      text(label, m.label); text(value, m.text); text(limit, m.known ? t.limitLine(m.limitText) : "");
      chart.update(m, t);
    },
  };
}

function createFact() {
  const label = el("dt"), value = el("dd"), root = el("div", "", label, value);
  return { el: root, update(f) { text(label, f.label); text(value, f.value); root.classList.toggle("zero", f.value === "0"); } };
}

// createRollout tells of the last change of a computer's daemon to another version.
function createRollout() {
  const icon = createIcon(), title = el("span"), error = el("p", "error"), action = el("p", "action");
  const root = el("section", "rollout", el("p", "title", icon.el, title), error, action);
  return {
    el: root,
    update(r, t) {
      root.hidden = !r;
      if (!r) return;
      icon.set(r.state); text(title, r.title);
      error.hidden = !r.error; whole(error, r.error);
      action.hidden = !r.action; text(action, r.action);
    },
  };
}

// createPlacement is what a reader needs first: how much fits now, what limits it and what to do.
function createPlacement() {
  const title = el("b"), detail = el("p", "why"), action = el("p", "action"), meter = createMeter();
  const used = el("span"), load = el("div", "load", meter.el, used);
  const root = el("section", "placement", el("div", "says", title, detail, action), load);
  return {
    el: root,
    update(p, t) {
      root.hidden = !p;
      if (!p) return;
      root.className = `placement ${p.kind}${p.wrong ? " wrong" : ""}`;
      text(title, p.title); text(detail, p.detail); text(action, p.action);
      detail.hidden = !p.detail; action.hidden = !p.action; load.hidden = p.used === null;
      const label = p.used === null ? "" : t.limitsUsed + " " + Math.round(p.used * 100) + "%";
      text(used, label);
      meter.set(p.used, label);
    },
  };
}

// A host keeps the same plots in both layouts. Opening it gives those plots more
// space and reveals the limits, the reason for placement and the last rollout.
export function createCard(open) {
  const name = el("h2"), stateIcon = createIcon(), word = el("span");
  const state = el("p", "state", stateIcon.el, word), version = el("span"), up = el("span"), role = el("span");
  const meta = el("p", "meta", version, up);
  const identity = el("div", "identity", icon("monitor").el, el("div", "", name, state, role));
  const metrics = el("div", "metrics-grid"), range = el("p", "range"), charts = new Map();
  const placement = createPlacement(), facts = el("dl", "facts"), factParts = new Map(), rollout = createRollout();
  const problem = el("p", "problem"), action = el("p", "action"), error = el("p", "error");
  const toggle = button("disclose", () => setOpen(!open), icon("chevron").el);
  const work = el("a", "jump", el("span"), icon("arrow").el);
  const details = el("div", "details", meta, range, action, error, facts, rollout.el, work);
  const root = el("article", "card", identity, metrics, placement.el, problem, toggle, details);

  function setOpen(value) {
    open = value;
    root.classList.toggle("expanded", open);
    toggle.setAttribute("aria-expanded", String(open));
    details.hidden = !open;
  }
  setOpen(open);
  return {
    el: root, setOpen,
    update(h, t) {
      const down = h.state === "failed" || h.state === "offline";
      root.classList.toggle("down", down);
      whole(name, h.name);
      work.href = hostLink("control", h.serverId);
      text(work.firstChild, t.panel.viewWork);
      toggle.setAttribute("aria-label", t.details + " · " + h.name);
      stateIcon.set(h.icon);
      text(word, h.stateLabel);
      text(role, h.control ? t.controls : h.self ? t.self : "");
      text(version, h.version);
      text(up, h.uptime && t.up(h.uptime));
      text(problem, h.problem);
      text(action, h.action);
      text(error, h.error);
      problem.hidden = !h.problem;
      metrics.hidden = down || !h.metrics.length;
      keyed(metrics, charts, down ? [] : h.metrics, createMetric, (part, m) => part.update(m, t));
      const n = minutesOf(h.metrics[0]?.series || []);
      text(range, n && !down ? t.lastMinutes(n) : "");
      placement.update(down ? null : h.placement, t);
      facts.hidden = down || !h.facts.length;
      keyed(facts, factParts, h.facts, createFact, (part, f) => part.update(f));
      rollout.update(down ? null : h.rollout, t);
    },
  };
}

// Totals double as shortcuts. They always describe the entire fleet.
export function createOverview(control, select) {
  const keys = control ? ["attention", "running", "stuck", "late"] : ["online", "running", "slots", "attention"];
  const items = keys.map(key => {
    const label = el("span"), value = el("b"), secondary = el("small");
    const glyph = { attention: "alert", online: "server", running: "pulse", slots: "slots", stuck: "clock", late: "tasks" }[key];
    const item = button("stat " + key, () => select(key), el("span", "stat-title", icon(glyph).el, label), el("span", "amount", value, secondary));
    return { key, item, label, value, secondary };
  });
  const label = el("span"), next = el("strong"), room = el("span"), why = el("p");
  const route = el("details", "route", el("summary", "", icon("next").el, label, next, room, icon("chevron").el), why);
  const root = el("section", "overview", el("div", "stats", ...items.map(s => s.item)));
  return {
    el: root, route,
    update(s, t, active) {
      const labels = { online: t.hostsOnline, running: t.runningSessions, slots: t.freeNow,
        attention: control ? t.panel.attention : t.attentionLabel, stuck: t.panel.stuck, late: t.panel.late };
      for (const { key, item, label, value, secondary } of items) {
        const n = key === "attention" ? s.attention.length : s[key];
        text(label, labels[key]);
        text(value, String(n));
        text(secondary, key === "online" ? "/ " + s.hosts : key === "running" && s.queued ? t.queuedCount(s.queued) : "");
        item.classList.toggle("some", n > 0);
        item.setAttribute("aria-pressed", String(active === key));
      }
      route.hidden = control || !s.hosts;
      if (control) return;
      text(label, t.nextTask);
      text(next, s.next || (s.slots > 0 ? t.unassigned : t.nowhere));
      text(room, s.nextRoom);
      text(why, s.why);
      route.classList.toggle("fixed", !s.why);
      route.querySelector("summary").tabIndex = s.why ? 0 : -1;
    },
  };
}
