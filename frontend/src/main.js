import "./styles/theme.css";
import "./styles/app.css";
import brandIcon from "../../assets/icon/icon.svg";
import * as api from "./api.js";
import { renderDevices } from "./views/devices.js";
import { renderBrowser } from "./views/browser.js";
import { renderMyShare } from "./views/myshare.js";
import { renderSettings } from "./views/settings.js";
import { Dialogs } from "./components/dialog.js";
import { PreviewDialog } from "./components/preview.js";
import { renderTransfers, updateTransfersPanel } from "./components/transfers.js";
import { getLanguage, getLanguageOptions, initializeLanguage, setLanguage, translateDOM } from "./i18n.js";

initializeLanguage();
const app = document.querySelector("#app");
const dialogs = new Dialogs();
// 弹窗根节点在 #app 之外，设备列表刷新时不会销毁正在输入的对话框。
dialogs.attach(document.querySelector("#modal-root"));
const preview = new PreviewDialog(document.querySelector("#preview-root"));

// Wails 的原生拖放入口默认要求落点带有 data-file-drop-target，并且会再经过一次
// JS → Go → JS 的往返。这里直接接管运行时入口，拿到真实文件路径后立即处理，
// 同时保留 Go 事件转发作为兜底，避免因落点或事件名差异导致拖放完全失效。
let filesDroppedHandler = null;
function installFileDropBridge() {
  const runtime = window._wails;
  if (!runtime || typeof runtime.handlePlatformFileDrop !== "function" || runtime.__innershareDropPatched) {
    return;
  }
  runtime.handlePlatformFileDrop = (filenames) => {
    document.querySelectorAll(".file-drop-target-active").forEach((element) => element.classList.remove("file-drop-target-active"));
    if (Array.isArray(filenames) && filenames.length && filesDroppedHandler) {
      filesDroppedHandler(filenames);
    }
  };
  runtime.__innershareDropPatched = true;
}
installFileDropBridge();
window.addEventListener("DOMContentLoaded", installFileDropBridge);
window.setTimeout(installFileDropBridge, 0);

const state = {
  page: "devices",
  shareEnabled: false,
  config: null,
  settings: null,
  peers: [],
  localAddress: "",
  activePeer: null,
  currentPath: "/",
  entries: [],
  selection: [],
  sortBy: "name",
  sortDirection: 1,
  transferExpanded: true,
  transferVisible: false,
  transfers: [],
  connectingPeerId: null,
  refreshing: false,
};
filesDroppedHandler = handleDroppedFiles;

const icons = {
  brand: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 7.5A2.5 2.5 0 0 1 5.5 5h4l2 2H18.5A2.5 2.5 0 0 1 21 9.5v7a2.5 2.5 0 0 1-2.5 2.5h-13A2.5 2.5 0 0 1 3 16.5z"/><path d="M3.5 10h17"/></svg>',
  folder: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 7.5A2.5 2.5 0 0 1 5.5 5h4l2 2H18.5A2.5 2.5 0 0 1 21 9.5v7a2.5 2.5 0 0 1-2.5 2.5h-13A2.5 2.5 0 0 1 3 16.5z"/></svg>',
};

function render({ preserveScroll = false } = {}) {
  closeContextMenu();
  const pageScrollTop = preserveScroll ? app.querySelector(".page-scroll")?.scrollTop ?? 0 : 0;
  const fileScrollTop = preserveScroll ? app.querySelector(".file-list-wrap")?.scrollTop ?? 0 : 0;
  const entries = state.entries;
  app.innerHTML = `
    <div class="app-shell${state.page === "myshare" ? " is-myshare" : ""}" data-file-drop-target="app">
      <aside class="sidebar">
        <div class="brand"><img src="${brandIcon}" alt=""><span>InnerShare</span></div>
        ${renderDevices({ peers: state.peers, shareEnabled: state.shareEnabled, localAddress: state.localAddress, activePeer: state.activePeer, page: state.page })}
      </aside>
      <main class="main-area">
        <div class="main-content">
          ${state.page === "myshare" ? renderMyShare({ shareEnabled: state.shareEnabled, config: state.config }) :
            state.page === "settings" ? renderSettings({ settings: state.settings, language: getLanguage(), languages: getLanguageOptions() }) :
            state.page === "browser" ? renderBrowser({
              peer: state.activePeer, path: state.currentPath, entries,
              selection: state.selection, sortBy: state.sortBy, sortDirection: state.sortDirection,
              refreshing: state.refreshing,
            }) : renderWelcome()}
        </div>
        ${renderTransfers({ tasks: state.transfers, expanded: state.transferExpanded, visible: state.transferVisible })}
      </main>
      <div id="toast-stack" class="toast-stack" aria-live="polite"></div>
    </div>`;
  translateDOM(app);
  if (preserveScroll) {
    const pageScroll = app.querySelector(".page-scroll");
    const fileList = app.querySelector(".file-list-wrap");
    if (pageScroll) pageScroll.scrollTop = pageScrollTop;
    if (fileList) fileList.scrollTop = fileScrollTop;
  }
}

// 只替换传输面板，避免在“我的共享/设置”页刷新时丢失表单内容。
function renderTransfersPanel() {
  const existing = app.querySelector(".transfer-panel, .transfer-reopen");
  // 任务集合不变时原地更新，保证取消/重试按钮不会在点击过程中被重新创建。
  if (
    existing?.classList.contains("transfer-panel")
    && state.transferVisible
    && existing.classList.contains("is-expanded") === state.transferExpanded
    && updateTransfersPanel(existing, state.transfers)
  ) {
    return;
  }
  const list = existing?.querySelector(".transfer-list");
  const scrollTop = list?.scrollTop || 0;
  const scrollLeft = list?.scrollLeft || 0;
  const markup = renderTransfers({ tasks: state.transfers, expanded: state.transferExpanded, visible: state.transferVisible });
  if (existing) {
    if (markup) {
      existing.outerHTML = markup;
      const next = app.querySelector(".transfer-list");
      if (next) {
        next.scrollTop = scrollTop;
        next.scrollLeft = scrollLeft;
      }
    } else {
      existing.remove();
    }
    return;
  }
  if (markup) app.querySelector(".main-area")?.insertAdjacentHTML("beforeend", markup);
}

// 只刷新左侧设备列表，避免打断“我的共享/设置”页面里正在编辑的表单。
function renderSidebar() {
  const nav = app.querySelector(".device-nav");
  if (!nav) {
    render({ preserveScroll: true });
    return;
  }
  nav.outerHTML = renderDevices({
    peers: state.peers,
    shareEnabled: state.shareEnabled,
    localAddress: state.localAddress,
    activePeer: state.activePeer,
    page: state.page,
  });
}

