// Spreadsheet readers may interpret a host name as a formula.
export function csv(records) {
  return records.map(row => row.map(v => {
    const text = typeof v === "string" && /^[\s=+@-]/.test(v) ? "'" + v : String(v);
    return '"' + text.replaceAll('"', '""') + '"';
  }).join(",")).join("\r\n");
}

export function downloadCSV(text, name) {
  const url = URL.createObjectURL(new Blob([text], { type: "text/csv;charset=utf-8" }));
  const a = Object.assign(document.createElement("a"), { href: url, download: name });
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
