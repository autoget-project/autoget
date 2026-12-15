import { html, LitElement, nothing, unsafeCSS, css, type TemplateResult } from "lit";
import { customElement, query, state } from "lit/decorators.js";

import {
  createSavedSearch,
  deleteSavedSearch,
  errorMessage,
  fetchIndexerCategories,
  fetchIndexers,
  fetchSavedSearches,
  type Category,
  type SavedSearch,
} from "../utils/api";
import { renderError } from "../components/error_alert";
import "../components/navbar.ts";
import "../components/resource_list.ts";
import { categoryLevelTitle, findCategoryPath, levelsForPath } from "../utils/categories";
import { scrollableOnScroll } from "../utils/scroll_to_top";
import globalStyles from "/src/index.css?inline";

@customElement("search-view")
export class SearchView extends LitElement {
  static styles = [
    unsafeCSS(globalStyles),
    css`
      .category-item {
        cursor: pointer;
        transition:
          transform 0.2s,
          box-shadow 0.2s;
      }
      .category-item:hover {
        transform: translateY(-2px);
        box-shadow: 0 4px 6px rgba(0, 0, 0, 0.1);
      }
      .category-item.active {
        background-color: var(--color-primary);
        color: var(--color-primary-content);
        border-color: var(--color-primary);
        transform: scale(1.02);
        box-shadow: 0 6px 12px rgba(0, 0, 0, 0.2);
      }
      .scroll-container {
        overflow-x: auto;
        scrollbar-width: none; /* Firefox */
        -ms-overflow-style: none; /* IE and Edge */
      }
      .scroll-container::-webkit-scrollbar {
        display: none; /* Chrome, Safari, and Opera */
      }
      .break-inside-avoid-column {
        break-inside: avoid-column;
      }
      dialog:modal {
        overscroll-behavior: contain;
      }
      dialog::backdrop {
        overflow: hidden;
        overscroll-behavior: contain;
      }
    `,
  ];

  @state()
  private indexers: string[] = [];

  @state()
  private selectedIndexer = "";

  @state()
  private allCategories: Category[] = []; // All categories fetched for the selected indexer

  @state()
  private displayedCategoryLevels: Category[][] = []; // Categories to display for each level

  @state()
  private selectedCategoryPath: Category[] = []; // Path of selected categories

  @state()
  private searchQuery = "";

  @state()
  private currentKeyword: string = "";

  @state()
  private currentIndexer: string = "";

  @state()
  private currentCategory: string = "";

  @state()
  private currentPage: number = 1;

  @state()
  private isSearching: boolean = false;

  @state()
  private showIndexerWarning: boolean = false;

  @state()
  private loadError: string | null = null;

  @state()
  private savedSearches: SavedSearch[] = [];

  @state()
  private savedSearchError: string | null = null;

  @state()
  private saveName = "";

  @state()
  private savingSearch = false;

  @state()
  private saveDialogError: string | null = null;

  @state()
  private deletingSavedIds: Set<number> = new Set();

  @query("#save-search-dialog")
  private saveDialog?: HTMLDialogElement;

  connectedCallback() {
    super.connectedCallback();
    window.addEventListener("popstate", this.handlePopState);
    this.handlePopState(); // Initial call to set state from URL
    void this.loadIndexers();
    void this.loadSavedSearches();
  }

  disconnectedCallback() {
    window.removeEventListener("popstate", this.handlePopState);
    super.disconnectedCallback();
  }

