import {
  html,
  LitElement,
  nothing,
  unsafeCSS,
  css,
  type PropertyValues,
  type TemplateResult,
} from "lit";
import { customElement, state, query } from "lit/decorators.js";

import {
  downloadSubtitle,
  errorMessage,
  fetchResourceDetail,
  type Resource,
  type ResourceDetail,
  type Subtitle,
} from "../utils/api";
import { renderError } from "./error_alert";
import { formatBytes } from "../utils/format";
import { externalLink } from "../utils/links";
import { renderSafeMarkdown } from "../utils/markdown";
import globalStyles from "/src/index.css?inline";
import "./download_button.js";

@customElement("resource-detail-dialog")
export class ResourceDetailDialog extends LitElement {
  static styles = [
    unsafeCSS(globalStyles),
    css`
      dialog:modal {
        overscroll-behavior: contain;
      }
      dialog::backdrop {
        overflow: hidden;
        overscroll-behavior: contain;
      }
      .md-content > :first-child {
        margin-top: 0;
      }
      .md-content > :last-child {
        margin-bottom: 0;
      }
      .md-content p {
        margin: 0.5rem 0;
      }
      .md-content h1,
      .md-content h2,
      .md-content h3,
      .md-content h4,
      .md-content h5,
      .md-content h6 {
        font-weight: 600;
        margin: 0.75rem 0 0.375rem;
        line-height: 1.3;
      }
      .md-content h1 {
        font-size: 1.25rem;
      }
      .md-content h2 {
        font-size: 1.125rem;
      }
      .md-content h3 {
        font-size: 1rem;
      }
      .md-content ul,
      .md-content ol {
        margin: 0.5rem 0;
        padding-left: 1.5rem;
      }
      .md-content ul {
        list-style: disc;
      }
      .md-content ol {
        list-style: decimal;
      }
      .md-content blockquote {
        margin: 0.5rem 0;
        padding-left: 0.75rem;
        border-left: 3px solid color-mix(in oklab, currentColor 25%, transparent);
        opacity: 0.85;
      }
      .md-content pre {
        margin: 0.5rem 0;
        padding: 0.5rem 0.75rem;
        border-radius: 0.375rem;
        background: color-mix(in oklab, currentColor 8%, transparent);
        overflow-x: auto;
        font-size: 0.75rem;
      }
      .md-content code {
        font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
        font-size: 0.85em;
      }
      .md-content :not(pre) > code {
        padding: 0.1rem 0.3rem;
        border-radius: 0.25rem;
        background: color-mix(in oklab, currentColor 10%, transparent);
      }
      .md-content a {
        color: var(--color-primary, currentColor);
        text-decoration: underline;
        word-break: break-all;
      }
      .md-content img {
        max-width: 100%;
        height: auto;
        border-radius: 0.5rem;
        margin: 0.5rem 0;
      }
      .md-content table {
        width: 100%;
        border-collapse: collapse;
        margin: 0.5rem 0;
        font-size: 0.8125rem;
      }
      .md-content th,
      .md-content td {
        border: 1px solid color-mix(in oklab, currentColor 20%, transparent);
        padding: 0.25rem 0.5rem;
        text-align: left;
      }
      .md-content hr {
        margin: 0.75rem 0;
        border: 0;
        border-top: 1px solid color-mix(in oklab, currentColor 20%, transparent);
      }
    `,
  ];

  @query("dialog")
  private dialog!: HTMLDialogElement;

  @state()
  private indexerId = "";

  @state()
  private resource: Resource | null = null;

  @state()
  private detail: ResourceDetail | null = null;

  @state()
  private isLoading = false;

  @state()
  private error: string | null = null;

  @state()
  private downloadingSubtitleIds = new Set<string>();

  @state()
  private subtitleErrors = new Map<string, string>();

  private requestSeq = 0;
  private mdRenderSeq = 0;

  // Shows the list data at once, then loads the detail.
  public open(indexerId: string, resource: Resource): void {
    this.indexerId = indexerId;
    this.resource = resource;
    this.detail = null;
    this.downloadingSubtitleIds = new Set();
    this.subtitleErrors = new Map();
    void this.load();
    if (!this.dialog.open) this.dialog.showModal();
  }

  private retry = () => {
    void this.load();
  };

