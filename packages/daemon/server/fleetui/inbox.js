import { button, el, put, say } from "./dom.js";
import { stored } from "./storage.js";

const key = "kaji-control-snoozed";
const reasons = ["approval", "wait", "overdue", "failure", "checks", "due"];
const delay = 15 * 60000;

// The daemon decides what is in the inbox and why, so that the digest counts
// the same. Here each of its items gets the first live row that belongs to it,
// and the search terms of all of them.
export function inboxRows(model, t) {
  const entries = new Map();
  for (const row of [...model.sessions, ...model.tasks, ...model.ledger]) {
    if (row.old || row.finished) continue;
    const id = row.session ? JSON.stringify([row.host, row.session]) : row.key;
    const reasons = model.inbox.get(id);
    if (!reasons) continue;
    if (!entries.has(id)) entries.set(id, { row, tags: reasons, terms: [], age: 0 });
    const entry = entries.get(id);
    entry.terms.push(row.search);
    entry.age = Math.max(entry.age, row.age || 0);
    if (Number.isFinite(Date.parse(row.eta)) && (!entry.eta || Date.parse(row.eta) < Date.parse(entry.eta))) entry.eta = row.eta;
  }
  return [...entries].map(([id, { row, tags, terms, age, eta }]) => {
    const description = tags.map(r => t.history[r]).join(" · ");
    return { ...row, eta, inbox: { id, tags, description }, age, attention: true,
      search: [...terms, description].join(" ").toLowerCase() };
  });
}

export function splitInbox(rows, deferred, now) {
  const active = [], later = [], pending = new Set();
  for (const row of rows) {
    const { id, tags } = row.inbox;
    const saved = deferred.get(id);
    // A new problem on a deferred session deserves immediate attention.
    if (saved?.until > now && saved.until <= now + delay && saved.reason === tags.join()) {
      pending.add(id);
      later.push({ ...row, until: saved.until });
    } else active.push(row);
  }
  for (const id of deferred.keys()) if (!pending.has(id)) deferred.delete(id);
  return { active, later };
}

export function createInbox(redraw) {
  let deferred = new Map(), filter = "all", t, split;
  try {
    deferred = new Map(JSON.parse(stored.get("sessionStorage", key)));
  } catch { /* malformed preferences */ }
  const save = () => stored.set("sessionStorage", key, deferred.size ? JSON.stringify([...deferred]) : "");
  const bar = el("div", "inbox-bar");
  const chips = ["all", ...reasons, "deferred"].map(k => {
    const name = el("span"), count = el("b");
    const item = button("", () => { filter = filter === k ? "all" : k; redraw(); }, name, count);
    item.dataset.cause = k;
    bar.append(item);
    return { k, name, count, item };
  });

  return {
    bar,
    reset() { filter = "all"; },
    clear() { deferred.clear(); save(); },
    update(model, texts) {
      const now = Date.now();
      t = texts;
      const size = deferred.size;
      split = splitInbox(inboxRows(model, t), deferred, now);
      if (deferred.size !== size) save();
      return split.active;
    },
    select(host, query, enabled) {
      bar.hidden = !enabled;
      const terms = query.toLowerCase().split(/\s+/).filter(Boolean);
      const match = r => (host === null || host === r.host) && terms.every(w => r.search.includes(w));
      const rows = split.active.filter(match), later = split.later.filter(match);
      const groups = { all: rows, deferred: later };
      for (const reason of reasons) groups[reason] = rows.filter(r => r.inbox.tags.includes(reason));
      if (!groups[filter].length) filter = "all";
      for (const { k, name, count, item } of chips) {
        say(name, t.history[k]);
        say(count, String(groups[k].length));
        item.hidden = !groups[k].length && k !== "all";
        put(item, "aria-pressed", String(k === filter));
      }
      return groups[filter];
    },
    toggle(row) {
      const { id, tags } = row.inbox;
      if (row.until) deferred.delete(id);
      else deferred.set(id, { until: Date.now() + delay, reason: tags.join() });
      save();
      redraw();
    },
  };
}
