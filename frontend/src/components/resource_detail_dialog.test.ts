// @vitest-environment jsdom
import { beforeEach, afterEach, describe, expect, it, vi } from "vitest";

import type { Resource, ResourceDetail } from "../utils/api";

vi.mock("../utils/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../utils/api")>()),
  fetchResourceDetail: vi.fn<(indexer: string, id: string) => Promise<ResourceDetail>>(),
  downloadSubtitle:
    vi.fn<(indexer: string, subtitleId: string, filename?: string) => Promise<void>>(),
}));
vi.mock("./download_button.js", () => ({}));

import * as api from "../utils/api";
import "./resource_detail_dialog.ts";

type Dlg = HTMLElement & {
  open(indexerId: string, resource: Resource): void;
  updateComplete: Promise<boolean>;
};

const fetchDetail = vi.mocked(api.fetchResourceDetail);
const dlSubtitle = vi.mocked(api.downloadSubtitle);

function resource(over: Partial<Resource> = {}): Resource {
  return {
    id: "1",
    title: "Title One",
    title2: "",
    createdDate: 1700000000,
    category: "Movies",
    size: 1024,
    resolution: "",
    seeders: 5,
    leechers: 0,
    dbs: [],
    images: [],
    free: false,
    labels: [],
    ...over,
  };
}

async function settle(el: Dlg): Promise<void> {
  for (let i = 0; i < 4; i++) {
    await Promise.resolve();
    await el.updateComplete;
  }
  await new Promise((resolve) => setTimeout(resolve, 0));
  await el.updateComplete;
}

async function mount(): Promise<Dlg> {
  const el = document.createElement("resource-detail-dialog") as Dlg;
  document.body.appendChild(el);
  await el.updateComplete;
  return el;
}