function renderWelcome() {
  const online = state.peers.filter((peer) => peer.online);
  return `<section class="welcome-page">
    <div class="welcome-icon">${icons.folder}</div>
    <h1>欢迎使用 InnerShare</h1>
    <p>从左侧选择一台附近的设备，开始浏览共享文件。</p>
    ${online.length
      ? `<button class="button button-primary" data-action="connect-first">连接 <span class="peer-name">${escapeHtml(online[0].name)}</span></button>`
      : `<p class="welcome-hint">正在搜索局域网内的设备。若找不到对方，请确认两台电脑在同一网络，或使用左侧“手动添加设备”。</p>`}
    <div class="welcome-tip"><span class="status-dot is-online"></span> ${state.peers.length ? `已发现 ${state.peers.length} 台设备` : "正在搜索局域网内的设备…"}</div>
  </section>`;
}

function toast(message, type = "success", action = null) {
  const stack = document.querySelector("#toast-stack");
  if (!stack) return;
  const item = document.createElement("div");
  item.className = `toast toast-${type}`;
  const text = document.createElement("span");
  text.textContent = message;
  item.append(text);
  if (action?.label) {
    const button = document.createElement("button");
    button.className = "button button-compact toast-action";
    button.textContent = action.label;
    button.addEventListener("click", async () => {
      item.remove();
      try {
        await action.onClick?.();
      } catch (error) {
        toast(api.errorMessage(error), "error");
      }
    });
    item.append(button);
  }
  stack.append(item);
  window.setTimeout(() => item.remove(), action ? 8000 : 3600);
}

function revealLabel() {
  return /Mac/i.test(navigator.platform) ? "在访达中显示" : "在资源管理器中显示";
}

