// Both pages use the server ID to follow a host. Only the fragment crosses
// pages, so no host name or credential goes in a request URL.
import { el, icon, put, say } from "./dom.js";

export function hostLink(page, id) {
  return page + (id ? "#host=" + encodeURIComponent(id) : "");
}

export function createScope(onChange) {
  const select = el("select");
  const picker = el("label", "host-picker", icon("server").el, select, icon("chevron").el);
  let selected = new URLSearchParams(location.hash.slice(1)).get("host") || null;
  function set(key) {
    selected = key;
    history.replaceState(null, "", hostLink(location.pathname + location.search, key));
  }
  select.addEventListener("change", () => {
    set(select.value || null);
    onChange();
  });
  return {
    el: picker,
    clear() { set(null); },
    update(hosts, t) {
      // A link to one server must never silently show another server's work.
      // Keep its ID through temporary gaps and resume when it reappears.
      const missing = selected !== null && !hosts.some(h => h.key === selected);
      picker.hidden = !hosts.length && !missing;
      put(select, "aria-label", t.hosts);
      const single = hosts.length === 1 && !selected;
      const options = single ? [{ key: "", name: hosts[0].name }] : [{ key: "", name: t.allHosts }, ...hosts];
      select.disabled = single;
      if (missing) options.push({ key: selected, name: t.panel.missingHost });
      while (select.options.length > options.length) select.remove(select.options.length - 1);
      options.forEach(({ key, name }, i) => {
        if (!select.options[i]) select.add(new Option());
        put(select.options[i], "value", key);
        say(select.options[i], name);
      });
      if (select.value !== (selected ?? "")) select.value = selected ?? "";
      return selected;
    },
  };
}
