import { svg } from "./charts.js";
import { button, el, icon, keyed, put, say } from "./dom.js";

const colors = ["var(--blue)", "var(--green)", "var(--waiting-fill)", "var(--violet)", "var(--pink)", "var(--lime)"];
// A newly started daemon may have only seconds of history. Use the same
// axis for every host and grow it until the requested window is full.
export function plotSpan(rows, end, minutes) {
  const age = rows.reduce((max, row) => Math.max(max, end - (row.series[0]?.at ?? end)), 0);
  const step = age < 240000 ? 40000 : 60000;
  return Math.min(minutes * 60000, Math.max(step, Math.ceil(age / step) * step));
}

// Bound every host by the same timestamps. A missing reading breaks a line
// and contributes neither zero nor a previous value to the mean.
export function historyOf(hosts, metric, end, minutes) {
  const start = end - minutes * 60000;
  return hosts.flatMap(h => {
    const m = h.metrics.find(m => m.key === metric);
    if (!m || !m.known || h.state === "failed" || h.state === "offline") return [];
    const series = m.series.filter(p => p.at >= start && p.at <= end);
    const points = series.filter(p => Number.isFinite(p.value));
    const values = points.map(p => p.value);
    return [{ key: h.key, name: h.name, series, points,
      peak: values.length ? Math.max(...values) : null,
      average: values.length ? values.reduce((a, b) => a + b, 0) / values.length : null }];
  });
}

export function samplesCSV(rows, metric) {
  const records = [["host", "time", metric]];
  for (const row of rows) {
    const name = /^[\s=+@-]/.test(row.name) ? "'" + row.name : row.name;
    for (const p of row.series) records.push([name, new Date(p.at).toISOString(), p.value ?? ""]);
  }
  return records.map(record => record.map(v => '"' + String(v).replaceAll('"', '""') + '"').join(",")).join("\r\n");
}

