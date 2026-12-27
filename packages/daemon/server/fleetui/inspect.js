import { lookupCommand, pullRequestURL, relatedWork } from "./control-model.js";
import { button, el, icon, put, say } from "./dom.js";
import { hostLink } from "./scope.js";

const join = (...parts) => parts.filter(Boolean).join(" · ");
const date = at => Date.parse(at) > 0 ? new Date(at).toLocaleString(document.documentElement.lang, { dateStyle: "short", timeStyle: "short" }) : "";
const names = (kind, t) => kind === "sessions" ? t.sessions : t.work[kind];

function copyable(text, t) {
  const code = el("code", "", text), label = el("span", "", t.copy);
  const copy = button("copy", async () => {
    try {
      await navigator.clipboard.writeText(text);
      say(label, t.copied);
    } catch {
      // The clipboard API is unavailable on plain HTTP outside loopback.
      const selection = window.getSelection();
      selection.selectAllChildren(code);
      say(label, t.manual);
    }
    setTimeout(() => say(label, t.copy), 2200);
  }, icon("copy").el, label);
  return el("div", "snippet", code, copy);
}

function request(pr, t) {
  const href = pullRequestURL(pr.url);
  const text = href ? href.slice(19).replace("/pull/", " #") : pr.number ? "#" + pr.number : "";
  if (!text) return null;
  const ref = el(href ? "a" : "span", "", text);
  if (href) Object.assign(ref, { href, target: "_blank", rel: "noopener noreferrer" });
  const checks = { passed: t.panel.passed, failed: t.work.states.failed, pending: t.work.states.waiting }[pr.checks];
  return el("div", "request", icon("branch").el, ref, el("span", "", join(t.work[pr.state], checks, pr.version)));
}

export function progressBar(percent, label) {
  const bar = el("progress");
  bar.max = 100;
  bar.value = percent;
  put(bar, "aria-label", label);
  return el("div", "progress", bar, el("b", "", percent + "%"));
}

export function hostSummary(h, t) {
  const link = el("a", "jump", h.name, icon("arrow").el);
  link.href = hostLink("status", h.key);
  const status = el("span", "", h.online ? t.online : t.offline);
  return el("div", "capacity-row", el("div", "host-title", link, status), el("p", "", h.capacity),
    h.warning && el("strong", "", h.warning), h.action, h.error && el("p", "error", h.error));
}

export function createInspector(navigate, togglePin, toggleDefer) {
  const header = el("span"), pinText = el("span"), content = el("div", "inspect-body");
  let key, last = "";
  const dialog = el("dialog", "sheet");
  const close = button("close", () => dialog.close(), icon("close").el);
  const pin = button("pin", () => togglePin(key), icon("pin").el, pinText);
  const head = el("div", "inspect-head", header, pin, close);
  const warning = el("p", "sheet-warning");
  warning.hidden = true;
  const panel = el("aside", "inspect", head, warning, content), dock = el("div", "dock", panel);
  const mobile = matchMedia("(max-width: 1000px)");
  function arrange() {
    if (mobile.matches) dialog.append(panel);
    else {
      if (dialog.open) dialog.close();
      dock.append(panel);
    }
  }
  arrange();
  const events = new AbortController();
  mobile.addEventListener("change", arrange, { signal: events.signal });
  dialog.addEventListener("click", e => { if (e.target === dialog) dialog.close(); });
  return {
    dock, dialog,
    warn(message) {
      say(warning, message);
      warning.hidden = !message;
    },
    dispose() { events.abort(); dialog.close(); },
    show() { if (mobile.matches && !dialog.open) dialog.showModal(); },
    update(row, model, texts, pins) {
      const t = texts.panel, w = texts.work;
      if (!row) {
        dialog.close();
        pin.hidden = true;
        say(header, t.capacity);
        const empty = JSON.stringify([document.documentElement.lang, model.hosts]);
        if (last !== empty) content.replaceChildren(...model.hosts.map(h => hostSummary(h, texts)));
        last = empty;
        return;
      }
      key = row.key;
      const pinned = pins.has(key);
      pin.hidden = false;
      put(pin, "aria-pressed", String(pinned));
      say(pinText, pinned ? t.unpin : t.pin);
      put(close, "aria-label", t.close);
      say(header, names(row.kind, texts) + " / " + texts.details);
      put(dialog, "aria-label", header.textContent);
      const host = model.hosts.find(h => h.key === row.host);
      const related = relatedWork(model, row);
      // Wait ages change every reading. Keep the command, selection and
      // focused copy button in place while the reader works with them.
      const { age, alert, wait, search, info, ...stable } = row;
      const stamp = JSON.stringify([document.documentElement.lang, stable, !!(alert || wait), host, related.map(r => [r.key, r.title, r.label])]);
      if (last === stamp) {
        const elapsed = content.querySelector(".wait span");
        if (elapsed) say(elapsed, alert || wait);
        return;
      }
      last = stamp;
      const facts = el("dl", "properties");
      const fact = (label, value) => { if (value) facts.append(el("div", "", el("dt", "", label), el("dd", "", value))); };
      fact(w.waitingFor, row.waitingFor);
      fact(texts.hosts, host?.name);
      fact(t.provider, row.provider);
      fact(t.repository, row.repository);
      fact(t.branch, row.branch);
      fact(t.phase, w.phases[row.phase] || row.phase);
      fact(t.started, date(row.created));
      fact(row.kind === "tasks" ? t.registered : t.recent, date(row.changed));
      fact(t.deadline, date(row.eta));
      fact(t.ended, date(row.ended));
      const parts = [el("span", "status-badge", join(row.label, row.old && w.last)), el("h2", "", row.title)];
      if (row.inbox) {
        const h = texts.history;
        const action = button("defer-work", () => toggleDefer(row), icon("clock").el, row.until ? h.restore : h.snooze);
        const text = row.until ? h.deferHint + " · " + date(new Date(row.until).toISOString()) : row.inbox.description;
        parts.push(el("div", "defer-box", el("b", "", text), action));
      }
      panel.dataset.tone = row.old ? "old" : row.state;
      if (alert || wait) parts.push(el("p", "wait", icon("clock").el, el("span", "", alert || wait)));
      if (row.note) parts.push(el("p", "note", row.note));
      if (row.percent != null) parts.push(progressBar(row.percent, t.progress));
      parts.push(facts);
      if (row.tests) parts.push(el("h3", "", t.testResults), el("p", "", join(t.passed + " " + row.tests.passed, w.states.failed + " " + row.tests.failed, t.skipped + " " + row.tests.skipped)));
      const prs = (row.prs || []).map(pr => request(pr, texts)).filter(Boolean);
      if (prs.length) parts.push(el("h3", "", t.changes), ...prs);
      if (related.length) {
        parts.push(el("h3", "", t.related));
        for (const r of related) parts.push(button("related", () => navigate(r), el("span", "", names(r.kind, texts), el("b", "", r.title)), icon("arrow").el));
      }
      if (row.session) parts.push(el("h3", "", t.sessionId), copyable(row.session, t));
      if (row.record) parts.push(el("h3", "", t.taskId), copyable(row.record, t));
      const command = lookupCommand(row);
      if (command) parts.push(el("h3", "", icon("terminal").el, t.lookup), copyable(command, t));
      if (host) {
        const link = el("a", "jump", t.inspectHost, icon("arrow").el);
        link.href = hostLink("status", host.key);
        parts.push(el("div", "capacity-row", link, el("p", "", host.capacity), host.warning && el("strong", "", host.warning), host.action, host.error));
      }
      content.replaceChildren(...parts);
    },
  };
}
