import { marked, Renderer } from "marked";
import DOMPurify from "dompurify";
import "github-markdown-css/github-markdown.css";
import * as api from "../api.js";

const IMAGE_EXTENSIONS = new Set(["jpg", "jpeg", "png", "gif", "webp", "bmp", "svg", "heic"]);
const DATA_IMAGE_PATTERN = /^data:image\/(?:png|jpe?g|gif|webp|bmp);base64,/i;

function escapeHtml(text) {
  return String(text ?? "").replace(/[&<>"']/g, (char) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[char]);
}

function extensionOf(name) {
  const value = String(name || "");
  const index = value.lastIndexOf(".");
  return index < 0 ? "" : value.slice(index + 1).toLowerCase();
}

function isImageEntry(entry) {
  return Boolean(entry && !entry.isDir && IMAGE_EXTENSIONS.has(extensionOf(entry.name)));
}

function joinRemote(dir, name) {
  const base = !dir || dir === "/" ? "" : String(dir).replace(/\/+$/, "");
  return `${base}/${String(name).replace(/^\/+/, "")}` || "/";
}

function formatBytes(value) {
  const size = Number(value || 0);
  if (!Number.isFinite(size) || size <= 0) return "";
  const units = ["B", "KB", "MB", "GB"];
  let number = size;
  let index = 0;
  while (number >= 1024 && index < units.length - 1) {
    number /= 1024;
    index += 1;
  }
  return `${number >= 100 || index === 0 ? Math.round(number) : number.toFixed(1)} ${units[index]}`;
}

function kindLabel(kind) {
  if (kind === "image") return "图片";
  if (kind === "text") return "纯文本";
  if (kind === "markdown") return "Markdown";
  if (kind === "pdf") return "PDF";
  return "文件";
}

// Markdown 中的图片：只允许内嵌的常见位图 data URL。相对路径、远程地址
// 和 SVG 都替换成灰色占位框，避免应用意外访问网络或执行脚本。
const markdownRenderer = new Renderer();
markdownRenderer.image = ({ href, title, text }) => {
  const alt = escapeHtml(text || "图片");
  if (DATA_IMAGE_PATTERN.test(String(href || "").trim())) {
    const titleAttr = title ? ` title="${escapeHtml(title)}"` : "";
    return `<img src="${escapeHtml(href)}" alt="${alt}"${titleAttr}>`;
  }
  const titleText = text ? `<small>${escapeHtml(text)}</small>` : "";
  return `<span class="md-image-placeholder" role="img" aria-label="图片暂不支持显示"><span class="md-image-placeholder-icon">▧</span><em>图片暂不支持显示</em>${titleText}</span>`;
};
marked.use({ gfm: true, breaks: false, renderer: markdownRenderer });

const SANITIZE_CONFIG = {
  USE_PROFILES: { html: true },
  FORBID_TAGS: [
    "script", "style", "iframe", "object", "embed", "form", "button", "textarea",
    "select", "option", "link", "meta", "base", "audio", "video", "source", "track",
    "svg", "math",
  ],
  FORBID_ATTR: ["style", "srcdoc", "formaction", "autofocus", "ping"],
  ALLOW_DATA_ATTR: false,
};

function isDangerousURL(value) {
  const normalized = String(value || "").replace(/[\u0000-\u0020]+/g, "").toLowerCase();
  return normalized.startsWith("javascript:")
    || normalized.startsWith("vbscript:")
    || normalized.startsWith("file:")
    || normalized.startsWith("data:text/html")
    || normalized.startsWith("data:application/");
}

function isExternalLink(value) {
  return /^(https?:|mailto:)/i.test(String(value || "").trim());
}

// 先交给 DOMPurify（移除 script、事件属性和 javascript: 地址），再做一次
// 显式复核：任何 on* 属性、style 和内联框架都不保留。最后把链接改成
// data-external-href，点击时交给系统浏览器，应用内不会发生跳转。
export function sanitizeMarkdown(html) {
  const clean = DOMPurify.sanitize(html, SANITIZE_CONFIG);
  const template = document.createElement("template");
  template.innerHTML = clean;

  template.content.querySelectorAll("*").forEach((element) => {
    [...element.attributes].forEach((attribute) => {
      const name = attribute.name.toLowerCase();
      const value = attribute.value;
      if (name.startsWith("on") || name === "style" || name === "srcdoc" || name === "formaction") {
        element.removeAttribute(attribute.name);
        return;
      }
      if ((name === "href" || name === "src" || name === "xlink:href") && isDangerousURL(value)) {
        element.removeAttribute(attribute.name);
      }
    });
  });

  // Markdown 文本里的原始 HTML 也可能带 <img>。只保留内嵌的常见位图
  // data URL，其余替换成灰色占位框，避免应用访问网络或加载外部资源。
  template.content.querySelectorAll("img").forEach((image) => {
    const src = String(image.getAttribute("src") || "").trim();
    if (DATA_IMAGE_PATTERN.test(src)) {
      image.removeAttribute("srcset");
      return;
    }
    const placeholder = document.createElement("span");
    placeholder.className = "md-image-placeholder";
    placeholder.setAttribute("role", "img");
    placeholder.setAttribute("aria-label", "图片暂不支持显示");
    const icon = document.createElement("span");
    icon.className = "md-image-placeholder-icon";
    icon.textContent = "▧";
    const label = document.createElement("em");
    label.textContent = "图片暂不支持显示";
    placeholder.append(icon, label);
    const alt = image.getAttribute("alt");
    if (alt) {
      const detail = document.createElement("small");
      detail.textContent = alt;
      placeholder.append(detail);
    }
    image.replaceWith(placeholder);
  });

  template.content.querySelectorAll("a[href]").forEach((link) => {
    const href = link.getAttribute("href") || "";
    if (isExternalLink(href)) {
      link.setAttribute("data-external-href", href);
      link.classList.add("md-external-link");
      link.setAttribute("title", "用系统浏览器打开");
    } else {
      link.classList.add("md-link-disabled");
      link.setAttribute("title", "此链接无法在应用内打开");
    }
    link.removeAttribute("href");
    link.removeAttribute("target");
    link.removeAttribute("rel");
  });

  return template.innerHTML;
}

export class PreviewDialog {
  constructor(root) {
    this.root = root || document.createElement("div");
    if (!this.root.isConnected) document.body.append(this.root);
    this.entry = null;
    this.siblings = [];
    this.peerId = "";
    this.directory = "/";
    this.onDownload = null;
    this.onIssue = null;
    this.onError = null;
    this.requestSeq = 0;
    this.result = null;
    this.imageFit = true;
    this.markdownView = "rendered";
    this.objectURL = "";

    this.root.addEventListener("click", (event) => this.handleClick(event));
    document.addEventListener("keydown", (event) => this.handleKeyDown(event));
  }

  isOpen() {
    return Boolean(this.root?.querySelector(".preview-backdrop"));
  }

  imageSiblings() {
    return this.siblings.filter((entry) => isImageEntry(entry));
  }

  currentImageIndex() {
    const images = this.imageSiblings();
    const index = images.findIndex((entry) => entry.name === this.entry?.name && entry.isDir === this.entry?.isDir);
    return index;
  }

  async open({ entry, siblings = [], peerId, directory, onDownload, onIssue, onError }) {
    if (!entry) return;
    this.entry = entry;
    this.siblings = siblings;
    this.peerId = peerId;
    this.directory = directory || "/";
    this.onDownload = onDownload;
    this.onIssue = onIssue;
    this.onError = onError;
    this.imageFit = true;
    this.markdownView = "rendered";
    this.result = null;
    document.body.classList.add("preview-open");
    this.renderShell({ loading: true });
    this.root.querySelector(".preview-close")?.focus();
    await this.load(entry);
  }

  close() {
    this.requestSeq += 1;
    this.revokeObjectURL();
    this.result = null;
    this.entry = null;
    this.root.innerHTML = "";
    document.body.classList.remove("preview-open");
  }

  async load(entry) {
    if (!entry) return;
    this.revokeObjectURL();
    this.entry = entry;
    this.result = null;
    const sequence = ++this.requestSeq;
    this.renderShell({ loading: true });

    let result;
    try {
      result = await api.previewPeerFile({
        peerId: this.peerId,
        path: joinRemote(this.directory, entry.name),
      });
    } catch (error) {
      if (sequence !== this.requestSeq) return;
      this.renderShell();
      this.renderError(api.errorMessage(error));
      return;
    }
    if (sequence !== this.requestSeq) return;

    if (result?.needsPassword || result?.certificateChanged) {
      this.close();
      this.onIssue?.(result);
      return;
    }
    if (!result?.ok) {
      this.renderShell();
      this.renderError(result?.message || "无法读取该文件");
      return;
    }

    this.result = result;
    this.renderShell();
    this.renderContent();
    this.root.querySelector(".preview-close")?.focus();
  }

  renderShell({ loading = false } = {}) {
    const entry = this.entry;
    if (!entry) return;
    const result = this.result;
    const images = this.imageSiblings();
    const showNavigation = isImageEntry(entry) && images.length > 1;
    const index = this.currentImageIndex();
    const size = formatBytes(result?.size > 0 ? result.size : entry.sizeBytes);
    const subtitle = [loading ? "正在读取…" : kindLabel(result?.kind || entry.type), size].filter(Boolean).join(" · ");
    const encoding = result?.encoding
      ? `<span class="preview-encoding" title="文本编码">${escapeHtml(result.encoding)}</span>`
      : "";
    const fitButton = isImageEntry(entry)
      ? `<button class="button button-compact preview-action" data-preview-action="toggle-fit">${this.imageFit ? "实际大小" : "适应窗口"}</button>`
      : "";
    const markdownButton = result?.kind === "markdown"
      ? `<button class="button button-compact preview-action" data-preview-action="toggle-markdown">${this.markdownView === "rendered" ? "查看源文本" : "查看渲染效果"}</button>`
      : "";
    const navigationButtons = showNavigation
      ? `<div class="preview-image-nav"><button class="icon-button icon-button-compact icon-button-plain" data-preview-action="prev-image" title="上一张（←）" aria-label="上一张图片">‹</button><span>${index >= 0 ? index + 1 : 1} / ${images.length}</span><button class="icon-button icon-button-compact icon-button-plain" data-preview-action="next-image" title="下一张（→）" aria-label="下一张图片">›</button></div>`
      : "";

    this.root.innerHTML = `<div class="preview-backdrop">
      <section class="preview-dialog" role="dialog" aria-modal="true" aria-label="预览 ${escapeHtml(entry.name)}">
        <header class="preview-header">
          <div class="preview-heading">
            <span class="preview-kind-icon">${isImageEntry(entry) ? "▧" : result?.kind === "pdf" ? "PDF" : result?.kind === "markdown" ? "M↓" : "TXT"}</span>
            <div class="preview-title-block">
              <h2 title="${escapeHtml(entry.name)}">${escapeHtml(entry.name)}</h2>
              <p>${escapeHtml(subtitle)}</p>
            </div>
          </div>
          <div class="preview-actions">
            ${navigationButtons}
            ${navigationButtons ? '<span class="preview-action-divider"></span>' : ""}
            ${encoding}
            ${markdownButton}
            ${fitButton}
            <button class="button button-primary button-compact preview-download" data-preview-action="download">下载</button>
            <button class="icon-button icon-button-compact icon-button-plain dialog-x preview-close" data-preview-action="close" aria-label="关闭预览" title="关闭预览">×</button>
          </div>
        </header>
        <div class="preview-body">${loading ? this.loadingMarkup() : ""}</div>
      </section>
    </div>`;
  }

  loadingMarkup() {
    return `<div class="preview-state preview-loading" role="status"><span class="preview-spinner"></span><strong>正在加载预览…</strong></div>`;
  }

  renderContent() {
    const body = this.root.querySelector(".preview-body");
    if (!body || !this.result) return;
    const result = this.result;
    if (result.tooLarge) {
      body.innerHTML = this.stateMarkup("!", "无法预览", result.message || "文件过大，请下载后查看", "warning");
      return;
    }
    if (result.kind === "unsupported") {
      body.innerHTML = this.stateMarkup("▤", "暂不支持预览", result.message || "此类型不支持预览，可以下载后打开");
      return;
    }
    if (result.kind === "image") {
      if (extensionOf(this.entry?.name) === "heic") {
        this.renderHEIC(body, result);
        return;
      }
      body.innerHTML = `<div class="preview-image-stage ${this.imageFit ? "is-fit" : "is-actual"}"><img class="preview-image-element" src="${escapeHtml(result.dataUrl)}" alt="${escapeHtml(result.name || this.entry?.name || "图片")}" draggable="false"></div>`;
      return;
    }
    if (result.kind === "pdf") {
      body.innerHTML = `<iframe class="preview-pdf-frame" src="${escapeHtml(result.dataUrl)}" title="${escapeHtml(result.name || this.entry?.name || "PDF")}" referrerpolicy="no-referrer"></iframe>`;
      return;
    }
    if (result.kind === "markdown") {
      if (this.markdownView === "source") {
        body.innerHTML = this.textMarkup(result.text);
        return;
      }
      const rendered = sanitizeMarkdown(marked.parse(result.text || ""));
      body.innerHTML = `<div class="preview-markdown-scroll"><article class="markdown-body preview-markdown-body">${rendered}</article></div>`;
      return;
    }
    body.innerHTML = this.textMarkup(result.text);
  }

  async renderHEIC(body, result) {
    body.innerHTML = this.loadingMarkup();
    try {
      const [{ heicTo }, response] = await Promise.all([
        import("heic-to"),
        fetch(result.dataUrl),
      ]);
      if (!response.ok) throw new Error("无法读取 HEIC 图片");
      const source = await response.blob();
      const converted = await heicTo({ blob: source, type: "image/jpeg", quality: 0.92 });
      if (this.result !== result || !body.isConnected) return;
      this.objectURL = URL.createObjectURL(converted);
      body.innerHTML = `<div class="preview-image-stage ${this.imageFit ? "is-fit" : "is-actual"}"><img class="preview-image-element" src="${this.objectURL}" alt="${escapeHtml(result.name || this.entry?.name || "图片")}" draggable="false"></div>`;
    } catch (error) {
      if (this.result !== result || !body.isConnected) return;
      body.innerHTML = this.stateMarkup("!", "预览失败", error?.message || "无法解码 HEIC 图片", "error");
    }
  }

  revokeObjectURL() {
    if (!this.objectURL) return;
    URL.revokeObjectURL(this.objectURL);
    this.objectURL = "";
  }

  textMarkup(text) {
    return `<div class="preview-text-scroll"><pre class="preview-text-content">${escapeHtml(text || "")}</pre></div>`;
  }

  stateMarkup(icon, title, message, tone = "") {
    return `<div class="preview-state ${tone ? `is-${tone}` : ""}">
      <span class="preview-state-icon">${icon}</span>
      <strong>${escapeHtml(title)}</strong>
      <p>${escapeHtml(message)}</p>
      <button class="button button-primary" data-preview-action="download">下载文件</button>
    </div>`;
  }

  renderError(message) {
    const body = this.root.querySelector(".preview-body");
    if (!body) return;
    body.innerHTML = this.stateMarkup("!", "预览失败", message || "无法读取该文件", "error");
  }

  navigateImage(delta) {
    const images = this.imageSiblings();
    if (images.length < 2) return;
    let index = this.currentImageIndex();
    if (index < 0) index = 0;
    index = (index + delta + images.length) % images.length;
    this.load(images[index]);
  }

  toggleFit() {
    this.imageFit = !this.imageFit;
    const button = this.root.querySelector('[data-preview-action="toggle-fit"]');
    if (button) button.textContent = this.imageFit ? "实际大小" : "适应窗口";
    const stage = this.root.querySelector(".preview-image-stage");
    if (stage) {
      stage.classList.toggle("is-fit", this.imageFit);
      stage.classList.toggle("is-actual", !this.imageFit);
    }
  }

  toggleMarkdown() {
    this.markdownView = this.markdownView === "rendered" ? "source" : "rendered";
    const button = this.root.querySelector('[data-preview-action="toggle-markdown"]');
    if (button) button.textContent = this.markdownView === "rendered" ? "查看源文本" : "查看渲染效果";
    this.renderContent();
  }

  reportError(error) {
    const message = api.errorMessage(error);
    this.onError?.(message);
  }

  handleKeyDown(event) {
    if (!this.isOpen()) return;
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      this.close();
      return;
    }
    if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
    if (event.metaKey || event.ctrlKey || event.altKey) return;
    if (!isImageEntry(this.entry) || this.imageSiblings().length < 2) return;
    event.preventDefault();
    this.navigateImage(event.key === "ArrowLeft" ? -1 : 1);
  }

  handleClick(event) {
    if (!this.isOpen()) return;
    if (event.target.classList.contains("preview-backdrop")) {
      this.close();
      return;
    }

    const link = event.target.closest("a[data-external-href]");
    if (link) {
      event.preventDefault();
      api.openExternalURL(link.dataset.externalHref).catch((error) => this.reportError(error));
      return;
    }

    const action = event.target.closest("[data-preview-action]")?.dataset.previewAction;
    if (!action) return;
    if (action === "close") {
      this.close();
      return;
    }
    if (action === "download") {
      this.onDownload?.(this.entry);
      return;
    }
    if (action === "prev-image") {
      this.navigateImage(-1);
      return;
    }
    if (action === "next-image") {
      this.navigateImage(1);
      return;
    }
    if (action === "toggle-fit") {
      this.toggleFit();
      return;
    }
    if (action === "toggle-markdown") {
      this.toggleMarkdown();
    }
  }
}
