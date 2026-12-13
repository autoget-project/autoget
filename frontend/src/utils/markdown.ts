import { Marked } from "marked";
import { safeExternalUrl } from "./url";

const ALLOWED_ELEMENTS = [
  "p",
  "br",
  "strong",
  "b",
  "em",
  "i",
  "del",
  "s",
  "code",
  "pre",
  "blockquote",
  "ul",
  "ol",
  "li",
  "h1",
  "h2",
  "h3",
  "h4",
  "h5",
  "h6",
  "hr",
  "a",
  "img",
  "table",
  "thead",
  "tbody",
  "tr",
  "th",
  "td",
];

const ALLOWED_ATTRIBUTES = [
  "href",
  "src",
  "alt",
  "title",
  "target",
  "rel",
  "loading",
  "referrerpolicy",
];

function escapeHtml(value: string): string {
  return value
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

function escapeAttr(value: string): string {
  return escapeHtml(value);
}

const md = new Marked({ gfm: true, breaks: true });
md.use({
  renderer: {
    link({ href, title, tokens }) {
      const label = this.parser.parseInline(tokens);
      const safe = safeExternalUrl(href);
      if (!safe) {
        return label;
      }
      const titleAttr = title ? ` title="${escapeAttr(title)}"` : "";
      return `<a href="${escapeAttr(safe)}" target="_blank" rel="noopener noreferrer"${titleAttr}>${label}</a>`;
    },
    image({ href, title, text }) {
      const safe = safeExternalUrl(href);
      if (!safe) {
        return escapeHtml(text);
      }
      const titleAttr = title ? ` title="${escapeAttr(title)}"` : "";
      return `<img src="${escapeAttr(safe)}" alt="${escapeAttr(text)}"${titleAttr} loading="lazy" referrerpolicy="no-referrer">`;
    },
  },
});

export function renderMarkdownHtml(markdown: string): string {
  return md.parse(markdown, { async: false });
}

interface SanitizerConfig {
  elements?: string[];
  attributes?: string[];
}

interface SetHTMLOptions {
  sanitizer?: SanitizerConfig;
}

interface ElementWithSetHTML extends Element {
  setHTML(input: string, options?: SetHTMLOptions): void;
}

type DOMPurifyInstance = typeof import("dompurify").default;

let domPurifyPromise: Promise<DOMPurifyInstance> | undefined;

function getDOMPurify(): Promise<DOMPurifyInstance> {
  domPurifyPromise ??= import("dompurify").then((mod) => mod.default ?? mod);
  return domPurifyPromise;
}

function hardenRenderedDom(el: Element): void {
  for (const a of el.querySelectorAll("a")) {
    const safe = safeExternalUrl(a.getAttribute("href"));
    if (!safe) {
      a.replaceWith(document.createTextNode(a.textContent ?? ""));
    } else {
      a.setAttribute("href", safe);
      a.setAttribute("target", "_blank");
      a.setAttribute("rel", "noopener noreferrer");
    }
  }

  for (const img of el.querySelectorAll("img")) {
    const safe = safeExternalUrl(img.getAttribute("src"));
    if (!safe) {
      img.remove();
    } else {
      img.setAttribute("src", safe);
      img.setAttribute("loading", "lazy");
      img.setAttribute("referrerpolicy", "no-referrer");
    }
  }
}

export async function safeSetHTML(el: Element, html: string): Promise<void> {
  if ("setHTML" in Element.prototype) {
    (el as ElementWithSetHTML).setHTML(html, {
      sanitizer: {
        elements: ALLOWED_ELEMENTS,
        attributes: ALLOWED_ATTRIBUTES,
      },
    });
  } else {
    const DOMPurify = await getDOMPurify();
    el.innerHTML = DOMPurify.sanitize(html, {
      ALLOWED_TAGS: [...ALLOWED_ELEMENTS, "#text"],
      ALLOWED_ATTR: ALLOWED_ATTRIBUTES,
      ALLOW_ARIA_ATTR: false,
      ALLOW_DATA_ATTR: false,
      KEEP_CONTENT: false,
    });
  }

  hardenRenderedDom(el);
}

export async function renderSafeMarkdown(el: Element, markdown: string): Promise<void> {
  await safeSetHTML(el, renderMarkdownHtml(markdown));
}
