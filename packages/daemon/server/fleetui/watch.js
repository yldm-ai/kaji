// Local warnings are separate from placement. They can add attention but
// never remove a daemon alert, change a cap or affect available slots.
import { el, button, icon, put, say } from "./dom.js";
import { stored } from "./storage.js";

const key = "kaji-fleet-warnings", metrics = ["cpu", "memory"];
const intervals = [0, 60, 300];

export function readRules(raw) {
  const rules = { cpu: 0, memory: 0, seconds: 0 };
  try {
    const saved = JSON.parse(raw);
    for (const name of metrics) {
      const value = saved?.[name];
      if (Number.isInteger(value) && value >= 1 && value <= 100) rules[name] = value;
    }
    if (intervals.includes(saved?.seconds)) rules.seconds = saved.seconds;
  } catch { /* Leave warnings off on first use or malformed preferences. */ }
  return rules;
}

export function warnings(host, at, rules) {
  if (["failed", "offline"].includes(host.state)) return [];
  const found = [];
  for (const m of host.metrics) {
    if (!metrics.includes(m.key) || !m.known || host.placement?.reason === m.key) continue;
    const limit = rules[m.key];
    if (!limit || m.value < limit || !Number.isFinite(m.value)) continue;
    let since = at;
    for (let i = m.series.length - 1; i >= 0; i--) {
      const p = m.series[i];
      if (!Number.isFinite(p.value) || p.value < limit || since - p.at > 30000 || p.at > since) break;
      since = p.at;
    }
    if (at - since >= rules.seconds * 1000) found.push({ key: m.key, limit, since });
  }
  return found;
}

export function createRules(apply) {
  let rules = readRules(stored.get("localStorage", key)), t;
  const name = el("span"), summary = el("summary", "", icon("filter").el, name, icon("chevron").el);
  const note = el("p"), fields = metrics.map(metric => {
    const label = el("span"), enabled = el("input"), input = el("input");
    enabled.type = "checkbox";
    Object.assign(input, { type: "number", min: "1", max: "100", required: true });
    enabled.addEventListener("change", () => { input.disabled = !enabled.checked; });
    return { metric, label, enabled, input, row: el("div", "rule-field", el("label", "", enabled, label), input, "%") };
  });
  const period = el("select", "", ...intervals.map(n => new Option("", n)));
  const save = button("save-rule", () => {
    if (fields.some(f => !f.input.reportValidity())) return;
    for (const f of fields) rules[f.metric] = f.enabled.checked ? f.input.valueAsNumber : 0;
    rules.seconds = Number(period.value);
    stored.set("localStorage", key, JSON.stringify(rules));
    root.open = false;
    apply();
  });
  const root = el("details", "rules", summary, note, ...fields.map(f => f.row), el("div", "rule-actions", period, save));
  function reset() {
    for (const f of fields) {
      f.enabled.checked = !!rules[f.metric];
      f.input.disabled = !f.enabled.checked;
      f.input.value = rules[f.metric] || (f.metric === "cpu" ? 70 : 80);
    }
    period.value = rules.seconds;
  }
  reset();
  root.addEventListener("toggle", () => { if (!root.open) reset(); });
  return {
    el: root, rules,
    update(texts) {
      t = texts;
      const active = metrics.filter(k => rules[k]).map(k => t[k] + " ≥ " + rules[k] + "%");
      if (active.length && rules.seconds) active.push(t.units.minute(rules.seconds / 60));
      say(name, [t.watchRules, ...active].join(" · "));
      say(note, t.watchNote);
      for (const f of fields) {
        say(f.label, t[f.metric]);
        put(f.input, "aria-label", t[f.metric] + " %");
      }
      put(period, "aria-label", t.watchDuration);
      intervals.forEach((n, i) => say(period.options[i], n ? t.watchFor(t.units.minute(n / 60)) : t.watchNow));
      say(save, t.apply);
    },
  };
}
