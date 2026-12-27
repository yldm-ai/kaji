import { csv, downloadCSV } from "./csv.js";
import { svg } from "./charts.js";
import { button, el, icon, keyed, put, say } from "./dom.js";

const metricKeys = ["cpu", "memory", "sessions"], windows = [5, 15, 30];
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
    const highest = points.reduce((best, p) => !best || p.value >= best.value ? p : best, null);
    return [{ key: h.key, name: h.name, series, points,
      limit: m.limitText && m.limitText !== "–" ? m.limit : null,
      peak: highest?.value ?? null, peakAt: highest?.at ?? null,
      average: points.length ? points.reduce((sum, p) => sum + p.value, 0) / points.length : null }];
  });
}

// With one host, inspect all three readings at the same instant while the
// plot and export keep the units of the selected metric.
export function comparisons(hosts, rows, end, minutes) {
  if (hosts.length !== 1) return rows;
  const colors = { cpu: "var(--blue)", memory: "var(--violet)", sessions: "var(--green)" };
  return hosts[0].metrics.flatMap(m => historyOf(hosts, m.key, end, minutes).map(r =>
    ({ ...r, key: m.key, name: m.label, color: colors[m.key], metric: m.key })));
}

// Never carry a previous measurement into a gap.
export function readingAt(series, at) {
  let near = null;
  for (const p of series) {
    if (!near || Math.abs(p.at - at) < Math.abs(near.at - at)) near = p;
    if (p.at >= at) break;
  }
  return near && Math.abs(near.at - at) <= 15000 ? near.value : null;
}

export function samplesCSV(rows, metric) {
  const records = [["host", "time", metric]];
  for (const row of rows) {
    for (const p of row.series) records.push([row.name, new Date(p.at).toISOString(), p.value ?? ""]);
  }
  return csv(records);
}

