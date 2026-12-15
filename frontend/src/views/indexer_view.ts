import {
  html,
  LitElement,
  nothing,
  unsafeCSS,
  css,
  type TemplateResult,
  type PropertyValues,
} from "lit";
import { customElement, property, state } from "lit/decorators.js";

import { type Category, errorMessage, fetchIndexerCategories, seg } from "../utils/api";
import { renderError } from "../components/error_alert";
import "../components/navbar.ts";
import "../components/resource_list.ts";
import { scrollableOnScroll } from "../utils/scroll_to_top";
import globalStyles from "/src/index.css?inline";

@customElement("indexer-view")
export class IndexerView extends LitElement {
  static styles = [
    unsafeCSS(globalStyles),
    css`
      /* To prevent items from splitting across columns */
      .break-inside-avoid-column {
        break-inside: avoid-column;
      }
    `,
  ];

  @property({ type: String })
  public indexerId: string = "";

  @state()
  private categories: Category[] = [];

  @state()
  private categoriesError: string | null = null;

  @state()
  private collapsedCategories: Set<string> = new Set();

  @property({ type: String })
  public category: string = "";

  @property({ type: Number })
  public page: number = 1;

  @state()
  private sidebarVisible: boolean = true;

  @state()
  private isDesktop: boolean = true;

  private desktopQuery: MediaQueryList | null = null;

  private handleDesktopChange = (e: MediaQueryListEvent) => {
    this.isDesktop = e.matches;
    this.sidebarVisible = e.matches;
  };

  @state()
  private sidebarWidth: number = 256;

  @state()
  private isResizing: boolean = false;

  private readonly sidebarWidthStorageKey = "indexer-sidebar-width";

  private readonly sidebarMinWidth = 160;

  private readonly sidebarMaxWidth = 600;

  private handleSidebarToggle(): void {
    this.sidebarVisible = !this.sidebarVisible;
  }

  private clampSidebarWidth(width: number): number {
    return Math.min(this.sidebarMaxWidth, Math.max(this.sidebarMinWidth, Math.round(width)));
  }

  private persistSidebarWidth(): void {
    localStorage.setItem(this.sidebarWidthStorageKey, String(this.sidebarWidth));
  }

  private handleSidebarResizeKeydown(e: KeyboardEvent): void {
    let delta = 0;
    if (e.key === "ArrowLeft") {
      delta = -16;
    } else if (e.key === "ArrowRight") {
      delta = 16;
    } else {
      return;
    }
    e.preventDefault();
    this.sidebarWidth = this.clampSidebarWidth(this.sidebarWidth + delta);
    this.persistSidebarWidth();
  }

  private handleSidebarResizeStart(e: PointerEvent): void {
    if (e.button !== 0) {
      return;
    }
    e.preventDefault();
    const target = e.currentTarget as HTMLElement;
    target.setPointerCapture(e.pointerId);
    this.isResizing = true;

    const onMove = (ev: PointerEvent): void => {
      this.sidebarWidth = this.clampSidebarWidth(ev.clientX);
    };
    const onEnd = (): void => {
      target.removeEventListener("pointermove", onMove);
      target.removeEventListener("pointerup", onEnd);
      target.removeEventListener("pointercancel", onEnd);
      this.persistSidebarWidth();
      this.isResizing = false;
    };
    target.addEventListener("pointermove", onMove);
    target.addEventListener("pointerup", onEnd);
    target.addEventListener("pointercancel", onEnd);
  }

  private toggleCategory(categoryId: string, e: Event): void {
    e.preventDefault();
    e.stopPropagation();
    const next = new Set(this.collapsedCategories);
    if (next.has(categoryId)) {
      next.delete(categoryId);
    } else {
      next.add(categoryId);
    }
    this.collapsedCategories = next;
  }

  private handleCategoryLinkClick = (): void => {
    if (!this.isDesktop) {
      this.sidebarVisible = false;
    }
  };

