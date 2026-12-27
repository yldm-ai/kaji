import { createNotice, createToolbar } from "./controls.js";
import { fleetModel } from "./model.js";
import { createCard, createOverview } from "./view.js";
import { createScope } from "./scope.js";
import { createTrends } from "./trends.js";
import { el, button, icon, put, keyed, say } from "./dom.js";

const down = h => h.state === "failed" || h.state === "offline";
const running = h => !down(h) && h.metrics.some(m => m.key === "sessions" && m.value > 0);
export const filters = { all: () => true, attention: h => h.attention, running, online: h => !down(h), slots: h => h.placement?.slots > 0 };
const byMetric = key => (a, b) => {
  const value = h => h.metrics.find(m => m.key === key)?.value ?? -1;
  return value(b) - value(a);
};
export const sorts = {
  given: null, cpu: byMetric("cpu"), memory: byMetric("memory"),
  slots: (a, b) => (b.placement?.slots ?? -1) - (a.placement?.slots ?? -1),
  load: (a, b) => (b.placement?.used ?? -1) - (a.placement?.used ?? -1),
  name: (a, b) => a.name.localeCompare(b.name, document.documentElement.lang, { numeric: true }),
};

// Keep fleet-wide alerts visible when search or a host filter hides the problem.
function createAlerts(open) {
  const label = el("span"), count = el("b"), parts = new Map();
  const head = el("h2", "", icon("bell").el, label, count);
  const list = el("div", "alerts-list"), note = el("span");
  const clear = el("div", "alerts-clear", icon("done").el, note);
  const root = el("section", "alerts", head, list, clear);
  function create() {
    let current;
    const name = el("b"), state = el("span"), reading = el("strong");
    const item = button("incident", () => open(current), el("i"), el("span", "", name, state), reading, icon("arrow").el);
    return {
      el: item,
      update(h) {
        current = h;
        const metric = h.metrics.find(m => m.key === h.placement?.reason);
        item.classList.toggle("critical", down(h) || h.rollout?.state === "failed");
        say(name, h.name);
        say(state, h.stateLabel);
        say(reading, metric?.text || "");
        put(item, "title", [h.name, h.problem || h.placement?.detail || h.stateLabel].join(" · "));
      },
    };
  }
  return {
    el: root,
    update(items, t) {
      say(label, t.panel.alerts);
      say(count, String(items.length));
      say(note, t.panel.noAlerts);
      clear.hidden = !!items.length;
      list.hidden = !items.length;
      items.sort((a, b) => Number(down(b)) - Number(down(a)));
      keyed(list, parts, items, create, (part, h) => part.update(h));
    },
  };
}

