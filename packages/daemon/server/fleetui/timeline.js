// The daemon records placement decisions even when no browser is open.
// This is independent of the page's log of alerts (which also knows rollouts).
import { duration } from "./model.js";
import { button, el, icon, keyed, put, say } from "./dom.js";
import { picker } from "./controls.js";
import { hostLink } from "./scope.js";
import { csv, downloadCSV } from "./csv.js";

const categories = ["ready", "offline", "cpu", "memory", "sessions", "disk", "other", "idle", "gap"];
const ranges = [1, 6, 24];

// Count a host once in an hour, even when it crossed several limits.
export function hourlyImpact(report) {
  const step = (report.end - report.start) / 24;
  return Array.from({ length: 24 }, (_, i) => {
    const start = report.start + i * step, end = start + step;
    let observed = 0, affected = 0;
    for (const row of report.rows) {
      let seen = false;
      for (const span of row.spans) {
        if (span.to <= start || span.from >= end && !(i === 23 && span.from === end)) continue;
        seen = true;
        if (span.issue) { affected++; break; }
      }
      if (seen) observed++;
    }
    return { start, observed, affected };
  });
}

function category(reason) {
  if (!reason) return "ready";
  if (["draining", "taint", "off", "no_slot"].includes(reason)) return "idle";
  if (["offline", "no_answer"].includes(reason)) return "offline";
  return ["cpu", "memory", "sessions", "disk"].includes(reason) ? reason : "other";
}

// Use only observed time. A span that touches a gap has no known recovery.
export function timeline(hosts, at, hours) {
  const end = Math.floor(at / 1000), width = hours * 3600, start = end - width;
  const incidents = [];
  const rows = hosts.map(host => {
    const history = host.placementHistory || [], spans = [];
    let seconds = 0, observed = 0;
    history.forEach((s, i) => {
      if (!Number.isFinite(s.start) || !Number.isFinite(s.end) || s.end < s.start || s.end <= start || s.start > end) return;
      const from = Math.max(s.start, start), to = Math.min(s.end, end);
      const kind = category(s.reason), issue = kind !== "ready" && kind !== "idle";
      const next = history[i + 1];
      const state = next && next.start === s.end ? "ended" : !next && end - s.end <= 30 ? "ongoing" : "interrupted";
      const span = { ...s, host, kind, state, from, to, issue, seconds: to - from,
        key: JSON.stringify([host.key, s.start, i]), left: (from-start)/width, width: (to-from)/width };
      spans.push(span);
      observed += span.seconds;
      if (issue) {
        incidents.push(span);
        seconds += span.seconds;
      }
    });
    return { host, key: host.key, spans, seconds, observed };
  });
  return { rows, incidents, start, end };
}

export function selectIncidents(items, host, cause, sort) {
  return items.filter(s => (!host || s.host.key === host) && (!cause || cause === s.kind))
    .sort((a, b) => (sort === "longest" ? b.seconds - a.seconds : 0) || b.start - a.start);
}

export function incidentCSV(items) {
  const iso = at => new Date(at * 1000).toISOString();
  return csv([["host", "reason", "first_observed", "window_start", "window_end", "seconds_in_window", "state", "initial_value", "limit", "unit"],
    ...items.map(s => [s.host.name, s.reason, iso(s.start), iso(s.from), iso(s.to), s.seconds, s.state,
      s.value ?? "", s.limit ?? "", unit(s.kind)])]);
}

const unit = kind => ({ cpu: "%", memory: "%", disk: "GiB", sessions: "sessions" })[kind] || "";
const reading = s => {
  const suffix = s.kind === "sessions" ? "" : unit(s.kind);
  return s.value == null ? "–" : s.value + suffix + (s.limit ? " / " + s.limit + suffix : "");
};

