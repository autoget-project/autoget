// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderMarkdownHtml, renderSafeMarkdown, safeSetHTML } from "./markdown";

describe("markdown", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    if ("setHTML" in Element.prototype) {
      delete (Element.prototype as { setHTML?: unknown }).setHTML;
    }
  });

  it("renders headings, emphasis, lists, and code blocks", async () => {
    const el = document.createElement("div");
    await renderSafeMarkdown(
      el,
      [
        "# Main Title",
        "## Subtitle",
        "",
        "Some **bold** and *italic* text with `inline`.",
        "",
        "- one",
        "- two",
        "",
        "```ts",
        "const a = 1;",
        "```",
      ].join("\n"),
    );

    expect(el.querySelector("h1")?.textContent).toBe("Main Title");
    expect(el.querySelector("h2")?.textContent).toBe("Subtitle");
    expect(el.querySelector("strong")?.textContent).toBe("bold");
    expect(el.querySelector("em")?.textContent).toBe("italic");
    expect(el.querySelector("code")?.textContent).toBe("inline");
    expect(el.querySelectorAll("ul li").length).toBe(2);
    expect(el.querySelector("pre code")?.textContent).toContain("const a = 1;");
  });

  it("renders safe https links and images with security attributes", async () => {
    const el = document.createElement("div");
    await renderSafeMarkdown(
      el,
      '[Example](https://example.com/page "My Link")\n\n![Poster](https://example.com/poster.jpg "Cover")',
    );

    const a = el.querySelector("a");
    expect(a?.getAttribute("href")).toBe("https://example.com/page");
    expect(a?.getAttribute("target")).toBe("_blank");
    expect(a?.getAttribute("rel")).toBe("noopener noreferrer");
    expect(a?.getAttribute("title")).toBe("My Link");
    expect(a?.textContent).toBe("Example");

    const img = el.querySelector("img");
    expect(img?.getAttribute("src")).toBe("https://example.com/poster.jpg");
    expect(img?.getAttribute("alt")).toBe("Poster");
    expect(img?.getAttribute("title")).toBe("Cover");
    expect(img?.getAttribute("loading")).toBe("lazy");
    expect(img?.getAttribute("referrerpolicy")).toBe("no-referrer");
  });

  it("strips dangerous tags, event handlers, and unsafe URLs", async () => {
    const el = document.createElement("div");
    await renderSafeMarkdown(
      el,
      [
        "<script>alert(1)</script>",
        '<img src="https://example.com/a.png" onerror="alert(1)">',
        '<iframe src="https://evil.example"></iframe>',
        "<style>body{display:none}</style>",
        "[click](javascript:alert(1))",
        "![img](javascript:alert(1))",
        "![img2](data:text/html,<script>alert(1)</script>)",
        '<a href="javascript:alert(2)">rawbad</a>',
        '<img src="javascript:alert(3)" alt="rawimg">',
      ].join("\n\n"),
    );

    expect(el.querySelector("script")).toBeNull();
    expect(el.querySelector("iframe")).toBeNull();
    expect(el.querySelector("style")).toBeNull();

    const safeImg = el.querySelector('img[src="https://example.com/a.png"]');
    expect(safeImg).not.toBeNull();
    expect(safeImg?.getAttribute("onerror")).toBeNull();
    expect(safeImg?.getAttribute("loading")).toBe("lazy");
    expect(safeImg?.getAttribute("referrerpolicy")).toBe("no-referrer");

    // Only the safe image remains; javascript: and data: images are gone.
    expect(el.querySelectorAll("img").length).toBe(1);

    // No unsafe links remain, while their text is preserved.
    expect(el.querySelectorAll("a").length).toBe(0);
    expect(el.textContent).toContain("click");
    expect(el.textContent).toContain("rawbad");
    expect(el.textContent).toContain("img");
  });

  it("rejects unsafe links and images directly in renderMarkdownHtml", () => {
    const html = renderMarkdownHtml("[bad](javascript:alert(1)) ![badimg](data:text/html,hi)");
    expect(html).not.toContain("<a");
    expect(html).not.toContain("<img");
    expect(html).toContain("bad");
    expect(html).toContain("badimg");
  });

  it("uses native Element.prototype.setHTML when available and still hardens DOM", async () => {
    type SetHTMLOptions = { sanitizer: { elements: string[]; attributes: string[] } };
    const setHTMLMock = vi.fn<(this: Element, input: string, options?: SetHTMLOptions) => void>(
      function (this: Element, input: string) {
        this.innerHTML = input;
      },
    );
    Object.defineProperty(Element.prototype, "setHTML", {
      value: setHTMLMock,
      configurable: true,
      writable: true,
    });

    const el = document.createElement("div");
    await safeSetHTML(
      el,
      '<p><a href="https://example.com">ok</a><a href="javascript:alert(1)">no</a><img src="javascript:alert(1)"></p>',
    );

    expect(setHTMLMock).toHaveBeenCalledTimes(1);
    const [, options] = setHTMLMock.mock.calls[0];
    expect(options?.sanitizer.elements).toContain("p");
    expect(options?.sanitizer.elements).not.toContain("script");
    expect(options?.sanitizer.attributes).toContain("href");

    const links = el.querySelectorAll("a");
    expect(links.length).toBe(1);
    expect(links[0]?.getAttribute("href")).toBe("https://example.com/");
    expect(links[0]?.getAttribute("target")).toBe("_blank");
    expect(links[0]?.getAttribute("rel")).toBe("noopener noreferrer");
    expect(el.textContent).toContain("no");
    expect(el.querySelector("img")).toBeNull();
  });
});