  private handlePopState = () => {
    const urlParams = new URLSearchParams(window.location.search);
    this.currentKeyword = urlParams.get("keyword") || "";
    this.currentIndexer = urlParams.get("indexer") || "";
    this.currentCategory = urlParams.get("category") || "";
    this.currentPage = parseInt(urlParams.get("page") || "1", 10);

    // Update search query input if it's different from the URL
    if (this.searchQuery !== this.currentKeyword) {
      this.searchQuery = this.currentKeyword;
    }

    // If indexer changed from URL, re-fetch categories
    if (this.selectedIndexer !== this.currentIndexer) {
      this.selectedIndexer = this.currentIndexer;
      // Ensure allCategories is cleared if no indexer is selected
      if (!this.selectedIndexer) {
        this.allCategories = [];
      }
      this.fetchAndDisplayCategories();
    }

    this.applyUrlCategory();

    // Reset searching state when URL changes (indicating search completed)
    this.isSearching = false;
    this.requestUpdate();
  };

  private applyUrlCategory() {
    // Update selected category path based on URL
    // This is a simplified approach; a more robust solution might involve re-building the path from allCategories
    if (this.currentCategory) {
      const categoryInPath = this.selectedCategoryPath.find((c) => c.id === this.currentCategory);
      if (!categoryInPath) {
        // Attempt to find the category in allCategories and set the path
        const newPath = findCategoryPath(this.allCategories, this.currentCategory);
        if (newPath) {
          this.selectedCategoryPath = newPath;
          // Also update displayedCategoryLevels to reflect the path
          this.displayedCategoryLevels = levelsForPath(this.allCategories, newPath);
        } else {
          this.selectedCategoryPath = [];
          this.displayedCategoryLevels = [this.allCategories];
        }
      }
    } else {
      this.selectedCategoryPath = [];
      // Only display top-level categories if an indexer is selected
      this.displayedCategoryLevels = this.selectedIndexer ? [this.allCategories] : [];
    }
  }

  private async handleIndexerChange(indexer: string) {
    this.selectedIndexer = indexer;
    this.selectedCategoryPath = [];
    this.showIndexerWarning = false; // Hide warning when indexer is selected
    await this.fetchAndDisplayCategories();
  }

  private async loadIndexers() {
    this.loadError = null;
    try {
      this.indexers = await fetchIndexers();
    } catch (error) {
      console.error("Failed to fetch indexers:", error);
      this.loadError = `Failed to load indexers: ${errorMessage(error)}`;
    }
  }

  private async loadSavedSearches() {
    this.savedSearchError = null;
    try {
      this.savedSearches = await fetchSavedSearches();
    } catch (error) {
      console.error("Failed to fetch saved searches:", error);
      this.savedSearchError = `Failed to load saved searches: ${errorMessage(error)}`;
    }
  }

  private dismissSavedSearchError = () => {
    this.savedSearchError = null;
  };

  private selectedCategoryId(): string {
    return this.selectedCategoryPath[this.selectedCategoryPath.length - 1]?.id ?? "";
  }

  private selectedCategoryPathLabel(): string {
    return this.selectedCategoryPath.map((c) => c.name).join(" / ");
  }

  private isMatchingSavedSearch(
    s: SavedSearch,
    indexer: string,
    category: string,
    keyword: string,
  ): boolean {
    return (
      s.indexer === indexer && (s.category ?? "") === category && (s.keyword ?? "") === keyword
    );
  }

  private applySavedSearch(s: SavedSearch) {
    this.searchQuery = s.keyword ?? "";
    this.showIndexerWarning = false;
    this.isSearching = true;
    this.requestUpdate();

    const url = new URL(window.location.href);
    url.searchParams.set("indexer", s.indexer);
    url.searchParams.set("page", "1");
    if (s.keyword) {
      url.searchParams.set("keyword", s.keyword);
    } else {
      url.searchParams.delete("keyword");
    }
    if (s.category) {
      url.searchParams.set("category", s.category);
    } else {
      url.searchParams.delete("category");
    }
    window.history.pushState({}, "", url.toString());
    window.dispatchEvent(new PopStateEvent("popstate"));

    const searchCollapse = this.shadowRoot?.getElementById("search-collapse") as HTMLInputElement;
    if (searchCollapse) {
      searchCollapse.checked = false;
    }
  }

