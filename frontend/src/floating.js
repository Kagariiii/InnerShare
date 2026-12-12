import "./styles/theme.css";
import "./styles/floating.css";
import * as api from "./api.js";
import { initializeLanguage, translateDOM } from "./i18n.js";

initializeLanguage();

const root = document.querySelector("#floating-app");
const state = { devices: [], preview: false, status: null, vertical: false };

function escapeHtml(value) {
  return String(value ?? "").replace(/[&<>"']/g, (char) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
  })[char]);
}

function render() {
  const cards = state.devices.map((device) => `
    <article class="device-card" data-file-drop-target="floating-device" data-peer-id="${escapeHtml(device.id)}">
      <span class="device-icon" aria-hidden="true">⇧</span>
      <span class="device-copy"><strong>${escapeHtml(device.name)}</strong><small>${escapeHtml(device.address)}</small></span>
    </article>`).join("");
  const empty = state.devices.length ? "" : `<div class="empty-state">${state.preview ? "暂无可用设备" : "暂无可用设备"}</div>`;
  const status = state.status ? `<div class="floating-status is-${escapeHtml(state.status.kind)}">${escapeHtml(state.status.text)}</div>` : "";
  root.innerHTML = `<section class="floating-shell ${state.vertical ? "is-vertical" : "is-horizontal"}">
    <button type="button" class="floating-close" data-action="close-floating" aria-label="关闭" title="关闭">×</button>
    ${cards ? `<div class="device-list">${cards}</div>` : empty}${status}
  </section>`;
  translateDOM(root);
}

root.addEventListener("click", (event) => {
  if (event.target.closest?.('[data-action="close-floating"]')) void api.hideFloatingWindow();
});

function setDevices(devices) {
  state.devices = Array.isArray(devices) ? devices : [];
  render();
}

let dropPatched = false;
function installDropBridge() {
  const runtime = window._wails;
  if (!runtime || typeof runtime.handlePlatformFileDrop !== "function" || dropPatched) return;
  runtime.handlePlatformFileDrop = (filenames, x, y) => {
    const activeTarget = document.querySelector(".device-card.file-drop-target-active[data-peer-id]");
    const target = document.elementFromPoint(Number(x), Number(y))?.closest('[data-file-drop-target="floating-device"]')
      || activeTarget;
    document.querySelectorAll(".file-drop-target-active").forEach((el) => el.classList.remove("file-drop-target-active"));
    const paths = Array.isArray(filenames) ? filenames.filter(Boolean) : [];
    if (!target || !paths.length) return;
    state.status = { kind: "pending", text: "正在加入上传…" };
    render();
    api.requestFloatingUpload(target.dataset.peerId, paths).catch((error) => {
      state.status = { kind: "failed", text: api.errorMessage(error) };
      render();
      window.setTimeout(() => { void api.hideFloatingWindow(); }, 4000);
    });
  };
  dropPatched = true;
}

installDropBridge();
window.addEventListener("DOMContentLoaded", installDropBridge);
window.setTimeout(installDropBridge, 0);

await api.whenNativeHost();
installDropBridge();
const [devices, settings] = await Promise.all([
  api.listFloatingDevices().catch(() => []),
  api.getSettings().catch(() => ({})),
]);
state.vertical = !["top-center", "bottom-center"].includes(settings.floatingPosition || "top-center");
setDevices(devices);
render();

api.onFloatingDevices(setDevices);
api.onFloatingPosition((position) => {
  state.vertical = !["top-center", "bottom-center"].includes(position);
  render();
});
api.onFloatingPreview((preview) => {
  state.preview = preview;
  state.status = null;
  render();
});
api.onFloatingUploadStatus((event) => {
  if (event.status === "queued") {
    state.status = { kind: "success", text: "已加入上传" };
    render();
    window.setTimeout(() => { void api.hideFloatingWindow(); }, 900);
  } else if (event.status === "failed") {
    state.status = { kind: "failed", text: event.message || "上传失败" };
    render();
    window.setTimeout(() => { void api.hideFloatingWindow(); }, 4000);
  }
});
