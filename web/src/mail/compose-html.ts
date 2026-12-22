import DOMPurify from "dompurify";

import { downloadUrl, type Email } from "./jmap";

// The HTML of messages written here. A draft's body is kept as it is sent:
// one <div> a line, formatting as inline styles, and images as "cid:". The
// message answered is kept apart (see Quote), so that its layout goes out
// as it came, whatever the editor can show.

/** An image shown in the text; `cid` names it in the HTML. */
export interface InlineFile {
  cid: string;
  blobId: string;
  name: string;
  type: string;
  size: number;
}

/** The message answered or forwarded, below what is typed. */
export interface Quote {
  /** The whole block as sent, header line included. */
  html: string;
  /** The same as plain text, with blank lines before it. */
  text: string;
  /** The message to show it from; without one, the saved draft. */
  emailId?: string;
}

const LINE = '<div dir="auto">';
export const EMPTY_LINE = `${LINE}<br></div>`;
const BAR = "margin:0 0 0 .8ex;border-left:1px solid #ccc;padding-left:1ex";
export const SIGNATURE = "gmail_signature";
const QUOTE = "gmail_quote";

export function escapeHtml(s: string): string {
  return s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
}

/** Escaped text that keeps its spacing. */
function spaced(s: string): string {
  return escapeHtml(s.replace(/\t/g, "    "))
    .replace(/ {2}/g, "&nbsp; ")
    .replace(/^ | $/g, "&nbsp;");
}

