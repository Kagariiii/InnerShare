import * as service from "../bindings/com.innershare.app/internal/app/service.js";
import { Browser, Events } from "@wailsio/runtime";

// 仅在浏览器里预览 Vite 页面时使用的演示数据；Wails 原生宿主始终使用真实数据。
const demoPeers = [
  { id: "peer-mac", name: "林间工作室的 MacBook Pro", os: "mac", version: "0.1.0", address: "192.168.1.23", port: 45200, online: true, manual: false, hasSavedPassword: true },
  { id: "peer-win", name: "设计部 Windows 工作站", os: "windows", version: "0.1.0", address: "192.168.1.31", port: 45200, online: true, manual: false, hasSavedPassword: false },
  { id: "peer-offline", name: "客厅 iMac", os: "mac", version: "0.1.0", address: "192.168.1.8", port: 45200, online: false, manual: false, hasSavedPassword: false },
];

const demoFiles = {
  "/": [
    { id: "设计资料", name: "设计资料", isDir: true, size: "—", sizeBytes: 0, modified: "今天 10:42", modifiedValue: 4, type: "other" },
    { id: "项目文件", name: "项目文件", isDir: true, size: "—", sizeBytes: 0, modified: "昨天 16:08", modifiedValue: 2, type: "other" },
    { id: "共享说明.md", name: "共享说明.md", isDir: false, size: "4 KB", sizeBytes: 4096, modified: "今天 09:20", modifiedValue: 3, type: "markdown" },
    { id: "会议记录.txt", name: "会议记录.txt", isDir: false, size: "2 KB", sizeBytes: 2048, modified: "昨天 15:12", modifiedValue: 2.5, type: "text" },
    { id: "产品界面预览.png", name: "产品界面预览.png", isDir: false, size: "2.4 MB", sizeBytes: 2516582, modified: "昨天 18:36", modifiedValue: 1, type: "image" },
    { id: "架构示意图.png", name: "架构示意图.png", isDir: false, size: "860 KB", sizeBytes: 880640, modified: "2026/11/28 18:36", modifiedValue: 0.5, type: "image" },
  ],
  "/设计资料": [
    { id: "品牌规范", name: "品牌规范", isDir: true, size: "—", sizeBytes: 0, modified: "2026/11/30 14:02", modifiedValue: 2, type: "other" },
    { id: "封面草图.pdf", name: "封面草图.pdf", isDir: false, size: "8.1 MB", sizeBytes: 8493465, modified: "2026/11/29 11:40", modifiedValue: 1, type: "other" },
  ],
  "/设计资料/品牌规范": [],
  "/项目文件": [],
};

const copy = (value) => JSON.parse(JSON.stringify(value));

// 判断文件名是否应被“忽略 .DS_Store 和 ._ 文件”设置过滤：
// .DS_Store 完整匹配（不区分大小写），或以 ._ 开头。
export function isIgnoredName(name, ignoreDSStore = true) {
  if (!ignoreDSStore) return false;
  const value = String(name ?? "");
  return value.toLowerCase() === ".ds_store" || value.startsWith("._");
}

// Wails 原生宿主会注入 window._wails.flags；浏览器里直接打开 Vite 预览时没有它。
const hasNativeHost = () => Boolean(window._wails?.flags);

// Wails 在页面 NavigationCompleted 之后才注入 window._wails.flags，而入口模块
// 脚本会先执行。启动时先等待注入完成，避免首屏误判为浏览器预览而显示演示数据。
let nativeHostReady;
export function whenNativeHost(timeoutMs = 1500) {
  if (!nativeHostReady) {
    nativeHostReady = new Promise((resolve) => {
      if (hasNativeHost()) {
        resolve(true);
        return;
      }
      let settled = false;
      const finish = () => {
        if (settled) return;
        settled = true;
        window.removeEventListener("wails:runtime-config-ready", finish);
        clearTimeout(timer);
        resolve(hasNativeHost());
      };
      // 浏览器预览没有宿主注入，超时后按演示数据处理。
      const timer = window.setTimeout(finish, timeoutMs);
      window.addEventListener("wails:runtime-config-ready", finish, { once: true });
    });
  }
  return nativeHostReady;
}