function escapeHtml(text) {
  return String(text ?? "").replace(/[&<>"']/g, (char) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[char]);
}

function applyConfig(config) {
  if (!config) return;
  state.config = config;
  state.shareEnabled = Boolean(config.shareEnabled);
}

function ignoreDSStoreEnabled() {
  return state.settings?.ignoreDSStore !== false;
}

function filterVisibleEntries(entries) {
  const ignore = ignoreDSStoreEnabled();
  return (entries || []).filter((entry) => !api.isIgnoredName(entry?.name, ignore));
}

function showMessage(title, message) {
  dialogs.show({
    title,
    body: `<p class="dialog-message">${escapeHtml(message)}</p>`,
    footer: '<button class="button button-primary" data-dialog-action="close">知道了</button>',
  });
}

function shareSettingsPayload(form) {
  const data = new FormData(form);
  return {
    deviceName: String(data.get("deviceName") || "").trim(),
    sharePath: String(data.get("sharePath") || "").trim(),
    shareEnabled: state.shareEnabled,
    username: String(data.get("username") || "").trim(),
    password: String(data.get("password") || ""),
    peerPort: Number(data.get("peerPort")),
    http: { enabled: Boolean(form.elements.httpEnabled?.checked), port: Number(form.elements.httpPort?.value || 0) },
    webdav: { enabled: Boolean(form.elements.webdavEnabled?.checked), port: Number(form.elements.webdavPort?.value || 0) },
    sftp: { enabled: Boolean(form.elements.sftpEnabled?.checked), port: Number(form.elements.sftpPort?.value || 0) },
  };
}

function settingsPayload(form) {
  const data = new FormData(form);
  return {
    autoStart: Boolean(form.elements.autoStart?.checked),
    keepAwake: Boolean(form.elements.keepAwake?.checked),
    floatingEnabled: Boolean(form.elements.floatingEnabled?.checked),
    floatingPosition: String(form.elements.floatingPosition?.value || "top-center"),
    ignoreDSStore: Boolean(form.elements.ignoreDSStore?.checked),
    downloadDir: String(data.get("downloadDir") || "").trim(),
  };
}

// ---- 设备连接与浏览 ----

function findPeer(peerId) {
  return state.peers.find((peer) => peer.id === peerId);
}

function markPeerOffline(peerId) {
  const peer = findPeer(peerId);
  if (!peer || !peer.online) return;
  peer.online = false;
  if (state.activePeer?.id === peerId) state.activePeer = peer;
}

function promptCredentials(peer, error = "") {
  return dialogs.connect(peer.name, { username: peer.username || "innershare", error });
}

async function connectToPeer(peer, targetPath = "/") {
  if (!peer) return false;
  if (!peer.online) {
    toast("设备已离线", "error");
    return false;
  }

  let credentials = { username: peer.username || "innershare", password: "", remember: true };
  if (!peer.hasSavedPassword) {
    const input = await promptCredentials(peer);
    if (!input) return false;
    credentials = input;
  }
  return performConnect(peer, credentials, targetPath, true);
}

async function performConnect(peer, credentials, targetPath, allowRetry) {
  state.connectingPeerId = peer.id;
  let result;
  try {
    result = await api.connectPeer({
      peerId: peer.id,
      username: credentials.username || "innershare",
      password: credentials.password || "",
      remember: Boolean(credentials.remember),
    });
  } catch (error) {
    toast(api.errorMessage(error), "error");
    return false;
  } finally {
    state.connectingPeerId = null;
  }

  if (result?.certificateChanged) {
    const trust = await dialogs.certificateChanged();
    if (!trust) return false;
    try {
      await api.trustPeerCertificate(peer.id, result.fingerprint);
    } catch (error) {
      toast(api.errorMessage(error), "error");
      return false;
    }
    toast("已更新信任的设备证书");
    return performConnect(peer, credentials, targetPath, allowRetry);
  }

  if (!result?.ok) {
    const message = result?.message || "无法连接到该设备";
    if (result?.needsPassword && allowRetry) {
      const input = await promptCredentials(peer, message);
      if (!input) return false;
      return performConnect(peer, input, targetPath, allowRetry);
    }
    if (result?.code === "OFFLINE" || result?.code === "NOT_FOUND") {
      markPeerOffline(peer.id);
      render({ preserveScroll: true });
    }
    if (result?.code === "LOCKED") {
      showMessage("暂时无法连接", message);
      return false;
    }
    toast(message, "error");
    return false;
  }

  const connected = result.device || peer;
  const existing = findPeer(peer.id);
  if (existing) Object.assign(existing, connected);
  state.activePeer = existing || connected;
  state.page = "browser";
  state.selection = [];
  state.currentPath = result.path || "/";
  state.entries = filterVisibleEntries(result.entries);
  sortEntries();
  render();

  if (targetPath && targetPath !== state.currentPath) {
    await loadDir(targetPath, { renderAfter: true });
  }
  return true;
}

async function loadDir(path, { renderAfter = true, preserveSelection = false } = {}) {
  const peer = state.activePeer;
  if (!peer) return false;

  let result;
  try {
    result = await api.listPeerDir(peer.id, path);
  } catch (error) {
    toast(api.errorMessage(error), "error");
    return false;
  }

  if (result?.certificateChanged) {
    if (state.connectingPeerId) return false;
    const trust = await dialogs.certificateChanged();
    if (!trust) return false;
    try {
      await api.trustPeerCertificate(peer.id, result.fingerprint);
    } catch (error) {
      toast(api.errorMessage(error), "error");
      return false;
    }
    return loadDir(path, { renderAfter });
  }

  if (!result?.ok) {
    if (result?.needsPassword) {
      return connectToPeer(peer, path);
    }
    if (result?.code === "LOCKED") {
      showMessage("暂时无法访问", result.message || "尝试次数过多，请稍后再试");
      return false;
    }
    if (result?.code === "SHARE_DISABLED" || result?.code === "OFFLINE" || result?.code === "NOT_FOUND") {
      if (result.code === "OFFLINE" || result.code === "NOT_FOUND") {
        markPeerOffline(peer.id);
        if (state.page === "browser") render({ preserveScroll: true });
      }
      toast(result.message || "设备已离线", "error");
      return false;
    }
    toast(result?.message || "无法读取该文件夹", "error");
    return false;
  }

  if (result.device) Object.assign(peer, result.device);
  state.activePeer = peer;
  state.currentPath = result.path || path;
  state.entries = filterVisibleEntries(result.entries);
  if (preserveSelection) {
    const existingIds = new Set(state.entries.map((entry) => entry.id));
    state.selection = state.selection.filter((id) => existingIds.has(id));
  } else {
    state.selection = [];
  }
  sortEntries();
  if (renderAfter) render();
  return true;
}

async function refreshCurrentDir() {
  const peer = state.activePeer;
  if (!peer) return false;
  if (!peer.online) {
    toast("设备已离线", "error");
    return false;
  }
  if (state.refreshing) return false;
  state.refreshing = true;
  render({ preserveScroll: true });
  let ok = false;
  try {
    ok = await loadDir(state.currentPath, { renderAfter: false, preserveSelection: true });
  } finally {
    state.refreshing = false;
    if (state.page === "browser") render({ preserveScroll: true });
  }
  if (ok) toast("已刷新");
  return ok;
}

function currentEntry(id) {
  return state.entries.find((entry) => entry.id === id);
}

function syncSelectionUI() {
  app.querySelectorAll("[data-entry-id]").forEach((row) => {
    row.classList.toggle("is-selected", state.selection.includes(row.dataset.entryId));
  });
  const hasSelection = state.selection.length > 0;
  const singleSelection = state.selection.length === 1;
  const offline = state.activePeer?.online === false;
  const download = app.querySelector('[data-action="toolbar-download"]');
  const rename = app.querySelector('[data-action="toolbar-rename"]');
  const remove = app.querySelector('[data-action="toolbar-delete"]');
  if (download) download.disabled = !hasSelection || offline;
  if (rename) rename.disabled = !singleSelection || offline;
  if (remove) remove.disabled = !hasSelection || offline;
  const status = app.querySelector(".browser-status span:last-child");
  if (status) status.textContent = state.selection.length ? `已选择 ${state.selection.length} 项` : "按住 ⌘ / Ctrl 可多选";
}

function selectEntry(id, event) {
  if (event.ctrlKey || event.metaKey) {
    state.selection = state.selection.includes(id) ? state.selection.filter((value) => value !== id) : [...state.selection, id];
  } else if (event.shiftKey && state.selection.length) {
    const start = state.entries.findIndex((item) => item.id === state.selection.at(-1));
    const end = state.entries.findIndex((item) => item.id === id);
    state.selection = state.entries.slice(Math.min(start, end), Math.max(start, end) + 1).map((item) => item.id);
  } else {
    state.selection = [id];
  }
  syncSelectionUI();
}

function sortEntries() {
  state.entries = [...state.entries].sort((a, b) => {
    if (a.isDir !== b.isDir) return a.isDir ? -1 : 1;
    const key = state.sortBy;
    let compared;
    if (key === "size") {
      compared = Number(a.sizeBytes || 0) - Number(b.sizeBytes || 0);
    } else if (key === "modified") {
      compared = Number(a.modifiedValue || 0) - Number(b.modifiedValue || 0);
    } else {
      compared = String(a.name || "").localeCompare(String(b.name || ""), "zh-CN", { numeric: true });
    }
    return compared * state.sortDirection;
  });
}

let browserMoreMenuCleanup = null;

function closeBrowserMoreMenu({ restoreFocus = false } = {}) {
  if (!browserMoreMenuCleanup) return;
  const cleanup = browserMoreMenuCleanup;
  browserMoreMenuCleanup = null;
  cleanup(restoreFocus);
}

function closeContextMenu() {
  closeBrowserMoreMenu();
  app.querySelectorAll(".context-menu").forEach((menu) => menu.remove());
}

function showBrowserMoreMenu(trigger) {
  const alreadyOpen = browserMoreMenuCleanup?.trigger === trigger;
  closeContextMenu();
  if (alreadyOpen || !trigger) return;

  const offline = state.activePeer?.online === false;
  const singleSelection = state.selection.length === 1;
  const menu = document.createElement("div");
  menu.className = "popover context-menu browser-more-menu";
  menu.setAttribute("role", "menu");
  menu.setAttribute("aria-label", "更多操作");
  menu.tabIndex = -1;
  menu.innerHTML = `
    <button type="button" role="menuitem" data-action="toolbar-mkdir" ${offline ? "disabled" : ""}>新建文件夹</button>
    <button type="button" role="menuitem" data-action="toolbar-rename" ${singleSelection && !offline ? "" : "disabled"}>重命名</button>
    <div class="context-divider" role="separator"></div>
    <button type="button" role="menuitem" data-action="show-transfers" ${offline ? "disabled" : ""}>传输记录</button>`;
  app.append(menu);
  trigger.setAttribute("aria-expanded", "true");

  const rect = trigger.getBoundingClientRect();
  const width = menu.offsetWidth;
  const height = menu.offsetHeight;
  const left = Math.min(Math.max(rect.right - width, 8), window.innerWidth - width - 8);
  const top = Math.min(Math.max(rect.bottom + 6, 8), window.innerHeight - height - 8);
  menu.style.left = `${left}px`;
  menu.style.top = `${top}px`;

  const enabledItems = () => Array.from(menu.querySelectorAll('button[role="menuitem"]:not(:disabled)'));
  const onPointerDown = (event) => {
    if (!menu.contains(event.target) && !trigger.contains(event.target)) closeBrowserMoreMenu();
  };
  const onKeyDown = (event) => {
    const items = enabledItems();
    const currentIndex = items.indexOf(document.activeElement);
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      closeBrowserMoreMenu({ restoreFocus: true });
      return;
    }
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      event.stopPropagation();
      if (!items.length) return;
      const delta = event.key === "ArrowDown" ? 1 : -1;
      const nextIndex = currentIndex < 0
        ? (delta > 0 ? 0 : items.length - 1)
        : (currentIndex + delta + items.length) % items.length;
      items[nextIndex].focus();
      return;
    }
    if (event.key === "Home" || event.key === "End") {
      event.preventDefault();
      event.stopPropagation();
      if (!items.length) return;
      items[event.key === "Home" ? 0 : items.length - 1].focus();
      return;
    }
    if (event.key === "Tab") {
      closeBrowserMoreMenu();
      return;
    }
    if (event.key === " " && event.target.closest('button[role="menuitem"]')) {
      event.preventDefault();
      event.stopPropagation();
      if (!event.target.disabled) event.target.click();
    }
  };

  document.addEventListener("pointerdown", onPointerDown);
  menu.addEventListener("keydown", onKeyDown);
  browserMoreMenuCleanup = Object.assign((restoreFocus = false) => {
    document.removeEventListener("pointerdown", onPointerDown);
    menu.remove();
    trigger.setAttribute("aria-expanded", "false");
    if (restoreFocus) trigger.focus();
  }, { trigger });
  (enabledItems()[0] || menu).focus();
}

