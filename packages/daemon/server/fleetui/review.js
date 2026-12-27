// The charts and middle columns belong to a single observation. Only the
// last column and the links to the host follow subsequent readings.
import { button, el, icon, keyed, put, say } from "./dom.js";
import { createChart } from "./charts.js";
import { hostLink } from "./scope.js";

const value = (key, n) => Number.isFinite(n) ? Math.round(n) + (key === "sessions" ? "" : "%") : "–";

export function reviewMetric(m, at, t) {
  const series = [...m.series];
  const start = at - 300000;
  if (series[0]?.at !== start) series.unshift({ at: start, value: null });
  if (series.at(-1)?.at !== at) series.push({ at, value: m.value });
  const high = Math.max(m.limit || 0, ...series.map(p => p.value || 0));
  return {
    ...m, series, known: m.value != null, text: value(m.key, m.value),
    label: m.key === "sessions" ? t.runningSessions : t[m.key],
    limit: m.limit ?? Infinity, limitText: value(m.key, m.limit),
    max: Math.max(m.key === "sessions" ? 1 : 100, high * 1.08),
  };
}

function createReading() {
  const label = el("b"), chart = createChart(), then = el("strong"), cap = el("span"), now = el("b");
  const row = el("div", "review-row metric", label, chart.el, then, cap, now);
  return {
    el: row,
    update(m, live, t) {
      row.dataset.metric = m.key;
      say(label, m.label);
      say(then, m.text);
      say(cap, m.limitText);
      say(now, live?.known ? live.text : "–");
      then.classList.toggle("breach", m.value !== null && m.value >= m.limit);
      chart.update(m, t, true);
    },
  };
}

export function createReview(open, describe) {
  let event, hosts, events, t, earlier, later;
  const name = el("h2"), title = el("span"), stamp = el("time"), kind = el("b"), reasons = el("span");
  const close = button("review-close", () => dialog.close(), icon("close").el);
  const head = el("div", "review-head", icon("pulse").el, title, close);
  const summary = el("div", "review-summary", name, stamp, el("p", "", kind, reasons));
  const warning = el("p", "sheet-warning");
  warning.hidden = true;
  const labels = el("div", "review-row review-labels", ...Array.from({ length: 5 }, () => el("span")));
  const readings = el("div"), parts = new Map(), empty = el("p", "review-empty");
  const previous = button("earlier", () => show(earlier), icon("arrow").el);
  const next = button("later", () => show(later), icon("arrow").el);
  const advice = el("p", "review-advice");
  const state = el("span"), links = el("div", "review-links");
  const work = el("a", "jump", el("span"), icon("arrow").el);
  const details = button("jump", () => {
    const host = hosts.get(event.host);
    dialog.close();
    if (host) open(host);
  }, el("span"), icon("arrow").el);
  links.append(details, work);
  const foot = el("div", "review-foot", previous, next, state, links);
  const panel = el("section", "review-panel", head, warning, summary, labels, readings, empty, advice, foot);
  const dialog = el("dialog", "review", panel);
  dialog.addEventListener("click", e => { if (e.target === dialog) dialog.close(); });
  dialog.addEventListener("close", () => { if (!dialog.open) event = null; });

  function draw() {
    const p = t.panel, h = hosts.get(event.host);
    const live = h && !["failed", "offline"].includes(h.state);
    say(title, p.review);
    say(name, event.name);
    put(dialog, "aria-label", p.review + " · " + event.name);
    put(close, "aria-label", p.close);
    stamp.dateTime = new Date(event.at).toISOString();
    say(stamp, new Date(event.at).toLocaleString(document.documentElement.lang, { dateStyle: "medium", timeStyle: "medium" }));
    summary.dataset.kind = event.kind;
    say(kind, p[event.kind]);
    say(reasons, describe(event.reasons, t));
    ["", p.prior, p.observed, p.thenLimit, p.current].forEach((text, i) => say(labels.children[i], text));
    labels.hidden = !event.metrics.length;
    empty.hidden = !labels.hidden;
    say(empty, t.noReading);
    keyed(readings, parts, event.metrics, createReading, (part, m) =>
      part.update(reviewMetric(m, event.at, t), live && h.metrics.find(v => v.key === m.key), t));
    say(state, h ? p.current + " · " + h.stateLabel : p.gone);
    const action = h?.attention && (h.action || (h.placement?.wrong && h.placement.action) || h.rollout?.action);
    advice.hidden = !action;
    say(advice, action ? [h.problem, h.placement?.recovery, action].filter(Boolean).join(" · ") : "");
    links.hidden = !h;
    work.hidden = !h?.serverId;
    if (h) work.href = hostLink("control", h.serverId);
    say(details.firstChild, p.inspectHost);
    say(work.firstChild, p.viewWork);
    earlier = events.find(e => e.host === event.host && e.key < event.key);
    later = events.findLast(e => e.host === event.host && e.key > event.key);
    for (const [item, label, target] of [[previous, p.earlier, earlier], [next, p.later, later]]) {
      item.disabled = !target;
      put(item, "title", label);
      put(item, "aria-label", label);
    }
  }

  function show(change) {
    if (!change) return;
    event = change;
    draw();
    if (!dialog.open) dialog.showModal();
  }

  return {
    dialog, show,
    warn(message) {
      say(warning, message);
      warning.hidden = !message;
    },
    update(log, current, texts, lookup) {
      events = log;
      hosts = current;
      t = texts;
      if (!dialog.open) return;
      if (!events.includes(event) && lookup(event.host) !== event) dialog.close();
      else draw();
    },
  };
}
