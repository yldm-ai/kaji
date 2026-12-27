// The interactive half of the page: reads the data, keeps the choices of the reader and hands the model to the view.
import { createHeader, createNotice, createSignIn } from "./controls.js";
import { duration } from "./model.js";
import { credentials, isPageToken, stored, tokenIn } from "./storage.js";
import { el } from "./dom.js";
import { createControl } from "./control.js";
import { createStatus, filters, sorts } from "./status.js";
import { pickLanguage, words } from "./words.js";

const every = 5000, slowest = 30000, patience = 20000, old = 20000;

const control = location.pathname.endsWith("/control");
const endpoint = control ? "control.json" : "status.json";

const prefsKey = "kaji-status"; // theme.js reads it too
function readPrefs() {
  let p = null;
  try { p = JSON.parse(stored.get("localStorage", prefsKey)); } catch { /* not ours */ }
  const pick = (value, among, otherwise) => (typeof value === "string" && Object.hasOwn(among, value) ? value : otherwise);
  return { language: pick(p?.language, words, ""), theme: pick(p?.theme, words.en.themes, "dark"), filter: pick(p?.filter, filters, "all"), sort: pick(p?.sort, sorts, "given") };
}
const prefs = readPrefs();
function choose(key, value) {
  prefs[key] = value;
  // Another tab may have changed the other choices.
  stored.set("localStorage", prefsKey, JSON.stringify({ ...readPrefs(), [key]: value }));
}

let language, t, clock;
let status = null, page = null, readAt = null; // the last reading
let request = null, timer = 0, failures = 0, paused = false;
let signedOut = false, denied = false, submitted = false, linkOnly = false;
let phase = "";

const header = createHeader({
  control,
  onRefresh: retry,
  onPause() {
    paused = !paused;
    halt();
    refresh();
    drawShell();
  },
  onLanguage(value) {
    choose("language", value);
    speak();
    draw();
  },
  onTheme(value) {
    choose("theme", value);
    applyTheme();
    drawShell();
  },
});
const lost = createNotice("ui-lost", retry);
const signIn = createSignIn(value => {
  const token = tokenIn(value);
  // A password that is not accepted here must not cross the network.
  if (!token || (linkOnly && !isPageToken(token))) {
    denied = token !== "";
    drawShell();
    signIn.focus();
    return;
  }
  enter(token);
});
function enter(token) {
  credentials.keep(token);
  failures = 0;
  denied = false;
  submitted = true;
  retry();
}

// takeFragment signs in with the token of a link. It must not stay in the address bar, the history or a shared address.
function takeFragment() {
  const token = location.hash.startsWith("#token=") && tokenIn(location.hash);
  if (token === false) return;
  history.replaceState(null, "", location.pathname + location.search);
  if (token) enter(token);
}
const loading = el("p", "ui-loading"), announcer = el("p", "ui-unseen");
const main = el("main", "ui-main", header.heading, lost.el, signIn.el, loading);
main.tabIndex = -1;
announcer.setAttribute("role", "status");

function speak() {
  language = pickLanguage(prefs.language, navigator.languages);
  t = words[language];
  // The region of the reader decides between 14:05 and 2:05 PM where it speaks the language of the page.
  clock = new Intl.DateTimeFormat(navigator.languages.find(l => l.slice(0, 2).toLowerCase() === language) || language, { hour: "2-digit", minute: "2-digit", second: "2-digit" });
  document.documentElement.lang = language;
  document.title = (control ? t.controlTitle : t.title) + " · Kaji";
}

function applyTheme() {
  if (prefs.theme === "auto") delete document.documentElement.dataset.theme;
  else document.documentElement.dataset.theme = prefs.theme;
}

// halt ends the reading under way, whose answer then counts for nothing.
function halt() {
  clearTimeout(timer);
  request?.abort();
  request = null;
}

function retry() {
  halt();
  refresh();
}

// read returns the status, or how the reader has to sign in. What the daemon refuses is forgotten; without it the page may still be open to this computer.
async function read(signal) {
  for (let refused = false; ; refused = true) {
    const token = credentials.current(), headers = {};
    // A header takes bytes only: this sends a password outside Latin-1 as the UTF-8 that the daemon compares.
    if (token) headers.Authorization = "Bearer " + String.fromCharCode(...new TextEncoder().encode(token));
    const resp = await fetch(endpoint, { headers, signal });
    if (resp.ok) return { status: await resp.json() };
    if (control && resp.status === 409) return { status: { unavailable: true } };
    if (resp.status !== 401) throw new Error(`${resp.status} ${resp.statusText}`);
    if (!token) return { refused, linkOnly: resp.headers.get("Kaji-Sign-In") === "link" };
    // An answer to a reading that was ended says nothing about the token kept since.
    signal.throwIfAborted();
    credentials.drop(token);
  }
}

