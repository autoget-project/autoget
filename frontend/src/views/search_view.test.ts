// @vitest-environment jsdom
import { beforeEach, afterEach, describe, expect, it, vi } from "vitest";

import type { Category } from "../utils/api";

vi.mock("../utils/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../utils/api")>()),
  fetchIndexers: vi.fn<() => Promise<string[]>>(),
  fetchIndexerCategories: vi.fn<(indexer: string) => Promise<Category[]>>(),
}));
vi.mock("../components/navbar.ts", () => ({}));
vi.mock("../components/resource_list.ts", () => ({}));

import * as api from "../utils/api";
import "./search_view.ts";

type View = HTMLElement & { updateComplete: Promise<boolean> };

const fetchIndexers = vi.mocked(api.fetchIndexers);
const fetchCategories = vi.mocked(api.fetchIndexerCategories);

async function settle(el: View): Promise<void> {
  for (let i = 0; i < 4; i++) {
    await Promise.resolve();
    await el.updateComplete;
  }
}

async function mount(url = "/search"): Promise<View> {
  window.history.pushState({}, "", url);
  const el = document.createElement("search-view") as View;
  document.body.appendChild(el);
  await settle(el);
  return el;
}

describe("search-view", () => {
  beforeEach(() => {
    document.body.innerHTML = "";
    fetchIndexers.mockReset();
    fetchCategories.mockReset().mockResolvedValue([]);
  });

  afterEach(() => {
    document.body.innerHTML = "";
    vi.restoreAllMocks();
  });

  it("lists indexers and does not render results without a query", async () => {
    fetchIndexers.mockResolvedValue(["mteam", "hdsky"]);
    const el = await mount();
    expect(el.shadowRoot?.textContent).toContain("mteam");
    expect(el.shadowRoot?.textContent).toContain("hdsky");
    expect(el.shadowRoot?.querySelector("resource-list")).toBeNull();
    expect(el.shadowRoot?.querySelector('[role="alert"]')).toBeNull();
  });

  it("renders resource-list with URL params", async () => {
    fetchIndexers.mockResolvedValue(["mteam"]);
    const el = await mount("/search?keyword=matrix&indexer=mteam&page=2");
    const list = el.shadowRoot?.querySelector("resource-list") as unknown as {
      keyword: string;
      indexerId: string;
      page: number;
    };
    expect(list.keyword).toBe("matrix");
    expect(list.indexerId).toBe("mteam");
    expect(list.page).toBe(2);
    expect(fetchCategories).toHaveBeenCalledWith("mteam");
    expect(el.shadowRoot?.textContent).toContain('Result For "matrix"');
  });

  it("shows an error with Retry when indexers fail to load", async () => {
    fetchIndexers.mockRejectedValueOnce(new Error("offline"));
    const el = await mount();
    const alert = el.shadowRoot?.querySelector('[role="alert"]');
    expect(alert?.textContent).toContain("Failed to load indexers: offline");

    fetchIndexers.mockResolvedValueOnce(["mteam"]);
    alert?.querySelector<HTMLButtonElement>("button")?.click();
    await settle(el);
    expect(el.shadowRoot?.querySelector('[role="alert"]')).toBeNull();
    expect(el.shadowRoot?.textContent).toContain("mteam");
  });

  it("stops listening to popstate once disconnected", async () => {
    fetchIndexers.mockResolvedValue(["mteam"]);
    const removeSpy = vi.spyOn(window, "removeEventListener");
    const el = await mount();
    el.remove();
    expect(removeSpy).toHaveBeenCalledWith("popstate", expect.any(Function));
  });

  it("does not leave a popstate listener when removed before indexers load", async () => {
    let resolve!: (v: string[]) => void;
    fetchIndexers.mockReturnValue(new Promise((r) => (resolve = r)));
    const added: EventListenerOrEventListenerObject[] = [];
    const removed: EventListenerOrEventListenerObject[] = [];
    const origAdd = window.addEventListener.bind(window);
    vi.spyOn(window, "addEventListener").mockImplementation((t, l, o) => {
      if (t === "popstate") added.push(l as EventListenerOrEventListenerObject);
      origAdd(t, l, o);
    });
    vi.spyOn(window, "removeEventListener").mockImplementation((t, l) => {
      if (t === "popstate") removed.push(l as EventListenerOrEventListenerObject);
    });
    const el = await mount();
    el.remove();
    resolve(["mteam"]);
    await settle(el);
    expect(added.length).toBe(1);
    expect(removed).toEqual(added);
  });

  it("restores a deep-linked category after categories load", async () => {
    fetchIndexers.mockResolvedValue(["x"]);
    let resolve!: (v: Category[]) => void;
    fetchCategories.mockReturnValue(new Promise((r) => (resolve = r)));
    const el = await mount("/search?indexer=x&category=c2");
    resolve([
      {
        id: "c1",
        name: "Movies",
        subCategories: [{ id: "c2", name: "Action", subCategories: [] }],
      },
    ]);
    await settle(el);
    const crumbs = [...(el.shadowRoot?.querySelectorAll(".breadcrumbs li") ?? [])].map((li) =>
      li.textContent?.trim(),
    );
    expect(crumbs).toContain("Action");
    el.shadowRoot?.querySelector("form")?.dispatchEvent(new Event("submit", { cancelable: true }));
    await settle(el);
    expect(new URLSearchParams(window.location.search).get("category")).toBe("c2");
  });

  it("renders indexer and category pickers as toggle buttons", async () => {
    fetchIndexers.mockResolvedValue(["mteam", "hdsky"]);
    fetchCategories.mockResolvedValue([{ id: "c1", name: "Movies", subCategories: [] }]);
    const el = await mount("/search?indexer=mteam");
    const items = [
      ...(el.shadowRoot?.querySelectorAll<HTMLButtonElement>("button.category-item") ?? []),
    ];
    expect(
      items.map((b) => [b.textContent?.replace(/[›\s]+/g, ""), b.getAttribute("aria-pressed")]),
    ).toEqual([
      ["mteam", "true"],
      ["hdsky", "false"],
      ["Movies", "false"],
    ]);
    expect(items.every((b) => b.type === "button")).toBe(true);
  });

  it("renders resource-list outside the max-w-6xl search card", async () => {
    fetchIndexers.mockResolvedValue(["mteam"]);
    const el = await mount("/search?keyword=matrix&indexer=mteam");
    const list = el.shadowRoot?.querySelector("resource-list");
    expect(list).not.toBeNull();
    expect(list?.closest(".max-w-6xl")).toBeNull();
  });
});