export function createStatus(prefs, choose) {
  let query = "", shown = [], pointerInside = false, fleet, t;
  const cards = new Map(), trends = createTrends();
  const scope = createScope(() => reset("all"));
  let host = null;
  function reset(filter) {
    query = "";
    toolbar.clearSearch();
    choose("filter", filter);
    draw();
  }
  const toolbar = createToolbar({
    onFilter(value) { choose("filter", value); draw(); },
    onSort(value) { choose("sort", value); draw(); },
    onSearch(value) { query = value; draw(); },
  });
  const noMatch = createNotice("ui-empty", showAll);
  const overview = createOverview(false, key => {
    scope.clear();
    reset(prefs.filter === key ? "all" : key);
  });
  const grid = el("section", "grid"), glyph = icon("expand");
  const expand = button("ui-button expand", () => {
    const open = shown.some(key => !cards.get(key).el.classList.contains("expanded"));
    for (const key of shown) cards.get(key).setOpen(open);
    updateExpand();
  }, glyph.el);
  function updateExpand() {
    const open = shown.some(key => !cards.get(key).el.classList.contains("expanded"));
    glyph.show(open ? "expand" : "collapse");
    put(expand, "title", open ? t.panel.expandAll : t.panel.collapseAll);
    put(expand, "aria-label", expand.title);
    expand.hidden = shown.length < 2;
  }
  grid.addEventListener("click", updateExpand);
  toolbar.el.append(expand);
  const incidents = createAlerts(h => {
    if (!shown.includes(h.key)) {
      scope.clear();
      reset("all");
    }
    const part = cards.get(h.key);
    part.setOpen(true);
    updateExpand();
    part.el.querySelector(".disclose").focus({ preventScroll: true });
    part.el.scrollIntoView({ block: "start" });
  });
  const monitor = el("div", "monitor", trends.el, incidents.el);
  const root = el("div", "dashboard fleet", overview.el, monitor, overview.route, toolbar.el, grid, noMatch.el);
  grid.addEventListener("pointerenter", () => { pointerInside = true; });
  grid.addEventListener("pointerleave", () => { pointerInside = false; });

  function showAll() {
    scope.clear();
    reset("all");
    toolbar.focusFilter();
  }

  // draw shows the last reading. With hold the cards on the page keep their places, because the reader points at one of them or has the focus in it.
  function draw(hold = false) {
    const { hosts } = fleet;
    const previous = host;
    host = scope.update(hosts.map(h => ({ key: h.serverId, name: h.name })), t);
    incidents.update(hosts.filter(h => h.attention), t);
    const scoped = hosts.filter(h => host === null || host === h.serverId);
    const filter = host === null ? prefs.filter : "all";
    const counts = Object.fromEntries(Object.entries(filters).map(([key, match]) => [key, scoped.filter(match).length]));
    toolbar.update({ hosts: scoped.length, counts, filter, sort: prefs.sort }, t);
    overview.update(fleet.summary, t, filter);
    const terms = scoped.length > 1 ? query.toLowerCase().split(/\s+/).filter(Boolean) : [];
    const list = scoped.filter(h => filters[filter](h) && terms.every(w => h.search.includes(w)) || hold && shown.includes(h.key));
    trends.update(list, fleet.collectedAt, t);
    trends.el.hidden = !list.length || list.every(down);
    monitor.hidden = trends.el.hidden && !hosts.length;
    if (sorts[prefs.sort]) list.sort(sorts[prefs.sort]);
    if (hold && !["given", "name"].includes(prefs.sort)) {
      const place = h => (shown.includes(h.key) ? shown.indexOf(h.key) : shown.length);
      list.sort((a, b) => place(a) - place(b));
    }
    // Keep tab and screen-reader order in step with the visual order.
    list.sort((a, b) => Number(down(a)) - Number(down(b)));
    for (const key of cards.keys()) if (!hosts.some(h => h.key === key)) cards.delete(key);
    for (const h of list) if (!cards.has(h.key)) cards.set(h.key, createCard(hosts.length === 1));
    if (host !== null && host !== previous && list.length) cards.get(list[0].key).setOpen(true);
    place(list.map(h => cards.get(h.key).el));
    for (const h of list) attempt(() => cards.get(h.key).update(h, t));
    shown = list.map(h => h.key);
    updateExpand();
    noMatch.update(hosts.length ? t.noMatch : t.noHosts, hosts.length ? t.showAll : "");
    noMatch.el.hidden = list.length > 0;
  }

  // One computer that cannot be drawn leaves the others alone.
  function attempt(f) {
    try { f(); } catch (err) { console.error(err); }
  }

  // place makes the elements the children of the grid and moves only those that stand elsewhere: a move ends hover and focus.
  function place(wanted) {
    const focused = document.activeElement;
    for (const e of [...grid.children]) if (!wanted.includes(e)) e.remove();
    let next = grid.firstElementChild;
    for (const e of wanted) {
      if (e === next) next = next.nextElementSibling;
      else grid.insertBefore(e, next);
    }
    if (focused !== document.activeElement && grid.contains(focused)) focused.focus({ preventScroll: true });
  }

  return {
    el: root, scope: scope.el, focusSearch: toolbar.focusSearch,
    update(data, texts, hold) {
      t = texts;
      fleet = fleetModel(data, t);
      draw(hold && (pointerInside || grid.contains(document.activeElement)));
    },
  };
}