  private openSaveDialog = () => {
    if (!this.selectedIndexer) {
      this.showIndexerWarning = true;
      this.requestUpdate();
      return;
    }
    const keyword = this.searchQuery.trim();
    const categoryLabel = this.selectedCategoryPathLabel();
    this.saveName = keyword || categoryLabel || this.selectedIndexer;
    this.saveDialogError = null;
    if (this.saveDialog && !this.saveDialog.open) {
      this.saveDialog.showModal();
    }
  };

  private handleSaveDialogClose = () => {
    this.saveDialogError = null;
  };

  private handleSaveSubmit = async (e: Event) => {
    e.preventDefault();
    if (this.savingSearch || !this.selectedIndexer) return;
    this.savingSearch = true;
    this.saveDialogError = null;
    try {
      const created = await createSavedSearch({
        name: this.saveName.trim(),
        indexer: this.selectedIndexer,
        category: this.selectedCategoryId(),
        category_name: this.selectedCategoryPathLabel(),
        keyword: this.searchQuery.trim(),
      });
      this.savedSearches = [created, ...this.savedSearches];
      this.saveDialog?.close();
    } catch (error) {
      this.saveDialogError = errorMessage(error);
    } finally {
      this.savingSearch = false;
    }
  };

  private async handleDeleteSavedSearch(s: SavedSearch) {
    if (this.deletingSavedIds.has(s.id)) return;
    if (!confirm(`Delete saved search "${s.name}"?`)) return;
    this.deletingSavedIds = new Set(this.deletingSavedIds).add(s.id);
    this.savedSearchError = null;
    try {
      await deleteSavedSearch(s.id);
      this.savedSearches = this.savedSearches.filter((item) => item.id !== s.id);
    } catch (error) {
      this.savedSearchError = `Failed to delete saved search: ${errorMessage(error)}`;
    } finally {
      const rest = new Set(this.deletingSavedIds);
      rest.delete(s.id);
      this.deletingSavedIds = rest;
    }
  }

  private retryLoad = async () => {
    if (this.indexers.length === 0) {
      await this.loadIndexers();
    }
    if (this.selectedIndexer) {
      await this.fetchAndDisplayCategories();
    }
  };

  private async fetchAndDisplayCategories() {
    if (this.selectedIndexer) {
      const indexer = this.selectedIndexer;
      this.loadError = null;
      try {
        const categories = await fetchIndexerCategories(indexer);
        if (indexer !== this.selectedIndexer) return;
        this.allCategories = categories;
      } catch (error) {
        if (indexer !== this.selectedIndexer) return;
        console.error("Failed to fetch categories:", error);
        this.allCategories = [];
        this.loadError = `Failed to load categories: ${errorMessage(error)}`;
      }
      this.displayedCategoryLevels = [this.allCategories]; // Start with the top level
      // Re-apply the URL's category now that the category tree is available,
      // unless the user has since picked a different indexer.
      if (this.selectedIndexer === this.currentIndexer) {
        this.applyUrlCategory();
      }
    } else {
      this.allCategories = [];
      this.displayedCategoryLevels = [];
    }
  }

  private handleSearch(e: Event) {
    e.preventDefault();

    // Check if indexer is selected
    if (!this.selectedIndexer) {
      this.showIndexerWarning = true;
      this.requestUpdate();
      return;
    }

    // Hide warning if indexer is selected
    this.showIndexerWarning = false;

    // Set searching state to true when search is initiated
    this.isSearching = true;
    this.requestUpdate();

    const url = new URL(window.location.href);
    url.searchParams.set("keyword", this.searchQuery);
    url.searchParams.set("indexer", this.selectedIndexer);
    url.searchParams.set("page", "1");
    const categoryId = this.selectedCategoryPath[this.selectedCategoryPath.length - 1]?.id;
    if (categoryId) {
      url.searchParams.set("category", categoryId);
    } else {
      url.searchParams.delete("category");
    }
    window.history.pushState({}, "", url.toString());
    window.dispatchEvent(new PopStateEvent("popstate"));

    // Uncheck the search-collapse checkbox
    const searchCollapse = this.shadowRoot?.getElementById("search-collapse") as HTMLInputElement;
    if (searchCollapse) {
      searchCollapse.checked = false;
    }
  }

