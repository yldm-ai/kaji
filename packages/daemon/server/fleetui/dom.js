export function el(tag, cls, ...children) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  e.append(...children.filter(c => c !== null && c !== undefined && c !== "" && c !== false));
  return e;
}

const icons = {
  cycle: "M4 11V8a3 3 0 0 1 3-3h12l-3-3m0 6 3-3M20 13v3a3 3 0 0 1-3 3H5l3 3m0-6-3 3",
  fullscreen: "M9 4H4v5M15 4h5v5M9 20H4v-5M15 20h5v-5",
  restore: "M4 9h5V4M20 9h-5V4M4 15h5v5M20 15h-5v5",
  bell: "M5 10a7 7 0 0 1 14 0v4l2 3H3l2-3zM10 20a2.5 2.5 0 0 0 4 0",
  copy: "M8 8h12v13H8zM16 5V3H4v13h1",
  arrow: "M4 12h16m-6-6 6 6-6 6",
  close: "M5 5l14 14M19 5 5 19",
  branch: "M6 3v12m0 0a3 3 0 1 0 .1 0M18 9a3 3 0 1 0-.1 0M18 9c0 7-12 2-12 6",
  terminal: "M4 5l7 7-7 7M13 19h7",
  pin: "M15 3l6 6-4 1-4 5v4l-8-8h4l5-4zM9 15l-6 6",
  download: "M12 3v12m-5-5 5 5 5-5M4 16v5h16v-5",
  expand: "M6 8l6-5 6 5M6 16l6 5 6-5",
  collapse: "M6 3l6 5 6-5M6 21l6-5 6 5",
  pulse: "M2 12h5l3-9 4 18 3-9h5",
  panels: "M3 4h18v16H3zM3 9h18M10 9v11",
  refresh: "M20 10a8 8 0 1 0-.8 6M20 4v6h-6",
  lock: "M6 10h12v10H6zM8 10V7a4 4 0 0 1 8 0v3",
  server: "M4 4h16v6H4zM4 14h16v6H4zM7 7h.1M7 17h.1",
  monitor: "M3 4h18v13H3zM12 17v4M8 21h8",
  slots: "M4 4h6v6H4zM14 4h6v6h-6zM4 14h6v6H4zM17 14v6M14 17h6",
  alert: "M12 3 2 21h20zM12 10v4M12 17v.1",
  next: "M3 6h6c5 0 3 12 8 12h4m-4-4 4 4-4 4M3 18h5M16 6h5m-4-4 4 4-4 4",
  chevron: "m6 9 6 6 6-6",
  clock: "M3 12a9 9 0 1 0 18 0 9 9 0 1 0-18 0M12 7v5l3 2",
  chat: "M4 4h16v13H9l-5 4zM8 9h8M8 13h4",
  tasks: "M4 4h16v16H4zM8 12l3 3 5-6",
  filter: "M3 5h18l-7 8v6l-4 2v-8z",
  ledger: "M5 3h14v18H5zM9 8h6M9 12h6M9 16h3",
  failed: "M3 12a9 9 0 1 0 18 0 9 9 0 1 0-18 0m6-3 6 6m0-6-6 6",
  done: "M3 12a9 9 0 1 0 18 0 9 9 0 1 0-18 0m5 0 3 3 5-6",
  pause: "M9 5v14M15 5v14",
  play: "M7 5l12 7-12 7z",
  globe: "M12 3a9 9 0 1 0 0 18a9 9 0 0 0 0-18M3 12h18M12 3c5 5 5 13 0 18M12 3c-5 5-5 13 0 18",
  auto: "M12 3a9 9 0 1 0 0 18a9 9 0 0 0 0-18M12 3v18M12 8h7M12 12h9M12 16h7",
  light: "M12 8a4 4 0 1 0 0 8a4 4 0 0 0 0-8M12 2v2M12 20v2M2 12h2M20 12h2M5 5l1.4 1.4M17.6 17.6L19 19M5 19l1.4-1.4M17.6 6.4L19 5",
  dark: "M20 14.5A8.5 8.5 0 0 1 9.5 4a8.5 8.5 0 1 0 10.5 10.5z",
  sort: "M7 4v16M3.5 16.5L7 20l3.5-3.5M13 6h8M13 12h6M13 18h4",
  search: "M10.5 4a6.5 6.5 0 1 0 0 13a6.5 6.5 0 0 0 0-13M15.5 15.5L20 20",
};

const svg = (tag, attrs) => {
  const e = document.createElementNS("http://www.w3.org/2000/svg", tag);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, v);
  return e;
};

export function icon(name) {
  const path = svg("path", { d: icons[name] }), root = svg("svg", { viewBox: "0 0 24 24", class: "ui-icon", "aria-hidden": "true" });
  root.append(path);
  return { el: root, show: next => put(path, "d", icons[next]) };
}

// Both write only what differs: a write closes an open menu and makes a screen reader speak again.
export const put = (e, name, value) => e.getAttribute(name) !== value && e.setAttribute(name, value);
export const say = (e, text) => e.textContent !== text && (e.textContent = text);

export function button(cls, onClick, ...children) {
  const b = el("button", cls, ...children);
  b.type = "button";
  b.addEventListener("click", onClick);
  return b;
}

// keyed keeps one part for each item in the order of the items. A part moves only when the order changed.
export function keyed(parent, parts, items, create, update) {
  const keys = new Set(items.map(i => i.key));
  for (const [key, part] of parts) if (!keys.has(key)) { part.el.remove(); parts.delete(key); }
  items.forEach((item, i) => {
    if (!parts.has(item.key)) parts.set(item.key, create());
    const part = parts.get(item.key);
    if (parent.children[i] !== part.el) parent.insertBefore(part.el, parent.children[i] || null);
    update(part, item);
  });
}