function demoConfig() {
  return {
    deviceName: "我的电脑",
    sharePath: "",
    shareEnabled: false,
    username: "innershare",
    hasPassword: false,
    peerPort: 45200,
    protocols: {
      http: { enabled: false, port: 45280, status: "stopped" },
      webdav: { enabled: false, port: 45281, status: "stopped" },
      sftp: { enabled: false, port: 45222, status: "stopped" },
    },
    addresses: [],
  };
}

function demoSettings() {
  return { autoStart: false, keepAwake: true, floatingEnabled: true, floatingPosition: "top-center", ignoreDSStore: true, downloadDir: "/Users/lin/Downloads", logDir: "", version: "0.1.0" };
}

const demoMarkdown = `# InnerShare 共享说明

这是一份用于验证预览效果的 **Markdown** 示例文件。渲染时会清理所有脚本和危险属性。

## 表格

| 功能 | 状态 | 说明 |
| --- | --- | --- |
| 图片预览 | 已完成 | 支持 jpg、png、gif、webp、bmp、svg |
| 文本预览 | 已完成 | UTF-8 与 GBK 自动识别 |
| Markdown | 已完成 | 表格、任务列表、代码块 |

## 任务列表

- [x] 局域网自动发现
- [x] 上传、下载与传输队列
- [x] 预览图片、.txt 和 .md
- [ ] 手机浏览器访问

## 引用与代码

> 文件只在本地网络中传输，不会经过互联网。

\`\`\`js
const share = { name: "InnerShare", lan: true };
console.log(\`\${share.name} 已开启局域网共享\`);
\`\`\`

## 链接与图片

[访问示例链接](https://example.com)

![相对路径图片](images/architecture.png)

<script>window.__innersharePreviewXss = "script";</script>
<img src="x" onerror="window.__innersharePreviewXss = 'onerror'">
<img src="https://example.com/track.png" alt="远程图片不应加载">
<svg><script>window.__innersharePreviewXss = "svg";</script></svg>
[恶意链接](javascript:window.__innersharePreviewXss='link')
`;