export function createTrends() {
  const palette = new Map();
  let hosts, t, end, span, time, rows = [], metric = "cpu", minutes = 30, focus = null, cursor = null;
  const label = el("span");
  const metrics = ["cpu", "memory", "sessions"].map(key => button("", () => { metric = key; update(); }));
  const ranges = [5, 15, 30].map(n => button("", () => { minutes = n; cursor = null; update(); }));
  const download = button("export", () => {
    const url = URL.createObjectURL(new Blob([samplesCSV(rows, metric)], { type: "text/csv;charset=utf-8" }));
    const a = Object.assign(el("a"), { href: url, download: `kaji-${metric}-${minutes}m.csv` });
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }, icon("download").el);
  const fold = button("trend-toggle", () => {
    const collapsed = root.classList.toggle("folded");
    put(fold, "aria-expanded", String(!collapsed));
  }, label, icon("chevron").el);
  put(fold, "aria-expanded", "true");
  const heading = el("div", "trends-head", fold, el("div", "switch", ...metrics), el("div", "switch period", ...ranges), download);
  const plot = svg("svg", { viewBox: "0 0 720 160", preserveAspectRatio: "none", "aria-hidden": "true" });
  const y = el("div", "axis-y"), x = el("div", "axis-x"), cross = el("div", "hairline"), when = el("span");
  const message = el("div", "sampling");
  cross.append(when);
  const canvas = el("div", "plot", y, plot, x, message, cross);
  canvas.setAttribute("role", "slider");
  canvas.setAttribute("aria-valuemin", "0");
  canvas.setAttribute("aria-valuemax", "100");
  const legend = el("div", "legend"), parts = new Map();
  const titles = el("div", "legend-title", el("span"), el("span"), el("span"));
  const compare = el("div", "compare", titles, legend);
  const root = el("section", "trends", heading, el("div", "trends-body", canvas, compare));
  const fmt = v => v == null ? "–" : Math.round(v) + (metric === "sessions" ? "" : "%");

  function createLine() {
    let key;
    const name = el("span"), avg = el("span"), peak = el("b"), dot = el("i");
    const row = button("legend-row", () => { focus = focus === key ? null : key; update(); }, el("span", "", dot, name), avg, peak);
    return {
      el: row,
      update(r) {
        key = r.key;
        dot.style.background = r.color;
        say(name, r.name);
        put(row, "title", r.name);
        put(row, "aria-pressed", String(focus === key));
        say(peak, fmt(r.peak));
      },
      read(value) { say(avg, fmt(value)); },
    };
  }

  function read() {
    const fraction = cursor ?? 1, at = end - (1 - fraction) * span;
    cross.hidden = cursor === null;
    cross.style.left = fraction * 100 + "%";
    say(when, time(at));
    say(titles.children[1], cursor === null ? t.panel.average : time(at));
    const values = [];
    for (const row of rows) {
      const near = row.series.reduce((best, p) => !best || Math.abs(p.at - at) < Math.abs(best.at - at) ? p : best, null);
      const value = near && Math.abs(near.at - at) <= 15000 ? near.value : null;
      parts.get(row.key).read(cursor === null ? row.average : value);
      values.push(row.name + " " + fmt(value));
    }
    put(canvas, "aria-valuenow", String(Math.round(fraction * 100)));
    put(canvas, "aria-valuetext", [time(at), ...values].join(", "));
  }

  function track(event) {
    const rect = canvas.getBoundingClientRect();
    cursor = Math.max(0, Math.min(1, (event.clientX - rect.left) / rect.width));
    read();
  }
  function release() { cursor = null; read(); }
  canvas.addEventListener("pointermove", track);
  canvas.addEventListener("pointerdown", track);
  for (const name of ["blur", "pointerleave", "pointercancel"]) canvas.addEventListener(name, release);
  canvas.addEventListener("keydown", e => {
    if (e.key === "Escape") return release();
    const step = 10000 / span;
    const move = { ArrowLeft: -step, ArrowRight: step, Home: -1, End: 1 }[e.key];
    if (!move) return;
    e.preventDefault();
    cursor = Math.max(0, Math.min(1, (cursor ?? 1) + move));
    read();
  });

  function update() {
    say(label, t.panel.activity);
    put(heading.querySelector(".period"), "aria-label", t.panel.window);
    const labels = [t.cpu, t.memory, t.runningSessions];
    metrics.forEach((item, i) => {
      say(item, labels[i]);
      put(item, "aria-pressed", String(metric === ["cpu", "memory", "sessions"][i]));
    });
    ranges.forEach((item, i) => {
      const n = [5, 15, 30][i];
      say(item, t.units.minute(n));
      put(item, "aria-pressed", String(minutes === n));
    });
    put(download, "title", t.panel.download);
    put(download, "aria-label", t.panel.download);
    put(canvas, "aria-label", t.panel.activity + " · " + labels[["cpu", "memory", "sessions"].indexOf(metric)]);
    rows = historyOf(hosts, metric, end, minutes);
    span = plotSpan(rows, end, minutes);
    time = new Intl.DateTimeFormat(document.documentElement.lang, {
      hour: "2-digit", minute: "2-digit", second: span < 240000 ? "2-digit" : undefined, hourCycle: "h23",
    }).format;
    if (!rows.some(r => r.key === focus)) focus = null;
    for (const r of rows) {
      const i = palette.size;
      if (!palette.has(r.key)) palette.set(r.key, colors[i] || `hsl(${(i * 137.5) % 360} 65% 54%)`);
      r.color = palette.get(r.key);
    }
    say(titles.firstChild, t.hosts);
    say(titles.lastChild, t.panel.peak);
    keyed(legend, parts, rows, createLine, (part, r) => part.update(r));
    const high = rows.reduce((max, r) => Math.max(max, r.peak || 0), 0);
    const max = metric === "sessions" ? Math.max(4, Math.ceil(high / 4) * 4) : Math.max(100, Math.ceil(high / 20) * 20);
    const ticks = [0, .25, .5, .75, 1];
    y.replaceChildren(...ticks.map(v => el("span", "", fmt(max * (1 - v)))));
    x.replaceChildren(...ticks.map(v => el("span", "", time(end - (1 - v) * span))));
    const lines = [];
    for (const r of rows) {
      let d = "", last = 0;
      for (const p of r.series) {
        if (p.value === null) { last = 0; continue; }
        const px = 720 * (1 - (end - p.at) / span);
        const py = 160 * (1 - p.value / max);
        d += (last && p.at - last <= 45000 ? "L" : "M") + px.toFixed(2) + " " + py.toFixed(2) + "h0";
        last = p.at;
      }
      const path = svg("path", { d, stroke: r.color, opacity: !focus || r.key === focus ? 1 : .12, "vector-effect": "non-scaling-stroke" });
      if (focus === r.key) lines.push(path); else lines.unshift(path);
    }
    plot.replaceChildren(...lines);
    message.hidden = rows.some(r => r.points.length > 1);
    canvas.tabIndex = message.hidden ? 0 : -1;
    say(message, rows.some(r => r.points.length) ? t.panel.noHistory : t.noReading);
    download.disabled = !rows.some(r => r.points.length);
    read();
  }
  return {
    el: root,
    update(list, at, texts) {
      hosts = list;
      end = at;
      t = texts;
      update();
    },
  };
}
