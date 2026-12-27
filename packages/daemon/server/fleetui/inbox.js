import { button, el, put, say } from "./dom.js";
import { stored } from "./storage.js";

const key = "kaji-control-snoozed";
const reasons = ["approval", "wait", "overdue", "failure", "checks", "due"];
const delay = 15 * 60000;

// One session can have a registered task and several ledger records. Keep
// one entry per host and session with every reason, including those reported
// only by a related record. Do not group unrelated rows without a session ID.
export function inboxRows(model, now, t) {
  const entries = new Map();
  for (const row of [...model.sessions, ...model.tasks, ...model.ledger]) {
    if (row.old || row.finished) continue;
    const id = row.session ? JSON.stringify([row.host, row.session]) : row.key;
    if (!entries.has(id)) entries.set(id, { row, causes: new Set(), terms: [], age: 0 });
    const entry = entries.get(id);
    entry.terms.push(row.search);
    entry.age = Math.max(entry.age, row.age || 0);
    const causes = entry.causes;
    if (row.requests?.includes("approval") || row.requests?.includes("permission")) causes.add("approval");
    else if (row.needsAnswer || row.wait || ["needs_input", "waiting_input"].includes(row.state)) causes.add("wait");
    if (row.state === "failed") causes.add("failure");
    if (row.tests?.failed > 0 || row.prs?.some(pr => pr.checks === "failed" && !["closed", "merged"].includes(pr.state))) causes.add("checks");
    if (row.late || row.overdueTask) causes.add("overdue");
    const due = Date.parse(row.eta) - now;
    if (Number.isFinite(due) && (!entry.eta || Date.parse(row.eta) < Date.parse(entry.eta))) entry.eta = row.eta;
    if (!row.late && due >= 0 && due <= 3600000) causes.add("due");
  }
  const rows = [];
  for (const [id, { row, causes, terms, age, eta }] of entries) {
    if (!causes.size) continue;
    if (causes.has("approval")) causes.delete("wait");
    if (causes.has("overdue")) causes.delete("due");
    const tags = reasons.filter(r => causes.has(r));
    const description = tags.map(r => t.history[r]).join(" · ");
    rows.push({ ...row, eta, inbox: { id, tags, description }, age, attention: true,
      search: [...terms, description].join(" ").toLowerCase() });
  }
  return rows;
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
      split = splitInbox(inboxRows(model, now, t), deferred, now);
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