function showPeerMenu(peer, x, y) {
  closeContextMenu();
  if (!peer) return;
  const menu = document.createElement("div");
  menu.className = "popover context-menu";
  menu.setAttribute("role", "menu");
  menu.setAttribute("aria-label", "更多操作");
  menu.innerHTML = `
    <button role="menuitem" data-action="peer-connect" data-id="${escapeHtml(peer.id)}">连接设备</button>
    <button role="menuitem" data-action="peer-disconnect" data-id="${escapeHtml(peer.id)}">断开连接</button>
    ${peer.manual ? '<div class="context-divider" role="separator"></div><button role="menuitem" class="danger-text" data-action="peer-remove" data-id="' + escapeHtml(peer.id) + '">移除设备</button>' : ""}`;
  app.append(menu);
  const left = Math.min(Math.max(x, 8), window.innerWidth - 190);
  const top = Math.min(Math.max(y, 8), window.innerHeight - (peer.manual ? 150 : 96));
  menu.style.left = `${left}px`;
  menu.style.top = `${top}px`;
  const close = (event) => {
    if (!menu.contains(event.target)) {
      menu.remove();
      document.removeEventListener("pointerdown", close);
    }
  };
  document.addEventListener("pointerdown", close);
  menu.addEventListener("click", () => {
    menu.remove();
    document.removeEventListener("pointerdown", close);
  });
}

async function disconnectPeer(peer) {
  if (!peer) return;
  try {
    await api.disconnectPeer(peer.id);
    render({ preserveScroll: true });
    toast("已断开连接");
  } catch (error) {
    toast(api.errorMessage(error), "error");
  }
}

async function removeManualPeer(peer) {
  if (!peer) return;
  if (!(await dialogs.confirm(`将从列表中移除“${peer.name}”。之后仍可重新手动添加。`, { title: "移除手动设备", confirmText: "移除", danger: true }))) return;
  try {
    await api.removeManualPeer(peer.id);
    state.peers = state.peers.filter((item) => item.id !== peer.id);
    if (state.activePeer?.id === peer.id) {
      state.activePeer = null;
      state.entries = [];
      if (state.page === "browser") state.page = "devices";
    }
    render();
    toast("已移除手动添加的设备");
  } catch (error) {
    toast(api.errorMessage(error), "error");
  }
}

// ---- 上传、下载与远程文件操作 ----

function joinRemote(dir, name) {
  const base = !dir || dir === "/" ? "" : String(dir).replace(/\/+$/, "");
  return `${base}/${String(name).replace(/^\/+/, "")}` || "/";
}