describe("resource-detail-dialog", () => {
  beforeEach(() => {
    document.body.innerHTML = "";
    fetchDetail.mockReset();
    dlSubtitle.mockReset();
    HTMLDialogElement.prototype.showModal = vi.fn<() => void>(function (this: HTMLDialogElement) {
      this.setAttribute("open", "");
    });
    HTMLDialogElement.prototype.close = vi.fn<() => void>(function (this: HTMLDialogElement) {
      this.removeAttribute("open");
    });
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("shows list data at once, then files, mediainfo and description", async () => {
    fetchDetail.mockResolvedValue({
      ...resource(),
      mediainfo: "MI",
      description: "DESC",
      files: [
        { name: "a.mkv", size: 1024 },
        { name: "b.srt", size: 2048 },
      ],
    });
    const el = await mount();
    el.open("idx", resource({ title: "Alpha" }));
    await el.updateComplete;
    expect(HTMLDialogElement.prototype.showModal).toHaveBeenCalled();
    expect(el.shadowRoot?.querySelector("#detail-title")?.textContent).toContain("Alpha");
    await settle(el);
    expect(fetchDetail).toHaveBeenCalledWith("idx", "1");
    const rows = el.shadowRoot?.querySelectorAll("table tr") ?? [];
    expect(rows.length).toBe(2);
    expect(el.shadowRoot?.textContent).toContain("Files (2, 3 KB)");
    expect(el.shadowRoot?.textContent).toContain("MI");
    await vi.waitFor(() => {
      expect(el.shadowRoot?.textContent).toContain("DESC");
    });
  });

  it("renders description as safe markdown and strips script tags", async () => {
    fetchDetail.mockResolvedValue({
      ...resource(),
      description:
        "**Bold** text\n\n![Poster](https://example.com/poster.jpg)\n\n<script>x</script>",
    });
    const el = await mount();
    el.open("idx", resource());
    await settle(el);
    const mdContent = el.shadowRoot?.querySelector(".md-content");
    expect(mdContent).not.toBeNull();
    await vi.waitFor(() => {
      expect(mdContent?.querySelector("strong")?.textContent).toBe("Bold");
    });
    expect(mdContent?.querySelector("script")).toBeNull();
    const img = mdContent?.querySelector("img");
    expect(img?.getAttribute("src")).toBe("https://example.com/poster.jpg");
    expect(img?.getAttribute("loading")).toBe("lazy");
    expect(img?.getAttribute("referrerpolicy")).toBe("no-referrer");
  });

  it("shows an error and retries", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    fetchDetail.mockRejectedValueOnce(new Error("kaput"));
    const el = await mount();
    el.open("idx", resource());
    await settle(el);
    expect(el.shadowRoot?.querySelector('[role="alert"]')?.textContent).toContain("kaput");

    fetchDetail.mockResolvedValueOnce({ ...resource(), mediainfo: "OK-MI" });
    el.shadowRoot?.querySelector<HTMLButtonElement>('[role="alert"] button')?.click();
    await settle(el);
    expect(el.shadowRoot?.querySelector('[role="alert"]')).toBeNull();
    expect(el.shadowRoot?.textContent).toContain("OK-MI");
  });

  it("ignores a stale response", async () => {
    let resolveFirst!: (d: ResourceDetail) => void;
    fetchDetail.mockReturnValueOnce(new Promise((r) => (resolveFirst = r)));
    fetchDetail.mockResolvedValueOnce({ ...resource({ id: "2" }), description: "SECOND" });
    const el = await mount();
    el.open("idx", resource({ id: "1" }));
    el.open("idx", resource({ id: "2" }));
    await settle(el);
    resolveFirst({ ...resource({ id: "1" }), description: "FIRST" });
    await settle(el);
    await vi.waitFor(() => {
      expect(el.shadowRoot?.textContent).toContain("SECOND");
    });
    expect(el.shadowRoot?.textContent).not.toContain("FIRST");
  });

  it("closes from the close button", async () => {
    fetchDetail.mockResolvedValue(resource());
    const el = await mount();
    el.open("idx", resource());
    await settle(el);
    el.shadowRoot?.querySelector<HTMLButtonElement>('button[aria-label="Close"]')?.click();
    expect(HTMLDialogElement.prototype.close).toHaveBeenCalled();
  });

  it("renders a daisyUI modal-backdrop form and backdrop blur for outside clicks", async () => {
    fetchDetail.mockResolvedValue(resource());
    const el = await mount();
    el.open("idx", resource());
    await settle(el);
    const dialog = el.shadowRoot?.querySelector("dialog");
    expect(dialog?.classList.contains("backdrop-blur-xs")).toBe(true);
    const backdrop = dialog?.querySelector("form.modal-backdrop");
    expect(backdrop?.getAttribute("method")).toBe("dialog");
    expect(backdrop?.querySelector("button")).not.toBeNull();
  });

  it("renders subtitles and handles download, loading, and error/retry", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    fetchDetail.mockResolvedValue({
      ...resource(),
      subtitles: [
        {
          id: "71735",
          name: "Sub One",
          filename: "movie.chs&eng.srt",
          ext: "srt",
          size: 2048,
        },
      ],
    });
    const el = await mount();
    el.open("m-team", resource());
    await settle(el);

    expect(el.shadowRoot?.textContent).toContain("Subtitles (1)");
    expect(el.shadowRoot?.textContent).toContain("movie.chs&eng.srt");
    expect(el.shadowRoot?.textContent).toContain("2 KB");

    let resolveDl!: () => void;
    dlSubtitle.mockReturnValueOnce(new Promise((r) => (resolveDl = r)));

    const btn = () => el.shadowRoot?.querySelector<HTMLButtonElement>("table button");
    btn()?.click();
    await el.updateComplete;

    expect(dlSubtitle).toHaveBeenCalledWith("m-team", "71735", "movie.chs&eng.srt");
    expect(btn()?.disabled).toBe(true);
    expect(btn()?.querySelector(".loading-spinner")).not.toBeNull();

    resolveDl();
    await settle(el);
    expect(btn()?.textContent?.trim()).toBe("Download");
    expect(btn()?.disabled).toBe(false);

    // Failure shows Failed button and allows retry.
    dlSubtitle.mockRejectedValueOnce(new Error("subtitle not found"));
    btn()?.click();
    await settle(el);
    expect(btn()?.textContent?.trim()).toBe("Failed");
    expect(btn()?.getAttribute("title")).toBe("subtitle not found");

    dlSubtitle.mockResolvedValueOnce(undefined);
    btn()?.click();
    await settle(el);
    expect(btn()?.textContent?.trim()).toBe("Download");
  });
});
