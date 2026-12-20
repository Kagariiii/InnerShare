const macIcon = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M16.4 12.6c0-2 1.6-3 1.7-3.1a3.7 3.7 0 0 0-2.9-1.6c-1.2-.1-2.3.7-2.9.7-.6 0-1.5-.7-2.5-.7a3.9 3.9 0 0 0-3.3 2c-1.4 2.4-.4 6 1 7.9.7.9 1.4 1.9 2.4 1.8 1 0 1.3-.6 2.5-.6 1.1 0 1.5.6 2.5.6 1 0 1.7-.9 2.3-1.8.8-1 1.1-2.1 1.1-2.2a3.4 3.4 0 0 1-1.9-3z"/><path d="M14.4 6.5a3.4 3.4 0 0 0 .8-2.5 3.5 3.5 0 0 0-2.3 1.2 3.2 3.2 0 0 0-.8 2.4 2.9 2.9 0 0 0 2.3-1.1z"/></svg>';
const windowsIcon = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 5.4 10.8 4v7.1H3zm9.1-1.7L21 2v9.1h-8.9zM3 12.5h7.8v7.1L3 18.2zm9.1 0H21v9.1l-8.9-1.7z"/></svg>';

export function renderDevices({ peers = [], shareEnabled, localAddress, activePeer, page }) {
  const isMyShare = page === "myshare";
  return `<nav class="device-nav" aria-label="主导航">
    <button class="nav-item ${isMyShare ? "is-active nav-local" : ""}" data-action="nav-myshare">
      ${isMyShare ? `<span class="peer-os"><svg class="local-device-icon" viewBox="0 0 24 24" aria-hidden="true"><rect x="4" y="5" width="16" height="11" rx="2"/><path d="M9 19h6m-3-3v3"/></svg></span><span class="peer-info"><span>本机共享</span>${localAddress ? `<span class="peer-ip">${escapeHtml(localAddress)}</span>` : ""}</span>` : `<span class="nav-icon">${folderIcon()}</span><span class="nav-label">我的共享</span>`}
      <span class="status-dot ${shareEnabled ? "is-online" : "is-offline"}" title="${shareEnabled ? "共享已开启" : "共享已关闭"}"></span>
    </button>
    <div class="nav-section-title"><span>附近的设备</span><span class="search-state">${isMyShare ? "" : "<i></i>"} ${peers.length ? `已发现 ${peers.length} 台` : "搜索中"}</span></div>
    <div class="peer-list">
      ${peers.length ? peers.map((peer) => {
        const ip = peerIp(peer);
        return `<button class="peer-item ${page === "browser" && activePeer?.id === peer.id ? "is-active" : ""} ${peer.online ? "" : "is-offline"}" data-action="peer" data-id="${peer.id}" title="${peer.name}">
        <span class="peer-os">${peer.os === "windows" ? windowsIcon : macIcon}</span>
        <span class="peer-info"><span class="peer-name">${escapeHtml(peer.name)}</span>${ip ? `<span class="peer-ip">${escapeHtml(ip)}</span>` : ""}${isMyShare ? "</span>" : ""}<span class="peer-status"><i class="status-dot ${peer.online ? "is-online" : "is-offline"}"></i>${peer.online ? "在线" : "离线"}${!isMyShare && peer.manual ? " · 手动" : ""}</span>${isMyShare ? "" : "</span>"}
        <span class="peer-more" data-action="peer-menu" data-id="${peer.id}" title="更多操作">···</span>
      </button>`;
      }).join("") : `<div class="peer-empty">正在搜索局域网内的设备…</div>`}
    </div>
    <div class="nav-spacer"></div>
    <button class="nav-item nav-quiet" data-action="manual-add"><span class="nav-icon">＋</span><span>手动添加设备</span></button>
    <button class="nav-item nav-quiet ${page === "settings" ? "is-active" : ""}" data-action="nav-settings"><span class="nav-icon">${settingsIcon()}</span><span>设置</span></button>
  </nav>`;
}

function folderIcon() { return '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 7.5A2.5 2.5 0 0 1 5.5 5h4l2 2H18.5A2.5 2.5 0 0 1 21 9.5v7a2.5 2.5 0 0 1-2.5 2.5h-13A2.5 2.5 0 0 1 3 16.5z"/></svg>'; }
function settingsIcon() { return '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="3"/><path d="m19.4 15 .1.1a1.7 1.7 0 0 1-2.4 2.4l-.1-.1a1.7 1.7 0 0 0-2.9 1.2v.2a1.7 1.7 0 0 1-3.4 0v-.2a1.7 1.7 0 0 0-2.9-1.2l-.1.1a1.7 1.7 0 1 1-2.4-2.4l.1-.1a1.7 1.7 0 0 0-1.2-2.9H4a1.7 1.7 0 0 1 0-3.4h.2a1.7 1.7 0 0 0 1.2-2.9l-.1-.1a1.7 1.7 0 1 1 2.4-2.4l.1.1a1.7 1.7 0 0 0 2.9-1.2V2a1.7 1.7 0 0 1 3.4 0v.2a1.7 1.7 0 0 0 2.9 1.2l.1-.1a1.7 1.7 0 1 1 2.4 2.4l-.1.1a1.7 1.7 0 0 0 1.2 2.9h.2a1.7 1.7 0 0 1 0 3.4h-.2a1.7 1.7 0 0 0-1.2 2.9z"/></svg>'; }
function escapeHtml(text) { return String(text).replace(/[&<>"']/g, (char) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[char]); }
// 只取 IPv4 地址本身，忽略可能附带的端口；非 IPv4 或无效地址返回空字符串。
function peerIp(peer) {
  const match = /^(\d{1,3}(?:\.\d{1,3}){3})(?::\d+)?$/.exec(String(peer?.address || "").trim());
  if (!match) return "";
  const octets = match[1].split(".");
  return octets.every((octet) => Number(octet) <= 255) ? match[1] : "";
}