  private renderCategory(
    category: Category,
    depth = 0,
    siblingsHaveChildren = false,
  ): TemplateResult {
    const isActive = this.category === category.id;
    const hasChildren = Boolean(category.subCategories && category.subCategories.length > 0);
    const isExpanded = !this.collapsedCategories.has(category.id);
    const showIndentSlot = depth > 0 || siblingsHaveChildren;
    const paddingStart = showIndentSlot ? `${0.25 + depth * 0.75}rem` : "0.75rem";
    const rowStateClass = isActive
      ? "bg-primary/15 text-primary font-medium"
      : "hover:bg-base-content/8 hover:text-base-content";
    const linkDepthClass = isActive
      ? ""
      : depth === 0
        ? "text-sm font-semibold text-base-content"
        : depth === 1
          ? "text-sm font-medium text-base-content/85"
          : "text-[13px] font-normal text-base-content/70";
    const childrenHaveChildren = hasChildren
      ? category.subCategories.some((c) => c.subCategories && c.subCategories.length > 0)
      : false;

    return html`
      <li class="${depth === 0 ? "mt-1 first:mt-0" : ""}">
        <div
          class="flex items-center gap-0.5 rounded-lg transition-colors duration-150 ${rowStateClass}"
          style="padding-inline-start: ${paddingStart}"
        >
          ${
            hasChildren
              ? html`<button
                  type="button"
                  class="flex items-center justify-center w-6 h-6 shrink-0 rounded-md text-base-content/50 hover:text-base-content hover:bg-base-content/10 focus-visible:outline-2 focus-visible:outline-primary"
                  aria-expanded=${isExpanded ? "true" : "false"}
                  aria-label="Toggle ${category.name}"
                  @click=${(e: Event) => this.toggleCategory(category.id, e)}
                >
                  <span
                    class="icon-[mdi--chevron-right] w-4 h-4 motion-safe:transition-transform motion-safe:duration-150 ${
                      isExpanded ? "rotate-90" : ""
                    }"
                    aria-hidden="true"
                  ></span>
                </button>`
              : showIndentSlot
                ? html`<span class="w-6 shrink-0" aria-hidden="true"></span>`
                : nothing
          }
          <a
            href="/indexers/${seg(this.indexerId)}/${seg(category.id)}"
            aria-current=${isActive ? "page" : nothing}
            class="flex-1 min-w-0 py-1.5 pr-2.5 rounded-lg truncate focus-visible:outline-2 focus-visible:outline-primary ${linkDepthClass}"
            @click=${this.handleCategoryLinkClick}
          >
            <span class="truncate">${category.name}</span>
          </a>
        </div>
        ${
          hasChildren && isExpanded
            ? html`
                <ul class="flex flex-col gap-0.5 mt-0.5">
                  ${category.subCategories.map((child) =>
                    this.renderCategory(child, depth + 1, childrenHaveChildren),
                  )}
                </ul>
              `
            : nothing
        }
      </li>
    `;
  }

  connectedCallback() {
    super.connectedCallback();
    if (typeof window !== "undefined") {
      this.desktopQuery = window.matchMedia?.("(min-width: 1024px)") ?? null;
      this.isDesktop = this.desktopQuery?.matches ?? window.innerWidth >= 1024;
      this.desktopQuery?.addEventListener("change", this.handleDesktopChange);
      if (!this.isDesktop) {
        this.sidebarVisible = false;
      }
    }
    const saved = localStorage.getItem(this.sidebarWidthStorageKey);
    if (saved) {
      const parsed = parseInt(saved, 10);
      if (!Number.isNaN(parsed)) {
        this.sidebarWidth = this.clampSidebarWidth(parsed);
      }
    }
  }

  disconnectedCallback() {
    this.desktopQuery?.removeEventListener("change", this.handleDesktopChange);
    this.desktopQuery = null;
    super.disconnectedCallback();
  }

  private findCategoryName(id: string, categories: Category[]): string | null {
    for (const category of categories) {
      if (category.id === id) {
        return category.name;
      }
      if (category.subCategories) {
        const found = this.findCategoryName(id, category.subCategories);
        if (found) {
          return found;
        }
      }
    }
    return null;
  }

  protected willUpdate(changedProperties: PropertyValues): void {
    if (changedProperties.has("indexerId")) {
      this.categories = [];
      this.collapsedCategories = new Set();
      void this.fetchIndexerCategories();
    }

    if (this.indexerId) {
      let title = "AutoGet - " + this.indexerId;
      if (this.category && this.categories.length > 0) {
        const categoryName = this.findCategoryName(this.category, this.categories);
        if (categoryName) {
          title += ` - ${categoryName}`;
        }
      }
      title += ` - Page ${this.page}`;
      document.title = title;
    }
  }

  private retryCategories = () => {
    void this.fetchIndexerCategories();
  };

  private async fetchIndexerCategories() {
    const indexerId = this.indexerId;
    this.categoriesError = null;
    try {
      const categories = await fetchIndexerCategories(indexerId);
      if (indexerId === this.indexerId) this.categories = categories;
    } catch (error) {
      if (indexerId !== this.indexerId) return;
      console.error("Failed to fetch categories:", error);
      this.categories = [];
      this.categoriesError = errorMessage(error);
    }
  }

  render() {
    const isDesktop = this.isDesktop;
    const sidebarDesktopStyle = this.sidebarVisible
      ? `width: ${this.sidebarWidth}px;`
      : "width: 0;";
    const transitionClass = this.isResizing ? "" : "transition-all duration-300 ease-in-out";

    return html`
      <div class="flex flex-col h-screen relative" @sidebar-toggle=${this.handleSidebarToggle}>
        <app-navbar
          .activePage=${this.indexerId}
          .sidebarVisible=${this.sidebarVisible}
        ></app-navbar>

        <!-- Mobile Drawer Overlay Backdrop -->
        ${
          !isDesktop && this.sidebarVisible
            ? html`
                <div
                  class="fixed inset-0 bg-black/50 z-30 lg:hidden"
                  @click=${this.handleSidebarToggle}
                ></div>
              `
            : ""
        }

        <div class="flex flex-row grow overflow-hidden relative">
          <!-- Sidebar: drawer on mobile, static on desktop -->
          <div
            class="bg-base-200 overflow-y-auto overflow-x-hidden ${transitionClass} ${
              this.sidebarVisible ? "" : "opacity-0 pointer-events-none"
            } lg:relative lg:shrink-0 lg:z-auto fixed inset-y-0 left-0 z-40 max-w-[85vw] shadow-2xl lg:shadow-none"
            style=${isDesktop ? sidebarDesktopStyle : this.sidebarVisible ? "width: 280px;" : "width: 0;"}
            id="left-panel-categories"
          >
            <div class="flex items-center justify-between p-3 border-b border-base-300 lg:hidden">
              <span class="font-bold text-sm">Categories</span>
              <button
                class="btn btn-ghost btn-xs btn-circle"
                aria-label="Close categories"
                @click=${this.handleSidebarToggle}
              >
                ✕
              </button>
            </div>
            <nav aria-label="Categories" class="p-2">
              <ul class="flex flex-col gap-0.5 select-none">
                ${this.categories.map((category) =>
                  this.renderCategory(
                    category,
                    0,
                    this.categories.some((c) => c.subCategories && c.subCategories.length > 0),
                  ),
                )}
              </ul>
            </nav>
            ${
              this.categoriesError
                ? html`<div class="p-2">
                    ${renderError(
                      `Failed to load categories: ${this.categoriesError}`,
                      this.retryCategories,
                    )}
                  </div>`
                : ""
            }
          </div>

          <!-- Resize divider handle (desktop only) -->
          <div
            class="hidden lg:block ${this.sidebarVisible ? "w-1.5" : "w-0"} shrink-0 cursor-col-resize select-none ${
              this.isResizing ? "bg-primary" : "hover:bg-primary/50"
            } focus-visible:bg-primary focus-visible:outline-none ${transitionClass}"
            style="touch-action: none;"
            role="separator"
            aria-orientation="vertical"
            aria-label="Resize sidebar"
            aria-valuenow=${this.sidebarWidth}
            aria-valuemin=${this.sidebarMinWidth}
            aria-valuemax=${this.sidebarMaxWidth}
            tabindex=${this.sidebarVisible ? "0" : "-1"}
            aria-hidden=${this.sidebarVisible ? "false" : "true"}
            @keydown=${this.handleSidebarResizeKeydown}
            @pointerdown=${this.handleSidebarResizeStart}
          ></div>

          <!-- Main content -->
          <div
            class="grow min-w-0 p-2 sm:p-4 overflow-y-auto"
            id="content"
            @scroll=${(e: Event) => scrollableOnScroll(e.currentTarget as HTMLElement)}
          >
            <resource-list
              .indexerId=${this.indexerId}
              .category=${this.category}
              .page=${this.page}
            ></resource-list>
          </div>
        </div>
      </div>
    `;
  }
}
