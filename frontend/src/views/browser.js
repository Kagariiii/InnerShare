function iconFor(entry) {
  if (entry.isDir) return '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 7.5A2.5 2.5 0 0 1 5.5 5h4l2 2H18.5A2.5 2.5 0 0 1 21 9.5v7a2.5 2.5 0 0 1-2.5 2.5h-13A2.5 2.5 0 0 1 3 16.5z"/></svg>';
  const ext = entry.name.split(".").at(-1).toLowerCase();
  const label = ext.length < 5 ? ext.toUpperCase() : "文件";
  return `<span class="file-type-icon type-${entry.type || "other"}">${label}</span>`;
}
function escapeHtml(text) { return String(text ?? "").replace(/[&<>"']/g, (char) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[char]); }

const uploadFileIcon = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 15V4m0 0L7.5 8.5M12 4l4.5 4.5"/><path d="M4 15v3a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-3"/></svg>';
const uploadFolderIcon = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 7.5A2.5 2.5 0 0 1 5.5 5h4l2 2h7A2.5 2.5 0 0 1 21 9.5v7a2.5 2.5 0 0 1-2.5 2.5h-13A2.5 2.5 0 0 1 3 16.5z"/><path d="M12 16v-5m0 0-2 2m2-2 2 2"/></svg>';
const downloadIcon = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 4v12m0 0 4.5-4.5M12 16l-4.5-4.5"/><path d="M4 17v1a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-1"/></svg>';
const refreshIcon = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M20 12a8 8 0 1 1-2.3-5.7"/><path d="M20 4v5h-5"/></svg>';
const deleteIcon = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 7h16M9 7V5a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2m3 0-1 12a2 2 0 0 1-2 2H9a2 2 0 0 1-2-2L6 7"/><path d="M10 11v5m4-5v5"/></svg>';
const moreIcon = '<svg viewBox="0 0 24 24" aria-hidden="true"><path class="dots-icon" d="M5 12h.01M12 12h.01M19 12h.01"/></svg>';

export function renderBrowser({ peer, path, entries = [], selection = [], sortBy, sortDirection, refreshing = false }) {
  const parts = path.split("/").filter(Boolean);
  let cumulative = "";
  const crumbs = [parts.length
    ? '<button type="button" data-action="breadcrumb" data-path="/">共享文件夹</button>'
    : '<span class="crumb-current" aria-current="page">共享文件夹</span>'];
  parts.forEach((part, index) => {
    cumulative += `/${part}`;
    crumbs.push('<span class="crumb-separator" aria-hidden="true">/</span>');
    crumbs.push(index === parts.length - 1
      ? `<span class="crumb-current" aria-current="page">${escapeHtml(part)}</span>`
      : `<button type="button" data-action="breadcrumb" data-path="${escapeHtml(cumulative)}">${escapeHtml(part)}</button>`);
  });
  const offline = peer?.online === false;
  const hasSelection = selection.length > 0;
  const singleSelection = selection.length === 1;
  const refreshLabel = refreshing ? "正在刷新…" : "刷新";
  return `<section class="browser-page">
    <header class="browser-header">
      <h1>${escapeHtml(peer?.name || "远程设备")}</h1>
      <div class="breadcrumbs"><div class="crumb-track">${crumbs.join("")}</div></div>
      ${offline ? '<div class="browser-offline" role="alert"><i class="status-dot is-offline"></i> 设备已离线，当前显示的是上次加载的内容。</div>' : ""}
    </header>
    <section class="card browser-card">
      <div class="browser-toolbar">
        <div class="browser-toolbar-group">
          <button type="button" class="button" data-action="toolbar-upload" ${offline ? "disabled" : ""}>${uploadFileIcon}<span>上传文件</span></button>
          <button type="button" class="button" data-action="toolbar-upload-folder" ${offline ? "disabled" : ""}>${uploadFolderIcon}<span>上传文件夹</span></button>
        </div>
        <div class="browser-toolbar-group">
          <button type="button" class="icon-button icon-button-compact" data-action="toolbar-download" title="下载" aria-label="下载" ${hasSelection && !offline ? "" : "disabled"}>${downloadIcon}</button>
          <button type="button" class="icon-button icon-button-compact" data-action="refresh" title="${refreshLabel}" aria-label="${refreshLabel}" aria-busy="${refreshing}" ${offline || refreshing ? "disabled" : ""}><span class="refresh-icon ${refreshing ? "is-spinning" : ""}">${refreshIcon}</span></button>
          <button type="button" class="icon-button icon-button-compact button-danger" data-action="toolbar-delete" title="删除" aria-label="删除" ${hasSelection && !offline ? "" : "disabled"}>${deleteIcon}</button>
          <button type="button" class="icon-button icon-button-compact" data-action="browser-more" title="更多操作" aria-label="更多操作" aria-haspopup="menu" aria-expanded="false">${moreIcon}</button>
        </div>
      </div>
      <div class="file-list-wrap" data-file-drop-target="browser">
        <div class="drop-overlay"><div class="drop-card"><span class="drop-icon">↑</span><strong>松开即可上传到当前文件夹</strong><span>可以同时拖入多个文件或文件夹</span></div></div>
        <div class="file-list">
          ${entries.length ? `<div class="file-rows">${entries.map((entry) => `<div class="file-row ${selection.includes(entry.id) ? "is-selected" : ""}" data-entry-id="${escapeHtml(entry.id)}">
            <button type="button" class="file-cell file-name-cell" data-action="entry" data-id="${escapeHtml(entry.id)}" title="${escapeHtml(entry.name)}">
              <span class="entry-icon">${iconFor(entry)}</span><span class="file-name">${escapeHtml(entry.name)}</span>
            </button>
            <span class="file-cell file-size">${escapeHtml(entry.size)}</span><span class="file-cell file-modified">${escapeHtml(entry.modified)}</span>
            <button class="sr-double" data-action="row-double" data-id="${escapeHtml(entry.id)}" tabindex="-1" aria-hidden="true"></button>
          </div>`).join("")}</div>` : `<div class="empty-folder"><div class="empty-folder-art">${iconFor({ isDir: true })}</div><strong>这个文件夹是空的</strong><span>可以把文件拖到这里上传。</span></div>`}
        </div>
      </div>
    </section>
  </section>`;
}
