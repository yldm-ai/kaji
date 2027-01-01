import { createInbox } from "./inbox.js";
import { breakdown, controlModel, groups, segments, watchChanges, watchlist } from "./control-model.js";
import { createSearch, createNotice, picker } from "./controls.js";
import { el, icon, button, say, put, keyed } from "./dom.js";
import { stored } from "./storage.js";
import { createInspector, progressBar, hostSummary } from "./inspect.js";
import { createScope, hostLink } from "./scope.js";
import { createOverview } from "./view.js";

function createDistribution(onSelect) {
  const title = el("span"), bar = el("div", "segments"), labels = el("div", "segment-labels");
  const parts = segments.map(key => {
    const part = el("i"), label = el("span"), count = el("b");
    const pick = button("segment", () => onSelect(key), el("i"), label, count);
    part.dataset.state = pick.dataset.state = key;
    bar.append(part);
    labels.append(pick);
    return { part, label, count, pick, key };
  });
  const root = el("div", "distribution", el("div", "distribution-title", title, bar), labels);
  return {
    el: root,
    update(rows, host, texts, active, t) {
      const counts = breakdown(rows, host);
      say(title, t.panel.distribution);
      root.hidden = !Object.values(counts).some(Boolean);
      for (const { part, label, count, pick, key } of parts) {
        const n = counts[key];
        part.hidden = pick.hidden = !n;
        part.style.flexGrow = String(n);
        say(label, texts[key]);
        say(count, String(n));
        put(pick, "aria-pressed", String(active === key));
      }
    },
  };
}

function createRow(select, togglePin) {
  let current;
  const title = el("b"), info = el("span", "work-info"), alert = el("strong"), state = el("span", "badge");
  const tags = el("span", "inbox-tags");
  const mark = icon("chat"), change = el("span", "work-change"), progress = el("span", "row-progress");
  const action = button("work-action", () => select(current), mark.el,
    el("span", "work-copy", title, info, tags, alert, change, progress), state);
  const pin = button("row-pin", () => togglePin(current.key), icon("pin").el);
  const root = el("li", "work-row", action, pin);
  return {
    el: root,
    update(row, selected, pins, t, mixed, changes) {
      current = row;
      const tone = row.old ? "old" : row.state;
      put(root, "data-tone", tone);
      root.classList.toggle("escalated", !row.old && (row.stuck || row.late || row.overdueTask));
      put(action, "aria-pressed", String(row.key === selected));
      const pinned = pins.has(row.key);
      put(pin, "aria-pressed", String(pinned));
      put(pin, "title", pinned ? t.panel.unpin : t.panel.pin);
      put(pin, "aria-label", pin.title + " · " + row.title);
      say(change, changes.get(row.key) || "");
      change.hidden = !change.textContent;
      mark.show(({ failed: "failed", running: "pulse", needs_input: "chat", blocked: "chat", done: "done", archived: "ledger", closed: "done" })[tone] || "clock");
      say(title, row.title);
      const kind = row.kind === "sessions" ? t.sessions : t.work[row.kind];
      say(info, mixed ? [kind, row.info].filter(Boolean).join(" · ") : row.info);
      tags.hidden = !row.inbox;
      if (row.inbox) {
        tags.replaceChildren(...row.inbox.tags.map(tag => {
          const badge = el("span", "", t.history[tag]);
          badge.dataset.cause = tag;
          return badge;
        }));
      }
      say(alert, row.inbox ? row.stuck && row.wait || "" : row.alert || "");
      say(state, row.label);
      progress.hidden = row.percent == null || row.finished;
      if (!progress.hidden) progress.replaceChildren(progressBar(row.percent, t.panel.progress));
    },
  };
}

function createGroup(select, togglePin) {
  const rows = new Map(), list = el("ul");
  return {
    el: list,
    update(items, selected, pins, t, mixed, changes) {
      list.hidden = !items.length;
      keyed(list, rows, items, () => createRow(select, togglePin), (part, row) => part.update(row, selected, pins, t, mixed, changes));
    },
  };
}

