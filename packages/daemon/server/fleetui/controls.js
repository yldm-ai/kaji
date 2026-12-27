// The controls around the cards: header, filters, notice and sign-in. Each is built once and updated in place; it reports what the reader did and holds no state of the page.
import { el, icon, button, put, say } from "./dom.js";
import { languages } from "./words.js";

// picker is a native select that a narrow page shows as its icon alone.
export function picker(glyph, keys, onPick) {
  const mark = icon(glyph), select = el("select"), options = keys.map(k => Object.assign(el("option"), { value: k }));
  select.append(...options);
  select.addEventListener("change", () => onPick(select.value));
  return {
    el: el("label", "ui-pick", mark.el, select), options, mark,
    update(label, texts, value) {
      put(select, "aria-label", label);
      put(select, "title", label);
      for (const o of options) say(o, texts[o.value]);
      if (select.value !== value) select.value = value;
    },
  };
}

export function createHeader({ control, onRefresh, onPause, onLanguage, onTheme }) {
  const title = el("h1"), dot = el("span", "ui-dot"), note = el("span", "ui-note"), live = el("p", "ui-live", dot, note);
  const pauseIcon = icon("pause"), pauseText = el("span"), pause = button("ui-button", onPause, pauseIcon.el, pauseText);
  const language = picker("globe", Object.keys(languages), onLanguage), theme = picker("auto", ["auto", "light", "dark"], onTheme);
  for (const o of language.options) o.lang = o.value;
  const statusLink = el("a", "", icon("pulse").el, el("span"));
  const controlLink = el("a", "", icon("panels").el, el("span"));
  statusLink.href = "status";
  controlLink.href = "control";
  (control ? controlLink : statusLink).setAttribute("aria-current", "page");
  const brand = el("div", "brand", el("span", "logo"), "Kaji");
  const nav = el("nav", "ui-nav", statusLink, controlLink);
  const scope = el("div", "scope");
  const screenIcon = icon("fullscreen");
  const screen = button("ui-button fullscreen", async () => {
    try {
      if (document.fullscreenElement) await document.exitFullscreen();
      else await document.documentElement.requestFullscreen();
    } catch { screen.hidden = true; }
  }, screenIcon.el);
  screen.hidden = !document.fullscreenEnabled;
  let screenLabels;
  function updateScreen() {
    const key = document.fullscreenElement ? "restore" : "fullscreen";
    screenIcon.show(key);
    put(screen, "title", screenLabels[key]);
    put(screen, "aria-label", screenLabels[key]);
  }
  document.addEventListener("fullscreenchange", updateScreen);
  const tools = el("div", "ui-actions", language.el, theme.el, screen);
  const refresh = button("ui-button sync", onRefresh, icon("refresh").el);
  const mode = el("span", "readonly", icon("lock").el, el("span"));
  mode.hidden = !control;
  return {
    scope, el: el("header", "ui-header", el("div", "ui-bar", brand, nav, tools)),
    heading: el("div", "ui-heading", el("div", "ui-title", title, mode), scope, live, el("div", "ui-actions", pause, refresh)),
    focus: () => pause.focus({ preventScroll: true }),
    /** @param {{phase: "loading"|"live"|"lost"|"paused"|"signin", time: string, busy: boolean, age: string, language: string, theme: string}} s */
    update(s, t) {
      screenLabels = t.panel;
      updateScreen();
      const paused = s.phase === "paused";
      say(title, control ? t.controlTitle : t.title);
      say(statusLink.lastChild, t.status);
      say(controlLink.lastChild, t.control);
      say(mode.lastChild, t.readOnly);
      refresh.hidden = s.phase === "signin" || paused;
      put(refresh, "aria-label", t.refresh);
      put(refresh, "title", t.refresh);
      put(refresh, "aria-busy", String(s.busy));
      live.hidden = s.phase === "loading" || s.phase === "signin" || !(s.time || paused);
      put(live, "data-phase", s.phase);
      const when = s.time && (s.age ? t.updatedAgo(s.time, s.age) : t.updated(s.time));
      live.classList.toggle("ui-old", s.age !== "");
      say(note, paused ? [t.paused, when].filter(Boolean).join(" · ") : s.phase === "live" && !s.age ? t.panel.live + " · " + s.time : when);
      pause.hidden = s.phase === "signin";
      pauseIcon.show(paused ? "play" : "pause");
      say(pauseText, paused ? t.resume : t.pause);
      put(pause, "title", pauseText.textContent);
      language.update(t.language, languages, s.language);
      theme.update(t.theme, t.themes, s.theme);
      theme.mark.show(s.theme);
    },
  };
}

