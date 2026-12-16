// @vitest-environment jsdom
import { beforeEach, afterEach, describe, expect, it, vi } from "vitest";

import type { Category, CreateSavedSearchRequest, SavedSearch } from "../utils/api";

vi.mock("../utils/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../utils/api")>()),
  fetchIndexers: vi.fn<() => Promise<string[]>>(),
  fetchIndexerCategories: vi.fn<(indexer: string) => Promise<Category[]>>(),
  fetchSavedSearches: vi.fn<() => Promise<SavedSearch[]>>(),
  createSavedSearch: vi.fn<(req: CreateSavedSearchRequest) => Promise<SavedSearch>>(),
  deleteSavedSearch: vi.fn<(id: number) => Promise<void>>(),
}));
vi.mock("../components/navbar.ts", () => ({}));
vi.mock("../components/resource_list.ts", () => ({}));

import * as api from "../utils/api";
import "./search_view.ts";

type View = HTMLElement & { updateComplete: Promise<boolean> };

const fetchIndexers = vi.mocked(api.fetchIndexers);
const fetchCategories = vi.mocked(api.fetchIndexerCategories);
const fetchSavedSearches = vi.mocked(api.fetchSavedSearches);
const createSavedSearch = vi.mocked(api.createSavedSearch);
const deleteSavedSearch = vi.mocked(api.deleteSavedSearch);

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
    fetchSavedSearches.mockReset().mockResolvedValue([]);
    createSavedSearch.mockReset();
    deleteSavedSearch.mockReset();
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

  it("displays saved searches and runs one on click", async () => {
    fetchIndexers.mockResolvedValue(["mteam", "nyaa"]);
    fetchSavedSearches.mockResolvedValue([
      {
        id: 1,
        name: "4K Movies",
        indexer: "mteam",
        category: "401",
        category_name: "Movies",
        keyword: "2160p",
        created_at: "2026-12-15T00:00:00Z",
      },
    ]);
    const el = await mount();
    const strip = el.shadowRoot?.querySelector('[aria-label="Saved searches"]');
    expect(strip?.textContent).toContain("4K Movies");
    expect(strip?.textContent).toContain("mteam · Movies");

    const runBtn = strip?.querySelector<HTMLButtonElement>("button");
    runBtn?.click();
    await settle(el);

    const params = new URLSearchParams(window.location.search);
    expect(params.get("indexer")).toBe("mteam");
    expect(params.get("category")).toBe("401");
    expect(params.get("keyword")).toBe("2160p");
    expect(params.get("page")).toBe("1");

    const list = el.shadowRoot?.querySelector("resource-list") as unknown as {
      keyword: string;
      indexerId: string;
      category: string;
    };
    expect(list.indexerId).toBe("mteam");
    expect(list.category).toBe("401");
    expect(list.keyword).toBe("2160p");
    expect(runBtn?.getAttribute("aria-pressed")).toBe("true");
  });

  it("disables Save search button without an indexer and saves via dialog", async () => {
    fetchIndexers.mockResolvedValue(["mteam"]);
    fetchCategories.mockResolvedValue([{ id: "401", name: "Movies", subCategories: [] }]);
    createSavedSearch.mockResolvedValue({
      id: 9,
      name: "My 4K",
      indexer: "mteam",
      category: "401",
      category_name: "Movies",
      keyword: "2160p",
      created_at: "2026-12-15T00:00:00Z",
    });

    const el = await mount();
    const saveBtn = el.shadowRoot?.querySelector<HTMLButtonElement>(
      'button[aria-label="Save search"]',
    );
    expect(saveBtn?.disabled).toBe(true);

    // Select indexer, category, and keyword via URL
    window.history.pushState({}, "", "/search?indexer=mteam&category=401&keyword=2160p");
    window.dispatchEvent(new PopStateEvent("popstate"));
    await settle(el);

    expect(saveBtn?.disabled).toBe(false);
    expect(el.shadowRoot?.querySelectorAll("#save-search-dialog")).toHaveLength(1);

    const dialog = el.shadowRoot?.querySelector<HTMLDialogElement>("#save-search-dialog");
    expect(dialog).not.toBeNull();
    // Stub showModal/close if jsdom lacks native top-layer implementation
    if (dialog && typeof dialog.showModal !== "function") {
      dialog.showModal = () => {
        dialog.setAttribute("open", "");
      };
      dialog.close = () => {
        dialog.removeAttribute("open");
      };
    }

    saveBtn?.click();
    await settle(el);

    const nameInput = dialog?.querySelector<HTMLInputElement>('input[name="saved-search-name"]');
    expect(nameInput?.value).toBe("2160p");
    if (nameInput) {
      nameInput.value = "My 4K";
      nameInput.dispatchEvent(new Event("input"));
    }

    dialog
      ?.querySelector<HTMLFormElement>("form")
      ?.dispatchEvent(new Event("submit", { cancelable: true }));
    await settle(el);

    expect(createSavedSearch).toHaveBeenCalledWith({
      name: "My 4K",
      indexer: "mteam",
      category: "401",
      category_name: "Movies",
      keyword: "2160p",
    });
    expect(el.shadowRoot?.textContent).toContain("My 4K");
  });

  it("deletes a saved search when confirmed and keeps it when cancelled", async () => {
    fetchIndexers.mockResolvedValue(["mteam"]);
    fetchSavedSearches.mockResolvedValue([
      {
        id: 5,
        name: "Anime",
        indexer: "mteam",
        keyword: "1080p",
        created_at: "2026-12-15T00:00:00Z",
      },
    ]);
    deleteSavedSearch.mockResolvedValue(undefined);
    const confirmSpy = vi.spyOn(window, "confirm");

    const el = await mount();
    const delBtn = el.shadowRoot?.querySelector<HTMLButtonElement>(
      'button[aria-label="Delete saved search Anime"]',
    );
    expect(delBtn).not.toBeNull();

    confirmSpy.mockReturnValueOnce(false);
    delBtn?.click();
    await settle(el);
    expect(deleteSavedSearch).not.toHaveBeenCalled();
    expect(el.shadowRoot?.textContent).toContain("Anime");

    confirmSpy.mockReturnValueOnce(true);
    delBtn?.click();
    await settle(el);
    expect(deleteSavedSearch).toHaveBeenCalledWith(5);
    expect(el.shadowRoot?.querySelector('[aria-label="Saved searches"]')).toBeNull();
  });
});