  private handleSearchQueryInput(e: Event) {
    this.searchQuery = (e.target as HTMLInputElement).value;
  }

  private handleCategoryClick(category: Category, level: number) {
    // Update the selected path
    this.selectedCategoryPath = this.selectedCategoryPath.slice(0, level);
    this.selectedCategoryPath.push(category);

    // Determine if there are subcategories
    if (category.subCategories && category.subCategories.length > 0) {
      // Add the next level of categories to display
      this.displayedCategoryLevels = this.displayedCategoryLevels.slice(0, level + 1);
      this.displayedCategoryLevels.push(category.subCategories);
    } else {
      // Hide subsequent levels if a leaf node is selected
      this.displayedCategoryLevels = this.displayedCategoryLevels.slice(0, level + 1);
    }
    this.requestUpdate(); // Force re-render to update active states and displayed levels
  }

  private renderCategoryLevel(categories: Category[], level: number): TemplateResult {
    const levelTitle = categoryLevelTitle(level);
    const selectedIdInLevel = this.selectedCategoryPath[level]?.id;

    return html`
      <div id="level-${level}" class="shrink-0 w-60 p-2 bg-base-200 rounded-xl">
        <h3 class="font-semibold text-base-content/80 mb-3">${levelTitle}</h3>
        <div id="category-list-${level}" class="flex flex-col space-y-2">
          ${categories.map(
            (category) => html`
              <button
                type="button"
                class="w-full category-item p-2 rounded-lg border border-base-300 text-left font-medium flex items-center justify-between transition-colors bg-base-100 hover:bg-base-200 ${
                  selectedIdInLevel === category.id ? "active" : ""
                }"
                aria-pressed=${selectedIdInLevel === category.id}
                @click=${() => this.handleCategoryClick(category, level)}
              >
                <span>${category.name}</span>
                ${
                  category.subCategories && category.subCategories.length > 0
                    ? html`<span class="ml-2 text-base-content/50 font-bold">›</span>`
                    : ""
                }
              </button>
            `,
          )}
        </div>
      </div>
      ${this.renderSaveDialog()}
    `;
  }

  private renderSavedSearches(): TemplateResult | typeof nothing {
    if (!this.savedSearchError && this.savedSearches.length === 0) {
      return nothing;
    }
    return html`
      ${
        this.savedSearchError
          ? html`<div class="mt-2">
              ${renderError(this.savedSearchError, undefined, this.dismissSavedSearchError)}
            </div>`
          : nothing
      }
      ${
        this.savedSearches.length > 0
          ? html`
              <div class="flex flex-wrap items-center gap-2 mt-2" aria-label="Saved searches">
                <span class="text-xs font-medium text-base-content/70">Saved:</span>
                ${this.savedSearches.map((s) => {
                  const active = this.isMatchingSavedSearch(
                    s,
                    this.currentIndexer,
                    this.currentCategory,
                    this.currentKeyword,
                  );
                  const busy = this.deletingSavedIds.has(s.id);
                  const btnClass = active ? "btn-primary" : "btn-outline";
                  return html`
                    <div class="join">
                      <button
                        type="button"
                        class="btn btn-xs sm:btn-sm join-item ${btnClass} gap-1.5"
                        aria-pressed=${active}
                        @click=${() => this.applySavedSearch(s)}
                      >
                        <span class="font-medium">${s.name}</span>
                        <span class="opacity-70 text-xs">
                          ${s.indexer}${s.category_name ? ` · ${s.category_name}` : ""}
                        </span>
                      </button>
                      <button
                        type="button"
                        class="btn btn-xs sm:btn-sm join-item ${btnClass} px-1.5"
                        aria-label="Delete saved search ${s.name}"
                        ?disabled=${busy}
                        @click=${() => this.handleDeleteSavedSearch(s)}
                      >
                        ✕
                      </button>
                    </div>
                  `;
                })}
              </div>
            `
          : nothing
      }
    `;
  }

  private renderSaveDialog(): TemplateResult {
    const categoryLabel = this.selectedCategoryPathLabel();
    const keyword = this.searchQuery.trim();
    return html`
      <dialog
        id="save-search-dialog"
        class="modal modal-bottom sm:modal-middle backdrop-blur-xs"
        closedby="any"
        aria-labelledby="save-search-title"
        @close=${this.handleSaveDialogClose}
      >
        <div class="modal-box">
          <div class="flex items-start justify-between gap-2">
            <h1 id="save-search-title" class="font-bold text-lg">Save search</h1>
            <button
              type="button"
              class="btn btn-sm btn-circle btn-ghost"
              aria-label="Close"
              @click=${() => this.saveDialog?.close()}
            >
              ✕
            </button>
          </div>
          <div class="flex flex-wrap gap-1.5 mt-3">
            ${
              this.selectedIndexer
                ? html`<span class="badge badge-sm badge-neutral">${this.selectedIndexer}</span>`
                : nothing
            }
            ${
              categoryLabel
                ? html`<span class="badge badge-sm badge-outline">${categoryLabel}</span>`
                : nothing
            }
            ${
              keyword
                ? html`<span class="badge badge-sm badge-outline font-mono">${keyword}</span>`
                : nothing
            }
          </div>
          <form @submit=${this.handleSaveSubmit} class="mt-4 space-y-4">
            <label class="form-control w-full">
              <div class="label">
                <span class="label-text">Name</span>
              </div>
              <input
                type="text"
                name="saved-search-name"
                class="input input-bordered w-full"
                placeholder="Name for this search"
                .value=${this.saveName}
                @input=${(e: Event) => {
                  this.saveName = (e.target as HTMLInputElement).value;
                }}
                autofocus
              />
            </label>
            ${
              this.saveDialogError ? html`<div>${renderError(this.saveDialogError)}</div>` : nothing
            }
            <div class="modal-action">
              <button type="button" class="btn btn-ghost" @click=${() => this.saveDialog?.close()}>
                Cancel
              </button>
              <button type="submit" class="btn btn-primary" ?disabled=${this.savingSearch}>
                Save
              </button>
            </div>
          </form>
        </div>
        <form method="dialog" class="modal-backdrop">
          <button type="submit">close</button>
        </form>
      </dialog>
    `;
  }

  render() {
    const isSaved =
      !!this.selectedIndexer &&
      this.savedSearches.some((s) =>
        this.isMatchingSavedSearch(
          s,
          this.selectedIndexer,
          this.selectedCategoryId(),
          this.searchQuery.trim(),
        ),
      );
    return html`
      <div class="flex flex-col h-screen">
        <app-navbar activePage="search"></app-navbar>
        <div
          class="grow p-2 sm:p-4 bg-base-200 text-base-content flex flex-col items-center overflow-y-auto"
          @scroll=${(e: Event) => scrollableOnScroll(e.currentTarget as HTMLElement)}
        >
          <div
            class="bg-base-100 p-2 sm:p-6 rounded-2xl shadow-xl w-full max-w-6xl border border-base-300"
          >
            <form @submit=${this.handleSearch} class="mb-2">
              <div class="join w-full">
                <input
                  name="search-query"
                  class="input input-bordered join-item w-full"
                  placeholder="Search"
                  .value=${this.searchQuery}
                  @input=${this.handleSearchQueryInput}
                />
                <button
                  type="button"
                  class="btn join-item btn-ghost border border-base-300"
                  title="Save search"
                  aria-label="Save search"
                  ?disabled=${!this.selectedIndexer}
                  @click=${this.openSaveDialog}
                >
                  <span
                    class="${
                      isSaved ? "icon-[mdi--bookmark] text-primary" : "icon-[mdi--bookmark-outline]"
                    }"
                    style="width: 1.2em; height: 1.2em;"
                  ></span>
                </button>
                <button class="btn join-item btn-primary" type="submit">
                  <span
                    class="icon-[material-symbols--search]"
                    style="width: 1.2em; height: 1.2em;"
                  ></span>
                </button>
              </div>
            </form>

            ${this.renderSavedSearches()}

            <div class="collapse collapse-arrow mt-2">
              <input
                id="search-collapse"
                type="checkbox"
                .checked=${!this.currentKeyword && !this.currentIndexer && !this.currentCategory}
              />

              <div class="collapse-title p-0 pt-2 pb-2 flex flex-row gap-2">
                <span class="p-2 text-sm">Searching in: </span>
                <div class="breadcrumbs text-sm">
                  <ul>
                    <li>${this.selectedIndexer}</li>
                    ${this.selectedCategoryPath.map((c) => html`<li>${c.name}</li>`)}
                  </ul>
                </div>
              </div>

              <div class="collapse-content p-0">
                <div class="flex flex-col md:flex-row gap-4 overflow-x-auto pb-4 max-w-full">
                  <div class="shrink-0 w-full md:w-60 p-2 bg-base-200 rounded-xl">
                    <h3 class="font-semibold text-base-content/80 mb-3">Indexer</h3>
                    <div class="flex flex-col space-y-2">
                      ${this.indexers.map(
                        (indexer) => html`
                          <button
                            type="button"
                            class="w-full category-item p-2 rounded-lg border border-base-300 text-left font-medium flex items-center justify-between transition-colors bg-base-100 hover:bg-base-200 ${
                              this.selectedIndexer === indexer ? "active" : ""
                            }"
                            aria-pressed=${this.selectedIndexer === indexer}
                            @click=${() => this.handleIndexerChange(indexer)}
                          >
                            <span>${indexer}</span>
                            <span class="ml-2 text-base-content/50 font-bold">›</span>
                          </button>
                        `,
                      )}
                    </div>
                  </div>

                  <div class="scroll-container overflow-x-auto flex space-x-4 pb-2 grow min-w-0">
                    ${this.displayedCategoryLevels.map((categories, index) =>
                      this.renderCategoryLevel(categories, index),
                    )}
                  </div>
                </div>
              </div>
            </div>

            ${
              this.loadError
                ? html`<div class="mt-4">${renderError(this.loadError, this.retryLoad)}</div>`
                : ""
            }
            ${
              this.showIndexerWarning
                ? html`
                    <div class="alert alert-warning mt-4">
                      <span
                        class="icon-[ph--warning-bold]"
                        style="width: 1.2em; height: 1.2em;"
                      ></span>
                      <span>Please choose indexer to search</span>
                    </div>
                  `
                : ""
            }
            ${
              this.isSearching
                ? html`
                    <div
                      class="flex justify-center items-center py-8"
                      role="status"
                      aria-live="polite"
                    >
                      <span class="loading loading-dots loading-lg" aria-hidden="true"></span>
                      <span class="sr-only">Loading...</span>
                    </div>
                  `
                : ""
            }
          </div>
          ${
            this.currentKeyword || this.currentIndexer || this.currentCategory
              ? html`
                  <div class="w-full mt-4">
                    ${
                      this.currentKeyword
                        ? html`<h2 class="text-xl font-semibold mb-4 text-base-content">
                            Result For "${this.currentKeyword}"
                          </h2>`
                        : ""
                    }
                    <resource-list
                      .keyword=${this.currentKeyword}
                      .indexerId=${this.currentIndexer}
                      .category=${this.currentCategory}
                      .page=${this.currentPage}
                    ></resource-list>
                  </div>
                `
              : ""
          }
        </div>
      </div>
      ${this.renderSaveDialog()}
    `;
  }
}
