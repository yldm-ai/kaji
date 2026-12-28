import type { Content } from "./pages";
import type { Texts } from "./texts";

// The two public CDNs that a visual may take scripts from (protocol.VisualCSP).
const CDNS = "https://cdn.jsdelivr.net https://unpkg.com";

// A shared page is somebody else's. Its document and the frame it stands in have origins of their own, and under this policy it can load nothing but styles, fonts and scripts of the two CDNs: pictures come only from the page itself, which is where it is narrower than the policy of the card in Kaji. No policy stops WebRTC, which browsers leave open to every page with scripts, so the line below the page warns against typing a password.
const CONTENT_POLICY = [
  "sandbox allow-scripts",
  "default-src 'none'",
  "img-src data:",
  `style-src 'unsafe-inline' ${CDNS}`,
  `font-src data: ${CDNS}`,
  "media-src data:",
  `script-src 'unsafe-inline' ${CDNS}`,
  "connect-src 'none'",
  "form-action 'none'",
  "base-uri 'none'",
  "frame-ancestors 'none'",
].join("; ");

const FORM_POLICY =
  "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'";

const escapeHTML = (text: string): string =>
  text.replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;").replaceAll('"', "&quot;");

/** SECURITY_HEADERS go with every answer. Nothing is cached, so that a page is gone for everybody when sharing stops. */
export const SECURITY_HEADERS = {
  "cache-control": "no-store",
  "cross-origin-opener-policy": "same-origin",
  "cross-origin-resource-policy": "same-origin",
  "permissions-policy": "camera=(), clipboard-read=(), display-capture=(), geolocation=(), microphone=(), usb=()",
  "referrer-policy": "no-referrer",
  "strict-transport-security": "max-age=31536000",
  "x-content-type-options": "nosniff",
  "x-frame-options": "DENY",
  "x-robots-tag": "noindex, nofollow, noarchive",
};

const STYLE = `:root{color-scheme:light dark;font:15px/1.5 system-ui,sans-serif}*{box-sizing:border-box}body{margin:0;min-height:100dvh;display:flex;flex-direction:column;background:Canvas;color:CanvasText}`;

const FORM_STYLE = `main{margin:auto;width:min(360px,100% - 32px);padding:24px 0}h1{font-size:19px;margin:0 0 12px}p{margin:0 0 12px}label{display:block;margin:0 0 12px}input,textarea,select,button{display:block;width:100%;margin-top:4px;padding:9px 10px;font:inherit;border:1px solid GrayText;border-radius:8px;background:Field;color:FieldText}button{margin-top:16px;border-color:CanvasText;background:CanvasText;color:Canvas;cursor:pointer}[role=alert]{color:light-dark(#b42318,#ff9a8f)}`;

function page(t: Texts, title: string, style: string, body: string, status: number, policy: string): Response {
  const html = `<!doctype html><html lang="${t.lang}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>${escapeHTML(title)}</title><style>${STYLE}${style}</style></head><body>${body}</body></html>`;
  return new Response(html, {
    status,
    headers: {
      ...SECURITY_HEADERS,
      "content-type": "text/html; charset=utf-8",
      "content-security-policy": policy,
      vary: "accept-language",
    },
  });
}

/** contentPage shows what was shared in a frame. A frame made of text inherits the policy around it, whatever the page says itself, and that policy lets it load no other address. */
export function contentPage(t: Texts, id: string, content: Content): Response {
  const title = escapeHTML(content.title);
  return page(
    t,
    content.title,
    "iframe{flex:1;width:100%;border:0}footer{display:flex;justify-content:space-between;gap:16px;padding:6px 14px;font-size:12px;border-top:1px solid color-mix(in srgb,CanvasText 15%,transparent)}a{color:inherit}",
    `<iframe sandbox="allow-scripts" referrerpolicy="no-referrer" title="${title}" srcdoc="${escapeHTML(content.html)}"></iframe><footer><span>${t.madeBy}</span><a href="/report/${id}" rel="nofollow">${t.report}</a></footer>`,
    200,
    CONTENT_POLICY,
  );
}

export function passcodePage(t: Texts, error: string, status: number): Response {
  return page(
    t,
    t.passcode,
    FORM_STYLE,
    `<main><form method="post"><label>${t.passcode}<input name="passcode" type="password" autocomplete="off" required autofocus></label>${error === "" ? "" : `<p role="alert">${error}</p>`}<button>${t.open}</button></form></main>`,
    status,
    FORM_POLICY,
  );
}

export function reportPage(t: Texts): Response {
  const reasons = Object.entries(t.reasons).map(([id, text]) => `<option value="${id}">${text}</option>`);
  return page(
    t,
    t.reportTitle,
    FORM_STYLE,
    `<main><h1>${t.reportTitle}</h1><form method="post"><select name="reason" aria-label="${t.reportTitle}">${reasons.join("")}</select><label style="margin-top:12px">${t.details}<textarea name="details" rows="5" maxlength="1000"></textarea></label><button>${t.send}</button></form></main>`,
    200,
    FORM_POLICY,
  );
}

export function messagePage(t: Texts, title: string, text: string, status: number): Response {
  return page(
    t,
    title,
    FORM_STYLE,
    `<main><h1>${title}</h1>${text === "" ? "" : `<p>${text}</p>`}</main>`,
    status,
    FORM_POLICY,
  );
}