function validateName(name) {
  if (!name) return "名称不能为空";
  if (name === "." || name === "..") return "名称不能是 . 或 ..";
  if (new TextEncoder().encode(name).length > 255) return "名称不能超过 255 个字节";
  if (/[\u0000-\u001f\u007f]/.test(name)) return "名称不能包含控制字符";
  if (/[\/\\:*?"<>|]/.test(name)) return '名称不能包含 / \\ : * ? " < > |';
  if (/[ .]$/.test(name)) return "名称不能以空格或句点结尾";
  const stem = name.split(".")[0].trim().toUpperCase();
  if (["CON", "PRN", "AUX", "NUL"].includes(stem) || /^(COM|LPT)[1-9]$/.test(stem)) return "该名称是 Windows 保留名称";
  return "";
}

async function handleOperationFailure(result, peer) {
  if (result?.certificateChanged) {
    const trust = await dialogs.certificateChanged();
    if (trust) {
      try {
        await api.trustPeerCertificate(peer.id, result.fingerprint);
        toast("已更新信任的设备证书，请重新操作");
      } catch (error) {
        toast(api.errorMessage(error), "error");
      }
    }
    return;
  }
  if (result?.needsPassword) {
    await connectToPeer(peer, state.currentPath);
    return;
  }
  toast(result?.message || "操作失败", "error");
}

async function chooseConflict(name, applyAll) {
  if (applyAll) return { mode: applyAll, applyToAll: false };
  const decision = await dialogs.conflict(name);
  if (!decision) return null;
  return decision;
}

function handleDroppedFiles(filenames) {
  if (!Array.isArray(filenames) || !filenames.length) return;
  if (state.page !== "browser" || !state.activePeer) {
    toast("请先打开一台设备的文件夹，再拖入文件", "info");
    return;
  }
  uploadLocalPaths(filenames);
}

async function uploadLocalPaths(localPaths, options = {}) {
  const peer = options.peer || state.activePeer;
  const floatingDrop = Boolean(options.floatingDrop);
  if (!peer || (!floatingDrop && state.page !== "browser")) {
    toast("请先打开一台设备的文件夹", "info");
    return;
  }
  if (!peer.online) {
    toast("设备已离线", "error");
    if (floatingDrop) {
      await api.showMainWindow();
      await api.notifyFloatingUploadFailed("设备已离线");
    }
    return;
  }
  const ignore = ignoreDSStoreEnabled();
  const paths = (localPaths || []).filter(Boolean).filter((value) => {
    const name = String(value).split(/[\\/]/).pop();
    return !api.isIgnoredName(name, ignore);
  });
  if (!paths.length) {
    toast("没有需要上传的文件", "info");
    if (floatingDrop) {
      await api.showMainWindow();
      await api.notifyFloatingUploadFailed("没有需要上传的文件");
    }
    return;
  }
  const remoteDir = floatingDrop ? "/" : state.currentPath;

  let inspection;
  try {
    inspection = await api.inspectUpload({ peerId: peer.id, remoteDir, localPaths: paths });
  } catch (error) {
    if (floatingDrop) await api.showMainWindow();
    toast(api.errorMessage(error), "error");
    if (floatingDrop) await api.notifyFloatingUploadFailed(api.errorMessage(error));
    return;
  }
  if (!inspection?.ok) {
    if (floatingDrop) await api.showMainWindow();
    await handleOperationFailure(inspection, peer);
    if (floatingDrop) await api.notifyFloatingUploadFailed(inspection?.message || "上传失败");
    return;
  }
  if (inspection.invalid?.length) {
    const first = inspection.invalid[0];
    const suffix = inspection.invalid.length > 1 ? `（共 ${inspection.invalid.length} 项）` : "";
    if (floatingDrop) await api.showMainWindow();
    toast(`“${first.name}”无法上传：${first.message}${suffix}`, "error");
    if (!inspection.items?.length) {
      if (floatingDrop) {
        await api.showMainWindow();
        await api.notifyFloatingUploadFailed(first.message || "没有可上传的文件");
      }
      return;
    }
  }

  const dirs = [];
  const files = [];
  let applyAll = "";
  for (const item of inspection.items || []) {
    let remoteName = item.name;
    let folderDecision = "";
    if (item.exists) {
      if (floatingDrop) await api.showMainWindow();
      const decision = await chooseConflict(item.name, applyAll);
      if (!decision) return;
      if (decision.applyToAll) applyAll = decision.mode;
      if (decision.mode === "skip") continue;
      if (decision.mode === "rename") remoteName = item.suggestedName || item.name;
      else folderDecision = "overwrite";
    }
    const remoteRoot = joinRemote(remoteDir, remoteName);
    const originalRoot = item.remotePath;
    const remap = (value) => {
      if (value === originalRoot) return remoteRoot;
      const relative = value.slice(originalRoot.length).replace(/^\/+/, "");
      return joinRemote(remoteRoot, relative);
    };

    if (item.isDir) {
      dirs.push(remoteRoot);
      for (const dir of item.dirs || []) dirs.push(remap(dir));
      for (const file of item.files || []) {
        let conflict = "fail";
        if (file.exists && folderDecision === "overwrite") {
          const display = file.relativePath || file.remotePath.split("/").pop();
          const decision = await chooseConflict(display, applyAll);
          if (!decision) return;
          if (decision.applyToAll) applyAll = decision.mode;
          if (decision.mode === "skip") continue;
          conflict = decision.mode;
        }
        files.push({ localPath: file.localPath, remotePath: remap(file.remotePath), conflict });
      }
    } else {
      files.push({ localPath: item.localPath, remotePath: remoteRoot, conflict: folderDecision || "fail" });
    }
  }

  if (!files.length && !dirs.length) {
    toast("没有需要上传的文件", "info");
    if (floatingDrop) {
      await api.showMainWindow();
      await api.notifyFloatingUploadFailed("没有需要上传的文件");
    }
    return;
  }
  let result;
  try {
    result = await api.startUpload({ peerId: peer.id, remoteDir, dirs: [...new Set(dirs)], files });
  } catch (error) {
    if (floatingDrop) await api.showMainWindow();
    toast(api.errorMessage(error), "error");
    if (floatingDrop) await api.notifyFloatingUploadFailed(api.errorMessage(error));
    return;
  }
  if (!result?.ok) {
    if (floatingDrop) await api.showMainWindow();
    await handleOperationFailure(result, peer);
    if (floatingDrop) await api.notifyFloatingUploadFailed(result?.message || "上传失败");
    return;
  }
  if (floatingDrop) await api.notifyFloatingUploadQueued();
  state.transferVisible = true;
  state.transferExpanded = true;
  render({ preserveScroll: true });
  if (files.length) toast(`已开始上传 ${files.length} 个文件`);
  else toast("已创建空文件夹");
}

async function downloadSelection() {
  const peer = state.activePeer;
  if (!peer) return;
  if (!peer.online) {
    toast("设备已离线", "error");
    return;
  }
  const items = state.selection
    .map((id) => currentEntry(id))
    .filter(Boolean)
    .map((entry) => ({
      path: joinRemote(state.currentPath, entry.name),
      name: entry.name,
      isDir: entry.isDir,
      size: Number(entry.sizeBytes || 0),
    }));
  if (!items.length) return;

  let result;
  try {
    result = await api.startDownload({ peerId: peer.id, items });
  } catch (error) {
    toast(api.errorMessage(error), "error");
    return;
  }
  if (!result?.ok) {
    await handleOperationFailure(result, peer);
    return;
  }
  if (!result.batchId) {
    toast("已下载空文件夹");
    return;
  }
  state.transferVisible = true;
  state.transferExpanded = true;
  render({ preserveScroll: true });
  toast(`已开始下载 ${items.length} 项`);
}

async function downloadPreviewEntry(entry) {
  const peer = state.activePeer;
  if (!peer || !entry) return;
  if (!peer.online) {
    toast("设备已离线", "error");
    return;
  }
  let result;
  try {
    result = await api.startDownload({
      peerId: peer.id,
      items: [{
        path: joinRemote(state.currentPath, entry.name),
        name: entry.name,
        isDir: false,
        size: Number(entry.sizeBytes || 0),
      }],
    });
  } catch (error) {
    toast(api.errorMessage(error), "error");
    return;
  }
  if (!result?.ok) {
    await handleOperationFailure(result, peer);
    return;
  }
  state.transferVisible = true;
  state.transferExpanded = true;
  render({ preserveScroll: true });
  toast(`已开始下载“${entry.name}”`);
}

async function openPreviewEntry(entry) {
  const peer = state.activePeer;
  if (!peer || state.page !== "browser" || !entry || entry.isDir) return;
  if (!peer.online) {
    toast("设备已离线", "error");
    return;
  }
  await preview.open({
    entry,
    siblings: state.entries,
    peerId: peer.id,
    directory: state.currentPath,
    onDownload: (item) => downloadPreviewEntry(item),
    onIssue: (result) => handleOperationFailure(result, peer),
    onError: (message) => toast(message, "error"),
  });
}

async function createFolder() {
  const peer = state.activePeer;
  if (!peer?.online) {
    toast("设备已离线", "error");
    return;
  }
  const name = await dialogs.input("新建文件夹", "输入新文件夹的名称", "新建文件夹", "文件夹名称");
  if (!name) return;
  const nameError = validateName(name);
  if (nameError) {
    toast(nameError, "error");
    return;
  }
  let result;
  try {
    result = await api.createFolder({ peerId: peer.id, parent: state.currentPath, name });
  } catch (error) {
    toast(api.errorMessage(error), "error");
    return;
  }
  if (!result?.ok) {
    await handleOperationFailure(result, peer);
    return;
  }
  toast(`已新建文件夹“${name}”`);
  await loadDir(state.currentPath);
}

async function renameSelection() {
  const peer = state.activePeer;
  if (!peer?.online) {
    toast("设备已离线", "error");
    return;
  }
  const entry = currentEntry(state.selection[0]);
  if (!entry) return;
  const name = await dialogs.input("重命名", `为“${entry.name}”输入新名称`, entry.name, "新名称");
  if (!name || name === entry.name) return;
  const nameError = validateName(name);
  if (nameError) {
    toast(nameError, "error");
    return;
  }
  let result;
  try {
    result = await api.renamePeerItem({ peerId: peer.id, path: joinRemote(state.currentPath, entry.name), newName: name });
  } catch (error) {
    toast(api.errorMessage(error), "error");
    return;
  }
  if (!result?.ok) {
    await handleOperationFailure(result, peer);
    return;
  }
  state.selection = [];
  toast(`已重命名为“${name}”`);
  await loadDir(state.currentPath);
}

async function deleteSelection() {
  const peer = state.activePeer;
  if (!peer?.online) {
    toast("设备已离线", "error");
    return;
  }
  const entries = state.selection.map((id) => currentEntry(id)).filter(Boolean);
  if (!entries.length) return;
  const confirmed = await dialogs.delete(entries.map((entry) => entry.name));
  if (!confirmed) return;

  let result;
  try {
    result = await api.deletePeerItems({
      peerId: peer.id,
      paths: entries.map((entry) => joinRemote(state.currentPath, entry.name)),
    });
  } catch (error) {
    toast(api.errorMessage(error), "error");
    return;
  }
  if (!result?.ok) {
    await handleOperationFailure(result, peer);
    return;
  }
  state.selection = [];
  toast(`已删除 ${entries.length} 项`);
  await loadDir(state.currentPath);
}

function showEntryMenu(entry, x, y) {
  closeContextMenu();
  if (!entry) return;
  if (!state.selection.includes(entry.id)) {
    state.selection = [entry.id];
    syncSelectionUI();
  }
  const menu = document.createElement("div");
  menu.className = "popover context-menu";
  menu.setAttribute("role", "menu");
  menu.setAttribute("aria-label", "更多操作");
  menu.innerHTML = `
    <button role="menuitem" data-action="context-preview" ${entry.isDir ? "disabled" : ""}>预览</button>
    <button role="menuitem" data-action="context-download">下载</button>
    <button role="menuitem" data-action="context-rename" ${state.selection.length === 1 ? "" : "disabled"}>重命名</button>
    <div class="context-divider" role="separator"></div>
    <button role="menuitem" class="danger-text" data-action="context-delete">删除</button>
    <div class="context-divider" role="separator"></div>
    <button role="menuitem" data-action="context-refresh">刷新</button>`;
  app.append(menu);
  const left = Math.min(Math.max(x, 8), window.innerWidth - 190);
  const top = Math.min(Math.max(y, 8), window.innerHeight - 190);
  menu.style.left = `${left}px`;
  menu.style.top = `${top}px`;
  const close = (event) => {
    if (!menu.contains(event.target)) {
      menu.remove();
      document.removeEventListener("pointerdown", close);
    }
  };
  document.addEventListener("pointerdown", close);
  menu.addEventListener("click", () => {
    menu.remove();
    document.removeEventListener("pointerdown", close);
  });
}

// ---- 事件 ----

app.addEventListener("click", async (event) => {
  const clickedRow = event.target.closest("[data-entry-id]");
  const target = event.target.closest("[data-action]");
  if (!target) {
    if (clickedRow) selectEntry(clickedRow.dataset.entryId, event);
    return;
  }
  const { action, id, sort } = target.dataset;
  if (action === "browser-more") { showBrowserMoreMenu(target); return; }
  if (target.closest(".context-menu")) closeContextMenu();
  if (action === "nav-myshare") { state.page = "myshare"; render(); return; }
  if (action === "nav-settings") { state.page = "settings"; render(); return; }
  if (action === "nav-home") { state.page = "devices"; state.activePeer = null; render(); return; }
  if (action === "peer") { await connectToPeer(findPeer(id)); return; }
  if (action === "peer-menu") {
    const peer = findPeer(id);
    const rect = target.getBoundingClientRect();
    showPeerMenu(peer, rect.left - 150, rect.bottom + 6);
    return;
  }
  if (action === "peer-connect") { await connectToPeer(findPeer(id)); return; }
  if (action === "peer-disconnect") { await disconnectPeer(findPeer(id)); return; }
  if (action === "peer-remove") { await removeManualPeer(findPeer(id)); return; }
  if (action === "connect-first") { await connectToPeer(state.peers.find((peer) => peer.online)); return; }
  if (action === "toggle-share") {
    const next = !state.shareEnabled;
    try {
      applyConfig(await api.setShareEnabled(next));
      render();
      toast(next ? "共享已开启" : "共享已关闭");
    } catch (error) {
      try { applyConfig(await api.getConfig()); } catch { /* 保留当前界面，下面提示原始错误 */ }
      render();
      toast(api.errorMessage(error), "error");
    }
    return;
  }
  if (action === "toggle-transfer") { state.transferExpanded = !state.transferExpanded; renderTransfersPanel(); return; }
  if (action === "hide-transfers") { state.transferVisible = false; renderTransfersPanel(); return; }
  if (action === "show-transfers") { state.transferVisible = true; state.transferExpanded = true; renderTransfersPanel(); return; }
  if (action === "transfer-cancel") {
    try {
      await api.cancelTransfer(id);
    } catch (error) {
      toast(api.errorMessage(error), "error");
    }
    return;
  }
  if (action === "transfer-retry") {
    try {
      await api.retryTransfer(id);
    } catch (error) {
      toast(api.errorMessage(error), "error");
    }
    return;
  }
  if (action === "transfer-clear") {
    try {
      await api.clearFinishedTransfers();
      state.transfers = await api.getTransfers();
      renderTransfersPanel();
    } catch (error) {
      toast(api.errorMessage(error), "error");
    }
    return;
  }
  if (action === "sort") {
    state.sortDirection = state.sortBy === sort ? -state.sortDirection : 1;
    state.sortBy = sort;
    sortEntries();
    render();
    return;
  }
  if (action === "entry") {
    if (!currentEntry(id)) return;
    selectEntry(id, event);
    return;
  }
  if (action === "refresh") {
    await refreshCurrentDir();
    return;
  }
  if (action === "up") {
    const parts = state.currentPath.split("/").filter(Boolean);
    parts.pop();
    await loadDir(`/${parts.join("/")}`);
    return;
  }
  if (action === "breadcrumb") {
    await loadDir(target.dataset.path || "/");
    return;
  }
  if (action === "enter-folder") {
    const entry = currentEntry(id);
    if (!entry) return;
    await loadDir(`${state.currentPath.replace(/\/$/, "")}/${entry.name}` || "/");
    return;
  }
  if (action === "row-double") {
    const entry = currentEntry(id);
    if (entry?.isDir) {
      await loadDir(`${state.currentPath.replace(/\/$/, "")}/${entry.name}` || "/");
    } else if (entry) {
      await openPreviewEntry(entry);
    }
    return;
  }
  if (action === "toolbar-upload") {
    try {
      const files = await api.chooseUploadFiles();
      if (files?.length) await uploadLocalPaths(files);
    } catch (error) {
      toast(api.errorMessage(error), "error");
    }
    return;
  }
  if (action === "toolbar-upload-folder") {
    try {
      const folder = await api.chooseUploadFolder();
      if (folder) await uploadLocalPaths([folder]);
    } catch (error) {
      toast(api.errorMessage(error), "error");
    }
    return;
  }
  if (action === "toolbar-mkdir") { await createFolder(); return; }
  if (action === "toolbar-download" || action === "context-download") { await downloadSelection(); return; }
  if (action === "context-preview") {
    const entry = currentEntry(state.selection[0]);
    if (entry) await openPreviewEntry(entry);
    return;
  }
  if (action === "toolbar-rename" || action === "context-rename") { await renameSelection(); return; }
  if (action === "toolbar-delete" || action === "context-delete") { await deleteSelection(); return; }
  if (action === "context-refresh") {
    await refreshCurrentDir();
    return;
  }
  if (action === "manual-add") {
    const address = await dialogs.input("手动添加设备", "输入设备 IP 地址，可选端口（默认 45200）", "", "192.168.1.20 或 192.168.1.20:45200");
    if (!address) return;
    try {
      const peer = await api.addManualPeer(address);
      state.peers = await api.listDevices();
      render();
      toast(`已添加设备：${peer.name}`);
    } catch (error) {
      toast(api.errorMessage(error), "error");
    }
    return;
  }
  if (action === "choose-share-folder") {
    try {
      const selected = await api.chooseShareFolder();
      if (selected) {
        const input = document.querySelector('#share-form [name="sharePath"]');
        if (input) input.value = selected;
        toast("已选择共享文件夹，保存后生效");
      }
    } catch (error) {
      toast(api.errorMessage(error), "error");
    }
    return;
  }
  if (action === "copy-address") {
    const value = target.dataset.value;
    try { await navigator.clipboard.writeText(value); toast("连接地址已复制"); }
    catch { toast(`连接地址：${value}`, "info"); }
    return;
  }
  if (action === "toggle-password") {
    const input = document.querySelector("#share-password");
    if (input) { input.type = input.type === "password" ? "text" : "password"; target.textContent = input.type === "password" ? "显示" : "隐藏"; }
    return;
  }
  if (action === "step-protocol-port") {
    const input = target.closest(".protocol-stepper")?.querySelector("input");
    if (input && !input.matches(":disabled")) {
      if (target.dataset.step === "-1") input.stepDown();
      else input.stepUp();
    }
    return;
  }
  if (action === "save-share") {
    const form = document.querySelector("#share-form");
    if (!form) return;
    const button = target;
    button.disabled = true;
    try {
      const view = await api.saveShareSettings(shareSettingsPayload(form));
      applyConfig(view);
      render();
      toast("共享设置已保存");
    } catch (error) {
      button.disabled = false;
      try { applyConfig(await api.getConfig()); } catch { /* 保留当前界面 */ }
      render();
      toast(api.errorMessage(error), "error");
    }
    return;
  }
  if (action === "save-settings") {
    const form = document.querySelector("#settings-form");
    if (!form) return;
    const button = target;
    button.disabled = true;
    try {
      state.settings = await api.saveSettings(settingsPayload(form));
      setLanguage(String(new FormData(form).get("language") || getLanguage()));
      render();
      toast(state.settings?.warning || "设置已保存");
    } catch (error) {
      button.disabled = false;
      toast(api.errorMessage(error), "error");
    }
    return;
  }
  if (action === "preview-floating") {
    try {
      await api.showFloatingPreview();
    } catch (error) {
      toast(api.errorMessage(error), "error");
    }
    return;
  }
  if (action === "change-download") {
    try {
      const selected = await api.chooseDownloadDir();
      if (selected) {
        const input = document.querySelector('#settings-form [name="downloadDir"]');
        if (input) input.value = selected;
        toast("已选择下载位置，保存后生效");
      }
    } catch (error) {
      toast(api.errorMessage(error), "error");
    }
    return;
  }
  if (action === "open-logs") {
    try {
      await api.openLogFolder();
      toast("已打开日志文件夹");
    } catch (error) {
      toast(api.errorMessage(error), "error");
    }
  }
});

app.addEventListener("change", (event) => {
  if (event.target?.dataset.action === "toggle-protocol") {
    const port = event.target.closest(".protocol-option")?.querySelector(".protocol-port");
    if (port) port.disabled = !event.target.checked;
    return;
  }
  if (event.target?.name !== "floatingEnabled") return;
  const enabled = Boolean(event.target.checked);
  const position = document.querySelector('#settings-form [name="floatingPosition"]');
  const previewButton = document.querySelector('[data-action="preview-floating"]');
  if (position) position.disabled = !enabled;
  if (previewButton) previewButton.disabled = !enabled;
});

app.addEventListener("contextmenu", (event) => {
  const peerItem = event.target.closest(".peer-item");
  if (peerItem) {
    event.preventDefault();
    showPeerMenu(findPeer(peerItem.dataset.id), event.clientX, event.clientY);
    return;
  }
  const row = event.target.closest("[data-entry-id]");
  if (row && state.page === "browser") {
    event.preventDefault();
    showEntryMenu(currentEntry(row.dataset.entryId), event.clientX, event.clientY);
  }
});

app.addEventListener("dblclick", (event) => {
  const row = event.target.closest("[data-entry-id]");
  if (row) app.querySelector(`[data-action="row-double"][data-id="${CSS.escape(row.dataset.entryId)}"]`)?.click();
});

window.addEventListener("keydown", (event) => {
  if (event.key === "Escape") {
    if (preview.isOpen()) {
      preview.close();
      return;
    }
    closeContextMenu();
    dialogs.close();
  }
  if (event.key === " " && state.page === "browser" && state.selection.length && !preview.isOpen()) {
    event.preventDefault();
    if (state.selection.length !== 1) {
      toast("请选择一个文件再预览", "info");
      return;
    }
    const entry = currentEntry(state.selection[0]);
    if (!entry) return;
    if (entry.isDir) {
      toast("文件夹不能预览", "info");
      return;
    }
    openPreviewEntry(entry);
  }
});

// ---- 启动 ----

// 先等 Wails 宿主注入 runtime flags，否则首屏会把真实宿主当成浏览器预览。
await api.whenNativeHost();
if (/Mac/i.test(navigator.platform) && window._wails?.flags) {
  document.body.classList.add("platform-mac");
}

state.peers = await api.listDevices().catch(() => []);
state.transfers = await api.getTransfers().catch(() => []);
try {
  const [config, settings] = await Promise.all([api.getConfig(), api.getSettings()]);
  applyConfig(config);
  state.settings = settings;
} catch (error) {
  applyConfig(api.fallbackConfig());
  state.settings = api.fallbackSettings();
  toast(`读取设置失败：${api.errorMessage(error)}`, "error");
}
render();
void api.getLocalAddresses().then(([address]) => {
  state.localAddress = address || "";
  if (app.querySelector(".device-nav")) renderSidebar();
}).catch(() => {});
if (state.config?.warning) {
  showMessage("配置文件已重置", state.config.warning);
}

// ---- 传输队列事件 ----

api.onTransfers((tasks) => {
  if (!Array.isArray(tasks)) return;
  state.transfers = tasks;
  renderTransfersPanel();
});

api.onTransfersComplete(async (result) => {
  if (!result) return;
  if (result.kind === "download") {
    if (result.failed > 0) {
      const detail = result.message ? `：${result.message}` : "";
      toast(`下载结束，${result.failed} 个文件失败${detail}`, "error", result.localPath ? { label: revealLabel(), onClick: () => api.revealDownload(result.localPath) } : null);
    } else if (result.canceled > 0) {
      toast("下载已取消", "info");
    } else {
      toast(`下载完成，共 ${result.completed} 个文件`, "success", result.localPath ? { label: revealLabel(), onClick: () => api.revealDownload(result.localPath) } : null);
    }
    return;
  }
  if (result.failed > 0) {
    const detail = result.message ? `：${result.message}` : "";
    toast(`上传结束，${result.failed} 个文件失败${detail}`, "error");
  } else if (result.canceled > 0) {
    toast("上传已取消", "info");
  } else if (result.completed > 0) {
    toast(`上传完成，共 ${result.completed} 个文件`);
  }
  if (state.page === "browser" && state.activePeer?.id === result.peerId && result.remotePath === state.currentPath) {
    await loadDir(state.currentPath);
  }
});

// 从访达或资源管理器拖入文件/文件夹。
// Go 侧转发的事件作为兜底；正常情况下上面接管的运行时入口已经处理了拖放。
api.onFilesDropped((filenames) => handleDroppedFiles(filenames));

api.onFloatingUploadRequest((request) => {
  if (!request?.peer || !Array.isArray(request.paths)) return;
  void uploadLocalPaths(request.paths, { peer: request.peer, floatingDrop: true });
});

// 设备发现、上线/离线时刷新左侧列表。浏览中的设备下线时提示。
api.onPeersChanged((peers) => {
  if (!Array.isArray(peers)) return;
  const activeId = state.activePeer?.id;
  const activeBefore = activeId ? state.activePeer : null;
  state.peers = peers;
  if (activeId) {
    const current = peers.find((peer) => peer.id === activeId);
    if (!current) {
      state.activePeer = null;
      if (state.page === "browser") {
        state.page = "devices";
        state.entries = [];
        state.selection = [];
      }
      toast("设备已离线", "error");
    } else {
      if (activeBefore?.online && !current.online) toast("设备已离线", "error");
      state.activePeer = current;
    }
  }
  if (state.page === "myshare" || state.page === "settings") {
    renderSidebar();
  } else {
    render({ preserveScroll: true });
  }
});

// 证书变化事件。主动连接/浏览时会同步处理结果，这里只处理后台探测发现的变化。
api.onCertificateChanged(async (alert) => {
  if (!alert || state.connectingPeerId || dialogs.isOpen()) return;
  const trust = await dialogs.certificateChanged();
  if (!trust) return;
  try {
    await api.trustPeerCertificate(alert.deviceId, alert.fingerprint);
    toast("已更新信任的设备证书");
    if (state.activePeer?.id === alert.deviceId) await loadDir(state.currentPath, { renderAfter: true });
  } catch (error) {
    toast(api.errorMessage(error), "error");
  }
});

// 托盘菜单或后端自动关闭共享时，刷新界面状态。事件与手动操作的 Toast 做去重。
let lastShareError = state.config?.shareError || "";
api.onShareState((config) => {
  if (!config) return;
  const previousEnabled = state.shareEnabled;
  applyConfig(config);
  if (state.page === "myshare") {
    render();
  } else if (state.page === "settings") {
    renderSidebar();
  } else {
    render({ preserveScroll: true });
  }
  const shareError = String(config.shareError || "");
  if (shareError && shareError !== lastShareError) {
    lastShareError = shareError;
    toast(shareError, "error");
  } else if (!shareError && previousEnabled !== state.shareEnabled) {
    toast(state.shareEnabled ? "共享已开启" : "共享已关闭");
  }
  if (!shareError) lastShareError = "";
});