export function createControl() {
  let model, t, tab = "sessions", query = "", filter = "all", sort = "priority", selected = null;
  const pins = new Set(), folds = new Set();
  const pinKey = "kaji-control-pins";
  try {
    const saved = JSON.parse(stored.get("sessionStorage", pinKey));
    if (Array.isArray(saved)) for (const key of saved) if (typeof key === "string") pins.add(key);
  } catch { /* ignore malformed tab preferences */ }
  const scope = createScope(() => { selected = null; draw(); });
  const inbox = createInbox(draw);
  const checkpoints = "kaji-control-seen";
  const tracking = watchChanges(stored.get("sessionStorage", checkpoints), value => stored.set("sessionStorage", checkpoints, value));
  let onlyChanges = false, changedRows = [];
  function togglePin(key) {
    if (pins.has(key)) pins.delete(key); else pins.add(key);
    stored.set("sessionStorage", pinKey, JSON.stringify([...pins]));
    draw();
  }
  const inspector = createInspector(navigate, togglePin, inbox.toggle);
  const overview = createOverview(true, shortcut), off = el("h2"), enable = el("p");
  const command = el("code", "", "kaji daemon config set control_center.enabled true");
  const notice = el("section", "unavailable", icon("panels").el, off, enable, command);
  // The count on each tab should match the list that opening it reveals.
  function filterFor(key) {
    if (tab === key) return filter;
    return key === "inbox" || key === "watch" || ["late", "stuck", "attention"].includes(filter) ? "all" : filter;
  }
  const tabs = ["inbox", "sessions", "tasks", "ledger", "watch"].map(key => {
    const label = el("span"), count = el("span", "ui-count");
    const item = button("ui-chip", () => {
      if (tab !== key) {
        selected = null;
        filter = filterFor(key);
        onlyChanges = false;
        inbox.reset();
        tab = key;
      }
      draw();
    }, key === "inbox" ? icon("bell").el : key === "watch" && icon("pin").el, label, count);
    if (key === "watch" || key === "inbox") item.classList.add(key);
    return { key, label, count, item };
  });
  const search = createSearch(value => { query = value; draw(); });
  const states = picker("filter", ["all", "attention", "needs_input", "blocked", ...segments, "stuck", "late", "pinned"], value => {
    if (tab !== "watch" && ["attention", "late", "stuck"].includes(value)) tab = value === "late" ? "tasks" : "sessions";
    filter = value;
    draw();
  });
  const order = picker("sort", ["priority", "sortRecent"], value => { sort = value; draw(); });
  const nav = el("div", "ui-chips", ...tabs.map(tab => tab.item));
  const toolbar = el("div", "ui-toolbar", nav, search.el, states.el, order.el);
  const urgent = createGroup(open, togglePin), current = createGroup(open, togglePin), past = createGroup(open, togglePin);
  const priority = el("h2", "priority"), others = el("h2"), finished = el("summary");
  const history = el("details", "history", finished, past.el);
  history.addEventListener("toggle", () => {
    if (history.open) folds.add(tab); else folds.delete(tab);
    draw();
  });
  const empty = createNotice("ui-empty", () => { scope.clear(); reset(); draw(); search.focus(); });
  const updated = button("changed-only", () => { onlyChanges = !onlyChanges; draw(); }, icon("pulse").el, el("span"));
  const seen = button("mark-seen", () => { tracking.mark(changedRows); onlyChanges = false; draw(); }, icon("done").el, el("span"));
  const changesBar = el("div", "changes-bar", updated, seen);
  const list = el("section", "work-list", inbox.bar, changesBar, priority, urgent.el, others, current.el, history, empty.el);
  const distribution = createDistribution(key => {
    const active = tab === "sessions" && filter === key;
    reset();
    tab = "sessions";
    if (!active) filter = key;
    draw();
  });
  const capacity = el("span"), resources = el("div", "resources");
  const hosts = el("details", "host-health", el("summary", "", icon("server").el, capacity, icon("chevron").el), resources);
  const overviewRow = el("div", "work-summary", distribution.el, hosts);
  let hostStamp = "";
  const board = el("div", "work-board", list, inspector.dock);
  const name = el("h2"), state = el("span"), idleText = el("p"), info = el("p"), advice = el("p");
  const readings = el("dl", "idle-readings");
  const health = el("a", "jump", el("span"), icon("arrow").el);
  const idle = el("section", "idle-host", el("div", "host-title", name, state), idleText,
    readings, info, advice, health);
  const root = el("div", "dashboard control", notice, overview.el, overviewRow, toolbar, board, idle, inspector.dialog);
  function showIdle(h) {
    say(name, h.name);
    say(state, h.online ? t.online : t.offline);
    say(idleText, h.online ? t.noWork : "");
    const values = model.readings.get(h.key);
    readings.hidden = !values.length;
    readings.replaceChildren(...values.map(r => el("div", r.over ? "over" : "",
      el("dt", "", r.label), el("dd", "", el("b", "", r.value), r.limit))));
    say(info, h.recovery ? t.full + " · " + h.recovery : [h.warning, h.capacity].filter(Boolean).join(" · "));
    say(advice, h.action || h.error || "");
    health.href = hostLink("status", h.key);
    say(health.firstChild, t.viewHealth);
  }

  function reset() {
    inbox.reset();
    onlyChanges = false;
    selected = null;
    query = "";
    filter = "all";
    search.clear();
  }
  function shortcut(key) {
    if (key === "attention") {
      reset();
      scope.clear();
      tab = tab === "inbox" ? "sessions" : "inbox";
      draw();
      return;
    }
    const active = tab === (key === "late" ? "tasks" : "sessions") && filter === key;
    scope.clear();
    reset();
    tab = key === "late" ? "tasks" : "sessions";
    if (!active) filter = key;
    draw();
  }
  function open(row) {
    selected = row.key;
    inspector.dock.scrollTop = inspector.dialog.scrollTop = 0;
    draw();
    inspector.show();
  }
  function navigate(row) {
    reset();
    tab = row.kind;
    if (row.finished) folds.add(tab);
    open(row);
    if (!inspector.dialog.open) list.querySelector('[aria-pressed="true"]')?.scrollIntoView({ block: "nearest" });
  }
  function draw() {
    const w = t.work, p = t.panel;
    const host = scope.update(model.hosts, t);
    const pending = inbox.update(model, t);
    const inInbox = tab === "inbox";
    const queue = inbox.select(host, query, inInbox);
    states.el.hidden = inInbox;
    const active = inInbox && !query && host === null ? "attention" : !query && host === null && (tab === "sessions" || filter === "late") ? filter : "";
    overview.update({ ...model.summary, attention: pending, stuck: model.sessions.filter(s => s.stuck).length, late: model.tasks.filter(k => k.late).length }, t, active);
    const scoped = model.hosts.filter(h => host === null || h.key === host);
    // Search misses, a missing linked host and unavailable data need their
    // own recovery controls. Only collapse a genuinely empty host.
    const idleHost = scoped.length === 1 && !query && filter === "all" &&
      ![model.sessions, model.tasks, model.ledger].some(rows => rows.some(row => host === null || row.host === host));
    idle.hidden = !notice.hidden || !idleHost;
    toolbar.hidden = board.hidden = overviewRow.hidden = !notice.hidden || idleHost;
    overview.el.hidden = !notice.hidden || idleHost && model.hosts.length === 1;
    if (!idle.hidden) showIdle(scoped[0]);
    hosts.hidden = !scoped.length;
    const stamp = JSON.stringify([document.documentElement.lang, host, scoped]);
    if (stamp !== hostStamp) {
      hostStamp = stamp;
      const { online, slots, hosts: total } = model.summary;
      say(capacity, host === null ? [t.hostsOnline + " " + online + "/" + total, t.freeNow + " " + slots].join(" · ") : scoped.length ? scoped[0].name + " · " + scoped[0].capacity : "");
      resources.replaceChildren(...scoped.map(h => hostSummary(h, t)));
    }
    search.update(t.find);
    const labels = { ...w.states, ...p, all: t.allStates, finished: t.finished };
    distribution.update(model.sessions, host, labels, tab === "sessions" ? filter : "", t);
    states.update(t.allStates, labels, filter);
    states.el.classList.toggle("filtered", filter !== "all");
    order.update(t.sort, p, sort);
    let rows;
    const watch = watchlist(model, pins);
    const changes = tracking.compare(watch, pins, t);
    for (const { key, label, count, item } of tabs) {
      put(item, "aria-pressed", String(tab === key));
      say(label, key === "sessions" ? t.sessions : key === "inbox" ? t.history.inbox : key === "watch" ? p.watch : w[key]);
      put(item, "title", label.textContent);
      const mode = filterFor(key);
      const source = key === "inbox" ? (inInbox ? queue : pending) : key === "watch" ? watch : model[key];
      const found = groups(source, host, query, mode, sort === "sortRecent", pins);
      if (key === "watch") {
        const changed = row => changes.has(row.key);
        changedRows = Object.values(found).flat().filter(changed);
        const n = changedRows.length;
        item.classList.toggle("unread", n > 0);
        if (!n) onlyChanges = false;
        changesBar.hidden = tab !== key || !n;
        put(updated, "aria-pressed", String(onlyChanges));
        say(updated.lastChild, p.updates + " " + n);
        say(seen.lastChild, p.markSeen);
        if (onlyChanges) for (const group of Object.keys(found)) found[group] = found[group].filter(changed);
      }
      say(count, String(found.urgent.length + found.current.length + found.past.length));
      if (key === "inbox") put(item, "aria-label", t.history.inbox + " · " + count.textContent);
      if (key === "watch") put(item, "aria-label", [p.watch, count.textContent, changedRows.length && p.newChanges].filter(Boolean).join(" · "));
      if (tab === key) rows = found;
    }
    priority.hidden = inInbox || !rows.urgent.length;
    say(priority, (tab === "tasks" ? p.overdueTasks : w.attention) + " · " + rows.urgent.length);
    others.hidden = !rows.urgent.length || !rows.current.length;
    say(others, tab === "watch" ? p.pinned : tab === "tasks" ? w.tasks : t.others);
    history.hidden = !rows.past.length;
    history.open = folds.has(tab);
    say(finished, w.older(rows.past.length));
    const visible = [...rows.urgent, ...rows.current, ...(history.open ? rows.past : [])];
    const row = visible.find(r => r.key === selected) || visible[0];
    if (selected && row?.key !== selected && !inspector.dialog.open) inspector.dock.scrollTop = 0;
    if (selected && row?.key !== selected) inspector.dialog.close();
    selected = row?.key ?? null;
    urgent.update(rows.urgent, selected, pins, t, inInbox || tab === "watch", changes);
    current.update(rows.current, selected, pins, t, inInbox || tab === "watch", changes);
    past.update(rows.past, selected, pins, t, inInbox || tab === "watch", changes);
    inspector.update(row, row ? model : { hosts: scoped }, t, pins);
    empty.el.hidden = !!(rows.urgent.length || rows.current.length || rows.past.length);
    const filtered = host !== null || query.trim() || filter !== "all";
    empty.update(host !== null && !scoped.length ? p.missingHost : filtered ? t.noResults : { inbox: t.history.empty, sessions: w.none, tasks: t.noTasks, ledger: t.noLedger, watch: p.watchEmpty }[tab], filtered ? t.reset : "");
  }
  return {
    el: root, scope: scope.el, warn: inspector.warn, focusSearch: () => !inspector.dialog.open && search.focus(),
    dispose() {
      inbox.clear();
      stored.set("sessionStorage", checkpoints, "");
      stored.set("sessionStorage", pinKey, "");
      inspector.dispose();
    },
    update(data, texts) {
      t = texts;
      model = controlModel(data, t, document.documentElement.lang);
      notice.hidden = !data.unavailable;
      say(off, t.work.off);
      say(enable, t.work.enable);
      draw();
    },
  };
}