export function createTrends() {
  const palette = new Map();
  let hosts, t, end, span, time, exact, max, rows = [], entries = [], metric = "cpu", minutes = 30;
  let focus = null, cursor = null, locked = null, cycleAt = null;
  let overlay = true, plotted = [];
  const label = el("span");
  const compareBoth = button("overlay", () => { overlay = !overlay; update(); }, icon("pulse").el, el("span"));
  const metrics = metricKeys.map(key => button("", () => {
    metric = key;
    cycleAt = null;
    update();
  }));
  const ranges = windows.map(n => button("", () => { minutes = n; cursor = null; update(); }));
  const rotate = button("rotate", () => {
    cycleAt = cycleAt === null ? end + 15000 : null;
    locked = cursor = null;
    update();
  }, icon("cycle").el);
  const resume = button("resume-live", () => { locked = cursor = null; read(); }, icon("pulse").el, el("span"));
  const download = button("export", () => {
    downloadCSV(samplesCSV(rows, metric), `kaji-${metric}-${minutes}m.csv`);
  }, icon("download").el);
  const fold = button("trend-toggle", () => {
    const collapsed = root.classList.toggle("folded");
    put(fold, "aria-expanded", String(!collapsed));
  }, label, icon("chevron").el);
  put(fold, "aria-expanded", "true");
  const heading = el("div", "trends-head", fold, el("div", "switch", ...metrics), compareBoth, el("div", "switch period", ...ranges), el("div", "plot-tools", rotate, download));
  const plot = svg("svg", { viewBox: "0 0 720 160", preserveAspectRatio: "none", "aria-hidden": "true" });
  const y = el("div", "axis-y"), x = el("div", "axis-x"), cross = el("div", "hairline"), when = el("span");
  const message = el("div", "sampling");
  cross.append(when);
  const threshold = el("div", "threshold", el("span")), marks = el("div", "marks");
  const canvas = el("div", "plot", y, plot, x, message, threshold, cross, marks);
  canvas.setAttribute("role", "slider");
  canvas.setAttribute("aria-valuemin", "0");
  canvas.setAttribute("aria-valuemax", "100");
  const legend = el("div", "legend"), parts = new Map();
  const titles = el("div", "legend-title", el("span"), el("span"), el("span"), el("span"));
  const compare = el("div", "compare", resume, titles, legend);
  const root = el("section", "trends", heading, el("div", "trends-body", canvas, compare));
  const fmt = (v, unit = metric) => v == null ? "–" : Math.round(v) + (unit === "sessions" ? "" : "%");

  function createLine() {
    let key, peakAt, unit;
    const name = el("span"), current = el("b"), avg = el("span"), dot = el("i");
    const peak = button("peak", () => {
      locked = peakAt;
      if (unit) metric = unit;
      else focus = key;
      cycleAt = null;
      update();
    });
    const row = button("legend-row", () => {
      if (unit) { metric = unit; cycleAt = null; }
      else focus = focus === key ? null : key;
      update();
    },
      el("span", "", dot, name), current, avg);
    return {
      el: el("div", "legend-entry", row, peak),
      update(r) {
        key = r.key;
        unit = r.metric;
        peakAt = r.peakAt;
        dot.style.background = r.color;
        if (unit) row.parentNode.style.setProperty("--series", r.color);
        say(name, r.name);
        put(row, "title", r.name);
        put(row, "aria-pressed", String(unit ? metric === unit : focus === key));
        const initial = unit && r.points.length < 2;
        put(avg, "data-title", initial ? "" : t.panel.average);
        put(peak, "data-title", t.panel.peak);
        peak.hidden = !!initial;
        say(avg, initial ? (r.limit ? t.limitLine(fmt(r.limit, unit)) : t.collecting) : fmt(r.average, unit));
        say(peak, fmt(r.peak, unit));
        peak.disabled = peakAt === null;
        const hint = peak.disabled ? t.noReading : [t.panel.jumpPeak, r.name, fmt(r.peak, unit), exact(peakAt)].join(" · ");
        put(peak, "title", hint);
        put(peak, "aria-label", hint);
      },
      read(value, over) {
        say(current, fmt(value, unit));
        current.classList.toggle("over", over);
      },
    };
  }

  function read() {
    const at = locked ?? end - (1 - (cursor ?? 1)) * span;
    const fraction = 1 - (end - at) / span;
    const inspecting = cursor !== null || locked !== null;
    cross.hidden = !inspecting;
    cross.style.left = fraction * 100 + "%";
    cross.classList.toggle("edge", fraction > .88);
    say(when, exact(at));
    resume.hidden = locked === null;
    say(resume.lastChild, exact(at) + " · " + t.panel.resumeLive);
    say(titles.children[1], inspecting ? time(at) : t.panel.current);
    const values = [];
    entries.forEach(row => {
      const value = readingAt(row.series, at);
      parts.get(row.key).read(value, value !== null && row.limit !== null && value >= row.limit);
      values.push(row.name + " " + fmt(value, row.metric));
    });
    plotted.forEach((row, i) => {
      const value = readingAt(row.series, at);
      const mark = marks.children[i];
      mark.hidden = value === null || (focus !== null && row.key !== focus);
      if (!mark.hidden) {
        mark.style.left = fraction * 100 + "%";
        mark.style.bottom = (value / max) * 100 + "%";
      }
    });
    put(canvas, "aria-valuenow", String(Math.round(fraction * 100)));
    put(canvas, "aria-valuetext", [exact(at), ...values].join(", "));
  }

  function fractionAt(event) {
    const rect = canvas.getBoundingClientRect();
    return Math.max(0, Math.min(1, (event.clientX - rect.left) / rect.width));
  }
  canvas.addEventListener("pointermove", e => {
    if (locked !== null) return;
    cursor = fractionAt(e);
    read();
  });
  canvas.addEventListener("click", e => {
    locked = end - (1 - fractionAt(e)) * span;
    cursor = null;
    read();
  });
  for (const name of ["blur", "pointerleave", "pointercancel"]) canvas.addEventListener(name, () => {
    cursor = null;
    read();
  });
  canvas.addEventListener("keydown", e => {
    if (e.key === "Escape") { locked = cursor = null; read(); return; }
    const move = { ArrowLeft: -10000, ArrowRight: 10000, Home: -span, End: span }[e.key];
    if (!move) return;
    e.preventDefault();
    locked = Math.max(end - span, Math.min(end, (locked ?? end) + move));
    read();
  });

  function update() {
    say(label, t.panel.activity);
    put(rotate, "aria-label", t.panel.rotate);
    put(rotate, "title", t.panel.rotate);
    put(rotate, "aria-pressed", String(cycleAt !== null));
    put(heading.querySelector(".period"), "aria-label", t.panel.window);
    const labels = [t.cpu, t.memory, t.runningSessions];
    metrics.forEach((item, i) => {
      say(item, labels[i]);
      put(item, "aria-pressed", String(metric === metricKeys[i]));
    });
    ranges.forEach((item, i) => {
      const n = windows[i];
      say(item, t.units.minute(n));
      put(item, "aria-pressed", String(minutes === n));
    });
    put(download, "title", t.panel.download);
    put(download, "aria-label", t.panel.download);
    put(canvas, "aria-label", t.panel.activity + " · " + labels[metricKeys.indexOf(metric)]);
    rows = historyOf(hosts, metric, end, minutes);
    span = plotSpan(rows, end, minutes);
    if (locked !== null && (locked < end - span || locked > end)) locked = null;
    exact = new Intl.DateTimeFormat(document.documentElement.lang, { timeStyle: "medium", hourCycle: "h23" }).format;
    time = new Intl.DateTimeFormat(document.documentElement.lang, {
      hour: "2-digit", minute: "2-digit", second: span < 240000 ? "2-digit" : undefined, hourCycle: "h23",
    }).format;
    if (!rows.some(r => r.key === focus)) focus = null;
    for (const r of rows) {
      const i = palette.size;
      if (!palette.has(r.key)) palette.set(r.key, colors[i] || `hsl(${(i * 137.5) % 360} 65% 54%)`);
      r.color = palette.get(r.key);
    }
    entries = comparisons(hosts, rows, end, minutes);
    const solo = hosts.length === 1;
    if (solo) {
      focus = null;
      if (rows.length) rows[0].color = entries.find(r => r.metric === metric).color;
    }
    root.classList.toggle("single", solo);
    compare.classList.toggle("solo", solo);
    compareBoth.hidden = !solo || metric === "sessions";
    say(compareBoth.lastChild, t.overlay);
    put(compareBoth, "aria-pressed", String(overlay));
    plotted = overlay && !compareBoth.hidden ? entries.filter(r => r.metric !== "sessions") : rows;
    say(titles.firstChild, solo ? t.resource : t.hosts);
    say(titles.children[2], t.panel.average);
    say(titles.lastChild, t.panel.peak);
    keyed(legend, parts, entries, createLine, (part, r) => part.update(r));
    const single = focus === null && rows.length === 1 ? rows[0] : rows.find(r => r.key === focus);
    const high = plotted.reduce((max, r) => Math.max(max, r.peak || 0), single?.limit || 0);
    max = metric === "sessions" ? Math.max(4, Math.ceil(high / 4) * 4) : Math.max(100, Math.ceil(high / 20) * 20);
    threshold.hidden = !single?.limit;
    if (!threshold.hidden) {
      threshold.style.bottom = 100 * single.limit / max + "%";
      say(threshold.firstChild, (plotted.length > 1 && solo ? t[metric] + " " : "") + t.limitLine(fmt(single.limit)));
    }
    const ticks = [0, .25, .5, .75, 1];
    y.replaceChildren(...ticks.map(v => el("span", "", fmt(max * (1 - v)))));
    x.replaceChildren(...ticks.map(v => el("span", "", time(end - (1 - v) * span))));
    const lines = [], fills = [];
    for (const r of plotted) {
      let d = "", last = 0, left = 0, right = 0, area = "";
      const accent = r.metric ? r.metric === metric : single === r;
      function closeRun() {
        if (area && accent && right > left) fills.push(area + "L" + right + " 160H" + left + "Z");
        area = "";
      }
      for (const p of r.series) {
        if (p.value === null) { closeRun(); last = 0; continue; }
        const px = 720 * (1 - (end - p.at) / span);
        const py = 160 * (1 - p.value / max);
        if (!last || p.at - last > 45000) { closeRun(); left = px.toFixed(2); }
        right = px.toFixed(2);
        const part = (area ? "L" : "M") + right + " " + py.toFixed(2) + "h0";
        d += part;
        area += part;
        last = p.at;
      }
      closeRun();
      const path = svg("path", { d, stroke: r.color, opacity: !focus || r.key === focus ? 1 : .12, "vector-effect": "non-scaling-stroke" });
      if (focus === r.key) lines.push(path); else lines.unshift(path);
    }
    if (fills.length && single) {
      const gradient = svg("linearGradient", { id: "trend-fill", x2: "0", y2: "1" },
        svg("stop", { "stop-color": single.color, "stop-opacity": ".28" }),
        svg("stop", { offset: "100%", "stop-color": single.color, "stop-opacity": ".015" }));
      lines.unshift(svg("defs", {}, gradient), svg("path", { d: fills.join(""), fill: "url(#trend-fill)" }));
    }
    plot.replaceChildren(...lines);
    marks.replaceChildren(...plotted.map(r => {
      const mark = el("i");
      mark.style.background = r.color;
      return mark;
    }));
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
      // Advance on successful samples only. A pause, connection loss or a
      // reader inspecting a point should never silently change the metric.
      if (cycleAt !== null && end >= cycleAt) {
        if (locked === null && cursor === null && !root.classList.contains("folded") && !root.hidden) {
          metric = metricKeys[(metricKeys.indexOf(metric) + 1) % metricKeys.length];
        }
        cycleAt = end + 15000;
      }
      update();
    },
  };
}