export function createTimeline(toggle, showHost) {
  let t, data, clock, visible, selected = null, cause = null, hours = 24, sort = "recent", limit = 25;
  const label = el("span"), total = el("b"), summary = el("span");
  const spark = el("span", "hourly", ...Array.from({ length: 24 }, () => el("i")));
  const launch = button("timeline-launch", toggle, icon("clock").el, label, spark, total, summary, icon("chevron").el);
  const title = el("h2"), legend = el("div", "timeline-legend"), tracks = el("div", "tracks");
  const range = ranges.map(n => button("", () => { hours = n; limit = 25; draw(); }));
  const head = el("div", "timeline-head", title, el("div", "switch", ...range));
  const ticks = el("div", "timeline-ticks", ...Array.from({length: 5}, () => el("span")));
  const axis = el("div", "lane axis", el("span"), ticks, el("span"));
  const keys = categories.map(kind => {
    const text = el("span"), selectable = !["ready", "idle", "gap"].includes(kind);
    const dot = el("i");
    dot.dataset.kind = kind;
    const item = selectable ? button("", () => { cause = cause === kind ? null : kind; limit = 25; draw(); }, dot, text)
      : el("span", "", dot, text);
    legend.append(item);
    return { kind, item, text, selectable };
  });
  const rowParts = new Map(), listParts = new Map(), list = el("div", "incident-list");
  const order = picker("sort", ["recent", "longest"], v => { sort = v; limit = 25; draw(); });
  const download = button("export", () => downloadCSV(incidentCSV(visible), "kaji-incidents-" + hours + "h.csv"), icon("download").el);
  const count = el("h3"), clear = button("clear-incident", () => { selected = cause = null; limit = 25; draw(); }, icon("close").el, el("span"));
  const bar = el("div", "incident-tools", count, clear, order.el, download);
  const columns = el("div", "period-row period-labels", ...Array.from({length: 6}, () => el("span")));
  const more = button("show-more", () => { limit += 25; draw(); });
  const note = el("p", "timeline-note"), empty = el("p", "timeline-empty");
  const panel = el("section", "timeline", head, legend, axis, tracks, note, bar, columns, list, empty, more);

  function lane() {
    let key;
    const name = el("b"), line = el("span", "strip"), amount = el("span");
    const row = button("lane", () => { selected = selected === key ? null : key; limit = 25; draw(); }, name, line, amount);
    return {
      el: row,
      update(r) {
        key = r.key;
        say(name, r.host.name);
        put(row, "aria-pressed", String(selected === key));
        put(row, "aria-label", [r.host.name, t.history.observed, duration(r.observed, t), t.history.affected, duration(r.seconds, t)].join(" · "));
        say(amount, r.spans.length ? duration(r.seconds, t) : "–");
        line.replaceChildren(...r.spans.map(s => {
          const piece = el("i");
          piece.dataset.kind = s.kind;
          piece.style.left = s.left * 100 + "%";
          piece.style.width = s.width * 100 + "%";
          piece.classList.toggle("dim", !!cause && cause !== s.kind);
          piece.title = [r.host.name, reason(s), interval(s), duration(s.seconds, t)].join(" · ");
          return piece;
        }));
      },
    };
  }

  function reason(s) {
    return Object.hasOwn(t.reasons, s.reason) ? t.reasons[s.reason] : t.history[s.kind];
  }
  function interval(s) {
    return clock.format(s.from * 1000) + " – " + (s.state === "ongoing" ? t.history.ongoing : clock.format(s.to * 1000));
  }
  function createItem() {
    let host;
    const name = button("period-host", () => showHost(host)), badge = el("span", "period-reason"), times = el("span");
    const elapsed = el("strong"), value = el("span"), work = el("a", "jump", el("span"), icon("arrow").el);
    const row = el("div", "period-row", name, badge, times, elapsed, value, work);
    return {
      el: row,
      update(s) {
        host = s.host;
        say(name, host.name);
        put(name, "title", host.name + " · " + t.panel.inspectHost);
        say(badge, reason(s));
        badge.dataset.kind = s.kind;
        say(times, interval(s) + (s.state === "interrupted" ? " · " + t.history.interrupted : ""));
        put(times, "title", new Date(s.start * 1000).toLocaleString(document.documentElement.lang));
        say(elapsed, duration(s.seconds, t));
        say(value, reading(s));
        work.hidden = !host.serverId;
        work.href = hostLink("control", host.serverId);
        say(work.firstChild, t.panel.viewWork);
      },
    };
  }

  function draw() {
    clock = new Intl.DateTimeFormat(document.documentElement.lang, { hour: "2-digit", minute: "2-digit", second: hours === 1 ? "2-digit" : undefined, hourCycle: "h23" });
    const h = t.history, report = timeline(data.hosts, data.at, hours);
    if (!report.rows.some(r => r.key === selected)) selected = null;
    say(title, h.title);
    range.forEach((b,i) => { say(b, t.units.hour(ranges[i])); put(b, "aria-pressed", String(hours === ranges[i])); });
    for (const {kind, text, item, selectable} of keys) {
      say(text, h[kind]);
      if (selectable) put(item, "aria-pressed", String(cause === kind));
    }
    say(axis.firstChild, t.hosts);
    say(axis.lastChild, h.affected);
    Array.from(ticks.children).forEach((tick,i) => say(tick, clock.format((report.start + hours * 900 * i) * 1000)));
    keyed(tracks, rowParts, report.rows, lane, (part, row) => part.update(row));
    say(note, h.note);
    visible = selectIncidents(report.incidents, selected, cause, sort);
    say(count, h.incidents + " · " + visible.length);
    clear.hidden = !selected && !cause;
    say(clear.lastChild, t.reset);
    order.update(t.sort, h, sort);
    put(download, "title", h.export);
    put(download, "aria-label", h.export);
    download.disabled = !visible.length;
    [t.hosts,h.cause,h.interval,h.affected,h.initial,""].forEach((v,i) => say(columns.children[i], v));
    columns.hidden = !visible.length;
    keyed(list, listParts, visible.slice(0,limit), createItem, (part,s) => part.update(s));
    more.hidden = visible.length <= limit;
    say(more, h.more);
    empty.hidden = !!visible.length;
    say(empty, !report.rows.some(r => r.spans.length) ? t.panel.noSamples : h.clean);
  }

  return {
    launch, panel,
    select(key) {
      selected = key;
      cause = null;
      hours = 24;
      limit = 25;
      draw();
      launch.focus();
      launch.scrollIntoView({ block: "nearest" });
    },
    update(hosts, at, texts, expanded) {
      data = {hosts, at};
      t = texts;
      const all = timeline(hosts, at, 24);
      const available = all.rows.some(r => r.spans.length);
      launch.hidden = !available && !expanded;
      panel.hidden = !expanded;
      put(launch, "aria-expanded", String(expanded));
      say(label, expanded ? t.panel.resumeLive : t.history.open);
      total.hidden = summary.hidden = spark.hidden = expanded;
      if (available && !expanded) {
        const time = new Intl.DateTimeFormat(document.documentElement.lang, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
        hourlyImpact(all).forEach(({ start, observed, affected }, i) => {
          const bar = spark.children[i];
          bar.dataset.kind = affected ? "issue" : observed ? "normal" : "missing";
          bar.style.height = (affected ? 6 + 14 * affected / observed : 4) + "px";
          bar.title = time.format(start * 1000) + " · " + (observed ? t.history.impact + " " + affected + "/" + observed : t.history.gap);
        });
      }
      say(total, String(all.incidents.length));
      say(summary, t.history.incidents);
      if (expanded) {
        draw();
      }
    },
  };
}