function demoImagePreview(name) {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="960" height="600" viewBox="0 0 960 600">
    <defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#dbe7f5"/><stop offset="1" stop-color="#b5cbe6"/></linearGradient></defs>
    <rect width="960" height="600" fill="url(#g)"/>
    <rect x="70" y="80" width="820" height="440" rx="26" fill="#ffffff" opacity=".82"/>
    <circle cx="150" cy="150" r="28" fill="#7ba7d9"/>
    <rect x="200" y="126" width="260" height="18" rx="9" fill="#8ba6c4"/>
    <rect x="200" y="158" width="170" height="12" rx="6" fill="#b7c7d9"/>
    <rect x="110" y="230" width="740" height="1" fill="#cfdbe8"/>
    <rect x="110" y="270" width="330" height="200" rx="14" fill="#e8eef6"/>
    <rect x="478" y="270" width="372" height="26" rx="8" fill="#8ba6c4"/>
    <rect x="478" y="314" width="330" height="14" rx="7" fill="#b7c7d9"/>
    <rect x="478" y="344" width="300" height="14" rx="7" fill="#b7c7d9"/>
    <text x="480" y="520" text-anchor="middle" font-family="-apple-system, PingFang SC, sans-serif" font-size="22" fill="#5b7694">${name}</text>
  </svg>`;
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
}

function demoPreview(path) {
  const name = String(path || "").split("/").pop() || "示例文件";
  const extension = name.includes(".") ? name.split(".").pop().toLowerCase() : "";
  if (["jpg", "jpeg", "png", "gif", "webp", "bmp", "svg", "heic"].includes(extension)) {
    return {
      ok: true,
      kind: "image",
      name,
      size: 2516582,
      mimeType: "image/svg+xml",
      dataUrl: demoImagePreview(name),
    };
  }
  if (extension === "txt") {
    return {
      ok: true,
      kind: "text",
      name,
      size: 1024,
      encoding: "UTF-8",
      text: "项目同步会议记录\n\n时间：2026 年 12 月 5 日\n参会人：林、陈、周\n\n1. 首页交互与文件浏览器布局已完成\n2. 下周开始联调局域网传输流程\n3. 优化深色模式下的对比度\n\n备注：这是浏览器预览模式下的示例文本。",
    };
  }
  if (extension === "md" || extension === "markdown") {
    return {
      ok: true,
      kind: "markdown",
      name,
      size: demoMarkdown.length,
      encoding: "UTF-8",
      text: demoMarkdown,
    };
  }
  return {
    ok: true,
    kind: "unsupported",
    name,
    size: 0,
    message: "此类型不支持预览，可以下载后打开",
  };
}

export function fallbackConfig() {
  return demoConfig();
}

export function fallbackSettings() {
  return demoSettings();
}

export function errorMessage(error) {
  const message = error?.message || error?.cause?.message || String(error || "未知错误");
  return message.replace(/^Error:\s*/, "");
}

export async function getConfig() {
  if (!hasNativeHost()) return demoConfig();
  return service.GetConfig();
}

export async function saveShareSettings(settings) {
  if (!hasNativeHost()) return { ...demoConfig(), ...settings, hasPassword: Boolean(settings.password) };
  return service.SaveShareSettings(settings);
}

export async function setShareEnabled(enabled) {
  if (!hasNativeHost()) return { ...demoConfig(), shareEnabled: enabled };
  return service.SetShareEnabled(enabled);
}

export async function chooseShareFolder() {
  if (!hasNativeHost()) return "";
  return service.ChooseShareFolder();
}

export async function getSettings() {
  if (!hasNativeHost()) return demoSettings();
  return service.GetSettings();
}

export async function saveSettings(settings) {
  if (!hasNativeHost()) return { ...demoSettings(), ...settings };
  return service.SaveSettings(settings);
}

export async function showFloatingPreview() {
  if (!hasNativeHost()) return;
  return service.ShowFloatingPreview();
}

export async function hideFloatingWindow() {
  if (!hasNativeHost()) return;
  return service.HideFloatingWindow();
}

export async function listFloatingDevices() {
  if (!hasNativeHost()) return copy(demoPeers.filter((peer) => peer.online && peer.hasSavedPassword));
  return service.ListFloatingDevices();
}

export async function requestFloatingUpload(peerID, paths) {
  if (!hasNativeHost()) return;
  return service.RequestFloatingUpload(peerID, paths);
}

export async function showMainWindow() {
  if (!hasNativeHost()) return;
  return service.ShowMainWindow();
}

export async function notifyFloatingUploadQueued() {
  if (!hasNativeHost()) return;
  return service.NotifyFloatingUploadQueued();
}

export async function notifyFloatingUploadFailed(message) {
  if (!hasNativeHost()) return;
  return service.NotifyFloatingUploadFailed(message);
}

export async function chooseDownloadDir() {
  if (!hasNativeHost()) return "";
  return service.ChooseDownloadDir();
}

export async function openLogFolder() {
  if (!hasNativeHost()) return;
  return service.OpenLogFolder();
}

export async function getLocalAddresses() {
  if (!hasNativeHost()) return [];
  return service.GetLocalAddresses();
}

// ---- 设备发现与远程浏览 ----

export async function listDevices() {
  if (!hasNativeHost()) return copy(demoPeers);
  return service.ListDevices();
}

export async function addManualPeer(input) {
  if (!hasNativeHost()) {
    const address = String(input || "").trim();
    if (!/^\d{1,3}(\.\d{1,3}){3}(:\d+)?$/.test(address)) {
      throw new Error("请输入有效的 IPv4 地址，例如 192.168.1.20 或 192.168.1.20:45200");
    }
    const id = `manual-${address}`;
    const peer = { id, name: `手动设备 ${address}`, os: "mac", version: "0.1.0", address, port: 45200, online: true, manual: true, hasSavedPassword: false };
    if (!demoPeers.some((item) => item.id === id)) demoPeers.push(peer);
    return { ...peer };
  }
  return service.AddManualPeer(input);
}

export async function removeManualPeer(peerID) {
  if (!hasNativeHost()) {
    const index = demoPeers.findIndex((item) => item.id === peerID);
    if (index >= 0) demoPeers.splice(index, 1);
    return index >= 0;
  }
  return service.RemoveManualPeer(peerID);
}

export async function connectPeer(input) {
  if (!hasNativeHost()) {
    const peer = demoPeers.find((item) => item.id === input.peerId) || demoPeers[0];
    const password = input.password || (peer.hasSavedPassword ? "demo-saved-password" : "");
    if (!password) {
      return { ok: false, device: peer, path: "/", entries: [], code: "PASSWORD_REQUIRED", message: "请输入访问密码", needsPassword: true };
    }
    if (password === "wrong") {
      return { ok: false, device: peer, path: "/", entries: [], code: "AUTH_FAILED", message: "密码错误，请重新输入", needsPassword: true };
    }
    return { ok: true, device: { ...peer, online: true }, path: "/", entries: copy(demoFiles["/"]) };
  }
  return service.ConnectPeer(input);
}

export async function listPeerDir(peerID, path = "/") {
  if (!hasNativeHost()) {
    const entries = demoFiles[path] || [];
    return { ok: true, device: demoPeers.find((item) => item.id === peerID) || demoPeers[0], path, entries: copy(entries) };
  }
  return service.ListPeerDir({ peerId: peerID, path });
}

export async function previewPeerFile(input) {
  if (!hasNativeHost()) return demoPreview(input?.path);
  return service.PreviewPeerFile(input);
}

export async function forgetPeerPassword(peerID) {
  if (!hasNativeHost()) return;
  return service.ForgetPeerPassword(peerID);
}

export async function disconnectPeer(peerID) {
  if (!hasNativeHost()) return;
  return service.DisconnectPeer(peerID);
}

// Markdown 里的链接一律交给系统浏览器打开，不在应用内跳转。
export async function openExternalURL(url) {
  const value = String(url || "").trim();
  if (!/^(https?:|mailto:)/i.test(value)) {
    throw new Error("链接地址无效，已阻止打开");
  }
  if (!hasNativeHost()) {
    window.open(value, "_blank", "noopener,noreferrer");
    return;
  }
  await Browser.OpenURL(value);
}

export async function trustPeerCertificate(peerID, fingerprint) {
  if (!hasNativeHost()) return;
  return service.TrustPeerCertificate(peerID, fingerprint);
}

// ---- 上传、下载与远程文件操作 ----

function demoInspect(input) {
  const names = (input.localPaths || []).map((value) => {
    const parts = String(value).split(/[\\/]/);
    const name = parts[parts.length - 1] || value;
    return {
      localPath: value,
      name,
      suggestedName: name,
      remotePath: `${input.remoteDir === "/" ? "" : input.remoteDir}/${name}`,
      isDir: false,
      size: 1024,
      exists: false,
      dirs: [],
      files: [{ localPath: value, relativePath: name, remotePath: `${input.remoteDir === "/" ? "" : input.remoteDir}/${name}`, size: 1024, exists: false }],
    };
  });
  return { ok: true, items: names, invalid: [] };
}

export async function chooseUploadFiles() {
  if (!hasNativeHost()) return [];
  return service.ChooseUploadFiles();
}

export async function chooseUploadFolder() {
  if (!hasNativeHost()) return "";
  return service.ChooseUploadFolder();
}

export async function inspectUpload(input) {
  if (!hasNativeHost()) return demoInspect(input);
  return service.InspectUpload(input);
}

export async function startUpload(input) {
  if (!hasNativeHost()) return { ok: true, batchId: "demo-upload", taskIds: [] };
  return service.StartUpload(input);
}

export async function startDownload(input) {
  if (!hasNativeHost()) return { ok: true, batchId: "demo-download", taskIds: [] };
  return service.StartDownload(input);
}

export async function createFolder(input) {
  if (!hasNativeHost()) return { ok: true };
  return service.CreateFolder(input);
}

export async function renamePeerItem(input) {
  if (!hasNativeHost()) return { ok: true };
  return service.RenamePeerItem(input);
}

export async function deletePeerItems(input) {
  if (!hasNativeHost()) return { ok: true };
  return service.DeletePeerItems(input);
}

export async function getTransfers() {
  if (!hasNativeHost()) return [];
  return service.GetTransfers();
}

export async function cancelTransfer(taskID) {
  if (!hasNativeHost()) return true;
  return service.CancelTransfer(taskID);
}

export async function retryTransfer(taskID) {
  if (!hasNativeHost()) return true;
  return service.RetryTransfer(taskID);
}

export async function clearFinishedTransfers() {
  if (!hasNativeHost()) return;
  return service.ClearFinishedTransfers();
}

export async function revealDownload(localPath) {
  if (!hasNativeHost()) return;
  return service.RevealDownload(localPath);
}

// 传输任务进度（Go 侧每 300 毫秒推送一次）。
export function onTransfers(handler) {
  if (!hasNativeHost()) return () => {};
  return Events.On("transfers:update", (event) => handler(event.data || []));
}

// 一批传输全部结束。
export function onTransfersComplete(handler) {
  if (!hasNativeHost()) return () => {};
  return Events.On("transfers:complete", (event) => handler(event.data));
}

// 从访达/资源管理器拖入窗口的真实文件路径。
// 原生拖放由 main.go 的 Go 事件转发为 files:dropped。
export function onFilesDropped(handler) {
  if (!hasNativeHost()) return () => {};
  return Events.On("files:dropped", (event) => {
    const files = event.data;
    handler(Array.isArray(files) ? files : [], { files });
  });
}

// 设备列表变化（发现、离线、手动添加/移除）时由 Go 侧推送。
export function onPeersChanged(handler) {
  if (!hasNativeHost()) return () => {};
  return Events.On("peers:changed", (event) => handler(event.data || []));
}

// 证书变化事件。主动连接时结果里也会带 certificateChanged，前端会做去重。
export function onCertificateChanged(handler) {
  if (!hasNativeHost()) return () => {};
  return Events.On("peer:certificate-changed", (event) => handler(event.data));
}

// 共享总开关变化（包括托盘菜单触发和共享文件夹失效）时由 Go 侧推送。
export function onShareState(handler) {
  if (!hasNativeHost()) return () => {};
  return Events.On("share:state", (event) => handler(event.data));
}

export function onFloatingDevices(handler) {
  if (!hasNativeHost()) return () => {};
  return Events.On("floating:devices", (event) => handler(event.data || []));
}

export function onFloatingPreview(handler) {
  if (!hasNativeHost()) return () => {};
  return Events.On("floating:preview", (event) => handler(Boolean(event.data)));
}

export function onFloatingPosition(handler) {
  if (!hasNativeHost()) return () => {};
  return Events.On("floating:position", (event) => handler(String(event.data || "top-center")));
}

export function onFloatingUploadRequest(handler) {
  if (!hasNativeHost()) return () => {};
  return Events.On("floating:upload-request", (event) => handler(event.data));
}

export function onFloatingUploadStatus(handler) {
  if (!hasNativeHost()) return () => {};
  return Events.On("floating:upload-status", (event) => handler(event.data || {}));
}