async function refresh() {
  clearTimeout(timer);
  if (request || paused || document.hidden || (signedOut && !credentials.current())) return;
  const mine = request = new AbortController(), limit = setTimeout(() => mine.abort(new Error("no answer in time")), patience);
  drawShell();
  let wait = every, focusPassword = false;
  try {
    const next = await read(mine.signal);
    if (request !== mine) return;
    if (next.status) {
      // A successful HTTP response can still contain the last cached sample.
      // Measure how long we have seen it without relying on synchronized clocks.
      if (control || !next.status.collectedAt || next.status.collectedAt !== status?.collectedAt) readAt = new Date();
      status = next.status;
      signedOut = false;
    } else {
      focusPassword = !signedOut || submitted;
      ({ refused: denied, linkOnly } = next);
      signedOut = true;
      forget();
      wait = 0;
    }
    failures = 0;
    submitted = false;
  } catch (err) {
    if (request !== mine) return;
    console.error(err);
    wait = Math.min(slowest, every * 2 ** failures++);
  } finally {
    clearTimeout(limit);
  }
  request = null;
  // Scheduled before anything is drawn, so an error there cannot stop the page.
  if (wait) timer = setTimeout(refresh, wait);
  draw(true);
  if (focusPassword) signIn.focus();
}

// forget drops all that was read, also from the document: who has to sign in sees nothing of it.
function forget() {
  page?.dispose?.();
  page?.el.remove();
  header.scope.replaceChildren();
  page = status = readAt = null;
}

// age is how long ago the reading on the page was taken. After a pause, a lost connection or a sleeping computer it must not pass for the state of now.
const age = () => (readAt ? Date.now() - readAt : 0);

function drawShell() {
  const was = phase, time = readAt ? clock.format(readAt) : "", focused = document.activeElement;
  phase = signedOut ? "signin" : paused ? "paused" : failures ? "lost" : status ? "live" : "loading";
  const elapsed = age() > old ? duration(age() / 1000, t) : "";
  const frozen = phase === "live" && !!elapsed;
  const warning = phase === "lost" ? t.lost : frozen ? t.panel.frozen + " · " + elapsed : "";
  header.update({ phase, time, busy: Boolean(request), age: elapsed, language, theme: prefs.theme }, t);
  lost.update(warning, t.retry, request !== null);
  page?.warn?.(warning || (paused ? t.paused : ""));
  signIn.update({ error: denied ? t.denied : failures ? t.lost : "", denied, linkOnly, busy: request !== null }, t);
  loading.textContent = t.loading;
  const focusLeaves = (!warning && lost.el.contains(focused)) || (phase !== "signin" && signIn.el.contains(focused));
  lost.el.hidden = !warning;
  signIn.el.hidden = phase !== "signin";
  loading.hidden = phase !== "loading";
  document.getElementById("app").classList.toggle("ui-stale", phase === "lost" || age() > old);
  if (focusLeaves && phase !== "signin") was === "signin" ? main.focus({ preventScroll: true }) : header.focus();
  if (phase !== was) announcer.textContent = phase === "lost" ? t.lost : phase === "paused" ? t.paused : phase === "live" && was !== "loading" ? t.updated(time) : "";
}

function draw(hold = false) {
  drawShell();
  if (!status) return;
  if (!page) {
    page = control ? createControl() : createStatus(prefs, choose);
    main.append(page.el);
    header.scope.append(page.scope);
  }
  page.update(status, t, hold);
}

document.addEventListener("visibilitychange", refresh);
window.addEventListener("online", refresh);
window.addEventListener("hashchange", takeFragment);
document.addEventListener("keydown", e => {
  if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey || e.target.closest?.("input, select, textarea, [contenteditable]")) return;
  if (page?.focusSearch()) e.preventDefault();
});

setInterval(() => { if (!document.hidden && age() > old) drawShell(); }, 5000);

speak();
applyTheme();
document.getElementById("app").append(header.el, main, announcer);
draw();
takeFragment();
if (!request) refresh();