  private async load() {
    const seq = ++this.requestSeq;
    const id = this.resource?.id;
    if (!id) return;
    this.isLoading = true;
    this.error = null;
    try {
      const detail = await fetchResourceDetail(this.indexerId, id);
      if (seq !== this.requestSeq) return;
      this.detail = detail;
    } catch (error) {
      if (seq !== this.requestSeq) return;
      console.error("Failed to fetch resource detail:", error);
      this.error = errorMessage(error);
    }
    this.isLoading = false;
  }

  private close = () => {
    this.dialog.close();
  };

  private handleClose = () => {
    // Invalidate any in-flight request once the dialog is dismissed.
    this.requestSeq++;
    this.mdRenderSeq++;
  };

  protected override updated(changed: PropertyValues): void {
    if (!changed.has("detail")) return;
    const description = this.detail?.description;
    if (description && this.renderRoot.querySelector(".md-content")) {
      void this.renderDescriptionContent(description);
    } else {
      this.mdRenderSeq++;
    }
  }

  private async renderDescriptionContent(description: string): Promise<void> {
    const seq = ++this.mdRenderSeq;
    const tmp = document.createElement("div");
    await renderSafeMarkdown(tmp, description);
    if (seq !== this.mdRenderSeq) return;
    const container = this.renderRoot.querySelector(".md-content");
    if (!container) return;
    container.replaceChildren(...tmp.childNodes);
  }

  private async handleSubtitleDownload(sub: Subtitle): Promise<void> {
    if (this.downloadingSubtitleIds.has(sub.id)) return;
    const seq = this.requestSeq;
    const nextDownloading = new Set(this.downloadingSubtitleIds);
    nextDownloading.add(sub.id);
    this.downloadingSubtitleIds = nextDownloading;

    if (this.subtitleErrors.has(sub.id)) {
      const nextErrors = new Map(this.subtitleErrors);
      nextErrors.delete(sub.id);
      this.subtitleErrors = nextErrors;
    }

    try {
      await downloadSubtitle(this.indexerId, sub.id, sub.filename || sub.name);
    } catch (error) {
      if (seq !== this.requestSeq) return;
      console.error("Failed to download subtitle:", error);
      const nextErrors = new Map(this.subtitleErrors);
      nextErrors.set(sub.id, errorMessage(error));
      this.subtitleErrors = nextErrors;
    } finally {
      if (seq === this.requestSeq) {
        const afterDownloading = new Set(this.downloadingSubtitleIds);
        afterDownloading.delete(sub.id);
        this.downloadingSubtitleIds = afterDownloading;
      }
    }
  }

  private renderSubtitles(detail: ResourceDetail): TemplateResult | typeof nothing {
    const subtitles = detail.subtitles ?? [];
    if (subtitles.length === 0) return nothing;
    return html`
      <h4 class="font-medium mt-3 mb-1">Subtitles (${subtitles.length})</h4>
      <div class="max-h-48 overflow-auto">
        <table class="table table-xs">
          <tbody>
            ${subtitles.map((sub) => {
              const isDownloading = this.downloadingSubtitleIds.has(sub.id);
              const subError = this.subtitleErrors.get(sub.id);
              return html`<tr>
                <td class="break-all">${sub.filename || sub.name}</td>
                <td class="whitespace-nowrap text-right">${formatBytes(sub.size)}</td>
                <td class="whitespace-nowrap text-right">
                  ${
                    isDownloading
                      ? html`<button
                          class="btn btn-xs btn-info"
                          disabled
                          role="status"
                          aria-live="polite"
                        >
                          <span
                            class="loading loading-spinner loading-xs"
                            aria-hidden="true"
                          ></span>
                          <span class="sr-only">Downloading...</span>
                        </button>`
                      : subError
                        ? html`<button
                            class="btn btn-xs btn-error"
                            title=${subError}
                            @click=${() => void this.handleSubtitleDownload(sub)}
                          >
                            Failed
                          </button>`
                        : html`<button
                            class="btn btn-xs btn-info"
                            @click=${() => void this.handleSubtitleDownload(sub)}
                          >
                            Download
                          </button>`
                  }
                </td>
              </tr>`;
            })}
          </tbody>
        </table>
      </div>
    `;
  }

  private renderFiles(detail: ResourceDetail): TemplateResult | typeof nothing {
    const files = detail.files ?? [];
    if (files.length === 0) return nothing;
    const total = files.reduce((sum, f) => sum + f.size, 0);
    return html`
      <h4 class="font-medium mt-3 mb-1">Files (${files.length}, ${formatBytes(total)})</h4>
      <div class="max-h-64 overflow-auto">
        <table class="table table-xs">
          <tbody>
            ${files.map(
              (f) =>
                html`<tr>
                  <td class="break-all">${f.name}</td>
                  <td class="whitespace-nowrap text-right">${formatBytes(f.size)}</td>
                </tr>`,
            )}
          </tbody>
        </table>
      </div>
    `;
  }