/** Plain text as HTML, a <div> a line, with web addresses as links. */
export function textToHtml(text: string): string {
  if (!text) return "";
  return text
    .replace(/\r\n?/g, "\n")
    .split("\n")
    .map((line) => {
      let out = "";
      let last = 0;
      for (const m of line.matchAll(/https?:\/\/[^\s<>"，。；：！？、）】》」]+/gi)) {
        const url = m[0].replace(/[.,;:!?)']+$/, "");
        out += `${spaced(line.slice(last, m.index))}<a href="${escapeHtml(url)}">${escapeHtml(url)}</a>`;
        last = m.index + url.length;
      }
      out += spaced(line.slice(last));
      return `${LINE}${out || "<br>"}</div>`;
    })
    .join("");
}

/**
 * HTML in a document of its own, in which nothing loads or runs. Under the
 * page's CSP its elements have a style attribute but an empty `.style`.
 */
export function inert(html: string): HTMLElement {
  return new DOMParser().parseFromString(`<body>${html}`, "text/html").body;
}

/** Mail HTML without what could run; "cid:" images and styles stay. */
export function sanitize(html: string): string {
  return DOMPurify.sanitize(html, {
    USE_PROFILES: { html: true },
    FORCE_BODY: true,
    ALLOW_DATA_ATTR: false,
    FORBID_TAGS: ["form", "input", "button", "textarea", "select", "option", "dialog", "audio", "video", "picture", "source", "track"],
  });
}

const BLOCKS = new Set("address article aside blockquote center dd div dl dt fieldset figure footer form h1 h2 h3 h4 h5 h6 header hr li main nav ol p pre section table tbody tfoot thead tr ul".split(" "));
const HIDDEN = new Set(["style", "script", "head", "title", "template"]);

/** What HTML says, as plain text: lists with their marks, quotes with "> ", links with their address. */
export function htmlText(html: string): string {
  return lines(inert(html))
    .map((l) => l.replace(/\u00a0/g, " "))
    .join("\n");
}

function lines(root: Node): string[] {
  const out: string[] = [];
  let cur = "";
  const flush = () => {
    if (cur.trimEnd() || cur.includes("\u00a0")) out.push(cur.replace(/ +$/, ""));
    cur = "";
  };
  const walk = (parent: Node) => {
    for (const n of parent.childNodes) {
      if (n.nodeType === 3) {
        const s = (n.nodeValue ?? "").replace(/[ \t\r\n]+/g, " ");
        cur += !cur || cur.endsWith(" ") ? s.replace(/^ /, "") : s;
        continue;
      }
      if (n.nodeType !== 1) continue;
      const el = n as HTMLElement;
      const tag = el.localName;
      if (HIDDEN.has(tag)) continue;
      if (tag === "br") {
        out.push(cur.replace(/ +$/, ""));
        cur = "";
      } else if (tag === "img") {
        const alt = el.getAttribute("alt")?.trim();
        if (alt) cur += `[${alt}]`;
      } else if (tag === "hr") {
        flush();
        out.push("----");
      } else if (tag === "a") {
        const before = cur.length;
        walk(el);
        const href = el.getAttribute("href") ?? "";
        const shown = cur.slice(before).trim();
        if (/^https?:/i.test(href) && shown && !same(shown, href)) cur += ` <${href}>`;
      } else if (tag === "td" || tag === "th") {
        walk(el);
        if (cur && !cur.endsWith(" ")) cur += " ";
      } else if (BLOCKS.has(tag)) {
        flush();
        let inner = lines(el);
        if (tag === "blockquote") inner = inner.map((l) => (l.startsWith(">") ? `>${l}` : `> ${l}`));
        if (tag === "li") {
          const list = el.parentElement;
          const nth = list ? [...list.children].filter((c) => c.localName === "li").indexOf(el) : 0;
          const mark = list?.localName === "ol" ? `${(Number(list.getAttribute("start")) || 1) + nth}. ` : "- ";
          inner = (inner.length ? inner : [""]).map((l, i) => (i ? " ".repeat(mark.length) : mark) + l);
        }
        out.push(...inner);
        if (tag === "p" && inner.length && el.nextElementSibling) out.push("");
      } else {
        walk(el);
      }
    }
  };
  walk(root);
  flush();
  return out;
}

function same(shown: string, href: string): boolean {
  const bare = (u: string) => u.replace(/^https?:\/\//i, "").replace(/\/$/, "").toLowerCase();
  return bare(shown) === bare(href);
}

/** The images a piece of HTML shows, by lowercase cid. */
export function shownCids(html: string): Set<string> {
  const out = new Set<string>();
  for (const img of inert(html).querySelectorAll("img")) {
    const cid = cidOf(img.getAttribute("src"));
    if (cid) out.add(cid.toLowerCase());
  }
  return out;
}

function cidOf(src: string | null): string | null {
  if (!src || !/^cid:/i.test(src)) return null;
  const id = src.slice(4).replace(/^<|>$/g, "");
  try {
    return decodeURIComponent(id);
  } catch {
    return id;
  }
}

/** Without the images named by `files`, as when they cannot go along. */
export function dropImages(html: string, files: InlineFile[]): string {
  if (!files.length) return html;
  const gone = new Set(files.map((f) => f.cid.toLowerCase()));
  const body = inert(html);
  for (const img of body.querySelectorAll("img")) {
    const cid = cidOf(img.getAttribute("src"));
    if (cid && gone.has(cid.toLowerCase())) img.remove();
  }
  return body.innerHTML;
}

/** A message's body as clean HTML, and the images it shows. */
export function originalHtml(email: Email): { html: string; inline: InlineFile[] } {
  let html = "";
  for (const p of email.htmlBody ?? []) {
    const value = p.partId ? email.bodyValues?.[p.partId]?.value : undefined;
    if (p.type === "text/html" && value) html += sanitize(value);
    else if (p.type === "text/plain" && value) html += textToHtml(value.replace(/\s+$/, ""));
    else if (p.type.startsWith("image/") && p.cid) html += `<div><img src="cid:${escapeHtml(p.cid)}" alt="${escapeHtml(p.name ?? "")}"></div>`;
  }
  const byCid = new Map<string, InlineFile>();
  for (const p of [...(email.attachments ?? []), ...(email.htmlBody ?? [])]) {
    if (p.cid && p.blobId && p.type.startsWith("image/")) byCid.set(p.cid.toLowerCase(), { cid: p.cid, blobId: p.blobId, name: p.name ?? "image", type: p.type, size: p.size });
  }
  const body = inert(html);
  const inline = new Map<string, InlineFile>();
  for (const img of body.querySelectorAll("img")) {
    const cid = cidOf(img.getAttribute("src"));
    if (cid === null) continue;
    const file = byCid.get(cid.toLowerCase());
    if (!file) img.remove();
    else {
      img.setAttribute("src", `cid:${file.cid}`);
      inline.set(file.cid, file);
    }
  }
  return { html: body.innerHTML, inline: [...inline.values()] };
}

/** The block that goes below a reply (set off with a bar) or a forward (as it is). */
export function quoteHtml(header: string[], html: string, barred: boolean): string {
  const inner = barred ? `<blockquote style="${BAR}">${html}</blockquote>` : html;
  // Mail apps fold a "gmail_quote" away when they show the conversation.
  return `<div class="${QUOTE}"><div dir="auto">${header.map(escapeHtml).join("<br>")}</div><br>${inner}</div>`;
}

/** What is sent as the HTML body. */
export function wireHtml(body: string, quote: Quote | null): string {
  return quote ? `${body || EMPTY_LINE}<br>${quote.html}` : body || EMPTY_LINE;
}

/** Takes a saved draft's HTML apart again: what was typed, and the message below it. */
export function splitQuote(html: string): { body: string; quote: Quote | null } {
  const root = inert(html);
  const el = root.lastElementChild;
  if (!el?.classList.contains(QUOTE)) return { body: root.innerHTML, quote: null };
  for (let after = el.nextSibling; after; after = after.nextSibling) if (after.textContent?.trim()) return { body: root.innerHTML, quote: null };
  while (el.nextSibling) el.nextSibling.remove();
  el.remove();
  while (root.lastChild && ((root.lastChild.nodeType === 3 && !root.lastChild.nodeValue?.trim()) || (root.lastChild as Element).localName === "br")) root.lastChild.remove();
  return { body: root.innerHTML, quote: { html: el.outerHTML, text: `\n\n${htmlText(el.outerHTML)}\n` } };
}

/** The quoted message as part of the text, to write between its lines. */
export function unwrapQuote(quote: Quote): string {
  const root = inert(quote.html);
  return EMPTY_LINE + (root.firstElementChild?.innerHTML ?? "");
}

/** The sizes offered, as Gmail names them; the first is none. */
export const FONT_SIZES = { small: "x-small", normal: "", large: "large", huge: "xx-large" } as const;

const OLD_SIZES = ["", "x-small", "small", "", "large", "x-large", "xx-large", "xx-large"];
const HEADINGS: Record<string, string> = { h1: "xx-large", h2: "large", h3: "large" };

/**
 * HTML made ready for the editor: "cid:" images show from where they are
 * kept, <font> and headings become styled text, and images that cannot be
 * sent go.
 */
export function editorHtml(html: string, accountId: string, files: InlineFile[]): string {
  const body = inert(html);
  const byCid = new Map(files.map((f) => [f.cid.toLowerCase(), f]));
  for (const img of body.querySelectorAll("img")) {
    const cid = cidOf(img.getAttribute("src")) ?? img.getAttribute("data-cid");
    const file = cid ? byCid.get(cid.toLowerCase()) : undefined;
    if (!file) {
      img.remove();
      continue;
    }
    img.setAttribute("src", inlineUrl(accountId, file));
    img.setAttribute("data-cid", file.cid);
  }
  const swap = (el: Element, tag: string, style: string) => {
    const next = body.ownerDocument.createElement(tag);
    if (style) next.setAttribute("style", style);
    next.append(...el.childNodes);
    return next;
  };
  for (const el of body.querySelectorAll("font")) {
    const style = [
      el.getAttribute("color") && `color:${el.getAttribute("color")}`,
      el.getAttribute("face") && `font-family:${el.getAttribute("face")}`,
      OLD_SIZES[Number(el.getAttribute("size"))] && `font-size:${OLD_SIZES[Number(el.getAttribute("size"))]}`,
      el.getAttribute("style"),
    ];
    el.replaceWith(swap(el, "span", style.filter(Boolean).join(";")));
  }
  for (const el of body.querySelectorAll("h1,h2,h3,h4,h5,h6")) {
    const line = body.ownerDocument.createElement("div");
    const b = swap(el, "b", "");
    const size = HEADINGS[el.localName];
    if (size) {
      const span = body.ownerDocument.createElement("span");
      span.setAttribute("style", `font-size:${size}`);
      span.append(b);
      line.append(span);
    } else line.append(b);
    el.replaceWith(line);
  }
  // Google Docs wraps all it copies in a <b> that is not bold.
  for (const el of body.querySelectorAll("b,strong")) {
    if (/font-weight\s*:\s*(normal|[1-5]00)/i.test(el.getAttribute("style") ?? "")) el.replaceWith(...el.childNodes);
  }
  // Most programs copy these as styles, which the editor cannot see here.
  for (const el of body.querySelectorAll("span[style]")) {
    const style = el.getAttribute("style") ?? "";
    const tags = [
      /font-weight\s*:\s*(bold|[6-9]00)/i.test(style) && "b",
      /font-style\s*:\s*(italic|oblique)/i.test(style) && "i",
      /text-decoration[\w-]*\s*:[^;]*underline/i.test(style) && "u",
      /text-decoration[\w-]*\s*:[^;]*line-through/i.test(style) && "s",
    ];
    for (const tag of tags) {
      if (!tag) continue;
      const mark = body.ownerDocument.createElement(tag);
      mark.append(...el.childNodes);
      el.append(mark);
    }
  }
  return body.innerHTML;
}

export function inlineUrl(accountId: string, f: Pick<InlineFile, "blobId" | "name" | "type">): string {
  return `${downloadUrl(accountId, f.blobId, f.name, f.type)}&inline=1`;
}

/** The editor's content as it is sent; `root` belongs to an inert document. */
export function finishHtml(root: HTMLElement): string {
  for (const img of root.querySelectorAll("img[data-cid]")) {
    img.setAttribute("src", `cid:${img.getAttribute("data-cid")}`);
    img.removeAttribute("data-cid");
  }
  for (const line of root.querySelectorAll("div,li")) {
    // An empty line has no height of its own in mail apps.
    if (!line.hasChildNodes()) line.append(root.ownerDocument.createElement("br"));
    keepSpaces(line);
  }
  return root.innerHTML;
}

/** Mail apps join spaces and drop those at a line's ends. */
function keepSpaces(line: Element) {
  const texts: Text[] = [];
  const collect = (n: Node) => {
    for (const c of n.childNodes) {
      if (c.nodeType === 3) texts.push(c as Text);
      else if (!BLOCKS.has((c as Element).localName)) collect(c);
    }
  };
  collect(line);
  let before = " ";
  texts.forEach((t, i) => {
    let s = "";
    for (const ch of t.data) {
      const next = ch === " " && before === " " ? "\u00a0" : ch;
      s += next;
      before = next;
    }
    if (i === texts.length - 1) s = s.replace(/ $/, "\u00a0");
    if (s !== t.data) t.data = s;
  });
}