const filterWords = { all: "filterAll", attention: "filterAttention", running: "filterRunning" };

export function createToolbar({ onFilter, onSort, onSearch }) {
  const chips = Object.entries(filterWords).map(([key, word]) => {
    const text = el("span"), count = el("span", "ui-count");
    return { key, word, text, count, el: button("ui-chip", () => onFilter(key), text, count) };
  });
  const group = el("div", "ui-chips", ...chips.map(c => c.el)), sort = picker("sort", ["given", "load", "cpu", "memory", "slots", "name"], onSort);
  group.setAttribute("role", "group");
  const search = createSearch(onSearch), root = el("div", "ui-toolbar", group, search.el, sort.el);
  return {
    el: root,
    clearSearch: search.clear,
    focusSearch: search.focus,
    focusFilter: () => chips[0].el.focus(),
    /** @param {{hosts: number, counts: Record<string, number>, filter: string, sort: string}} s */
    update(s, t) {
      root.hidden = s.hosts < 2;
      put(group, "aria-label", t.hosts);
      for (const c of chips) {
        say(c.text, t[c.word]);
        say(c.count, String(s.counts[c.key]));
        put(c.el, "aria-pressed", String(s.filter === c.key));
        c.count.classList.toggle("ui-waits", c.key === "attention" && s.counts.attention > 0);
      }
      sort.update(t.sort, t.sorts, s.sort);
      search.update(t.search);
    },
  };
}

// createNotice is one sentence with the action that ends it: the lost connection, and the filter that nothing passes.
export function createNotice(cls, onAct) {
  const text = el("p"), act = button("ui-button", onAct);
  const root = el("div", cls, cls === "ui-empty" && icon("search").el, text, act);
  if (cls === "ui-empty") root.setAttribute("role", "status");
  return {
    el: root,
    update(message, action, busy = false) {
      say(text, message);
      say(act, action);
      act.hidden = !action;
      put(act, "aria-busy", String(busy));
    },
  };
}

export function createSignIn(onSubmit) {
  const label = el("label"), input = el("input"), go = el("button", "ui-primary"), error = el("p", "ui-error"), root = el("form", "ui-signin", label, input, error, go);
  Object.assign(input, { id: "password", type: "password", autocomplete: "current-password", autocapitalize: "off", spellcheck: false, required: true });
  label.htmlFor = input.id;
  error.id = "password-error";
  error.setAttribute("role", "alert");
  input.setAttribute("aria-describedby", error.id);
  root.addEventListener("submit", e => {
    e.preventDefault();
    const value = input.value;
    input.value = "";
    onSubmit(value);
  });
  return {
    el: root,
    focus: () => input.focus(),
    /** @param {{error: string, denied: boolean, linkOnly: boolean, busy: boolean}} s */
    update(s, t) {
      say(label, s.linkOnly ? t.link : t.password);
      say(go, t.signIn);
      say(error, s.error);
      put(input, "aria-invalid", String(s.denied));
      put(go, "aria-busy", String(s.busy));
    },
  };
}

export function createSearch(onSearch) {
  const input = Object.assign(el("input"), { type: "search", autocomplete: "off", spellcheck: false, enterKeyHint: "search" });
  input.setAttribute("aria-keyshortcuts", "/");
  input.addEventListener("input", () => onSearch(input.value));
  input.addEventListener("keydown", e => {
    if (e.key !== "Escape" || e.isComposing || !input.value) return;
    e.preventDefault();
    onSearch(input.value = "");
  });
  return {
    el: el("label", "ui-search", icon("search").el, input),
    clear: () => { input.value = ""; },
    focus() {
      if (!input.getClientRects().length) return false;
      input.focus();
      input.select();
      return true;
    },
    update(label) {
      put(input, "aria-label", label);
      put(input, "placeholder", label);
    },
  };
}