  // Text only: mediainfo stays raw, never rendered as HTML.
  private renderText(title: string, text: string | undefined): TemplateResult | typeof nothing {
    if (!text) return nothing;
    return html`
      <details class="collapse collapse-arrow bg-base-200 mt-3">
        <summary class="collapse-title font-medium">${title}</summary>
        <div class="collapse-content">
          <pre class="text-xs whitespace-pre-wrap break-all">${text}</pre>
        </div>
      </details>
    `;
  }

  private renderDescription(description: string | undefined): TemplateResult | typeof nothing {
    if (!description) return nothing;
    return html`
      <details class="collapse collapse-arrow bg-base-200 mt-3">
        <summary class="collapse-title font-medium">Description</summary>
        <div class="collapse-content">
          <div class="md-content text-sm break-words"></div>
        </div>
      </details>
    `;
  }

  private renderBody(r: Resource): TemplateResult {
    const detail = this.detail;
    const images = detail?.images ?? [];
    return html`
      <div class="flex flex-wrap gap-1 mt-2">
        <span class="badge badge-outline badge-primary">${r.category}</span>
        <span class="badge badge-outline badge-secondary">${formatBytes(r.size)}</span>
        ${
          r.resolution
            ? html`<span class="badge badge-outline badge-info">${r.resolution}</span>`
            : nothing
        }
        ${r.free ? html`<span class="badge badge-success">Free</span>` : nothing}
        <span class="badge badge-info">
          <span class="icon-[icons8--up-round]"></span>
          ${r.seeders}
        </span>
        <span class="badge badge-neutral">${r.leechers}</span>
      </div>
      ${
        this.isLoading
          ? html`<div class="flex justify-center py-6" role="status" aria-live="polite">
              <span class="loading loading-spinner loading-lg" aria-hidden="true"></span>
              <span class="sr-only">Loading...</span>
            </div>`
          : nothing
      }
      ${this.error ? html`<div class="mt-3">${renderError(this.error, this.retry)}</div>` : nothing}
      ${
        detail
          ? html`
              ${
                images.length > 0
                  ? html`<div class="flex overflow-x-auto gap-2 mt-3">
                      ${images.map(
                        (src) =>
                          html`<img
                            src="${src}"
                            alt=""
                            class="h-48 w-auto rounded"
                            loading="lazy"
                          />`,
                      )}
                    </div>`
                  : nothing
              }
              ${this.renderSubtitles(detail)} ${this.renderFiles(detail)}
              ${this.renderText("Mediainfo", detail.mediainfo)}
              ${this.renderDescription(detail.description)}
            `
          : nothing
      }
    `;
  }

  render() {
    const r = this.resource;
    return html`
      <dialog
        class="modal modal-bottom sm:modal-middle backdrop-blur-xs"
        closedby="any"
        aria-labelledby="detail-title"
        @close=${this.handleClose}
      >
        <div class="modal-box max-w-4xl">
          ${
            r
              ? html`
                  <div class="flex items-start justify-between gap-2">
                    <div class="min-w-0">
                      <h3 id="detail-title" class="font-bold text-lg break-all">
                        ${r.title || "Untitled Resource"}
                      </h3>
                      ${
                        r.title2
                          ? html`<p class="text-base-content/80 break-all">${r.title2}</p>`
                          : nothing
                      }
                    </div>
                    <button
                      class="btn btn-sm btn-circle btn-ghost"
                      aria-label="Close"
                      @click=${this.close}
                    >
                      ✕
                    </button>
                  </div>
                  ${this.renderBody(r)}
                  <div class="modal-action items-center">
                    ${
                      externalLink({
                        url: r.detailsUrl,
                        class: "btn btn-sm btn-ghost",
                        label: "Open on indexer",
                        content: "Open on indexer",
                      }) ?? nothing
                    }
                    <download-button
                      indexerId="${this.indexerId}"
                      resourceId="${r.id}"
                    ></download-button>
                  </div>
                `
              : nothing
          }
        </div>
        <form method="dialog" class="modal-backdrop">
          <button type="submit">close</button>
        </form>
      </dialog>
    `;
  }
}
