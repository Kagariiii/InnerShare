function iconFor(entry) {
  if (entry.isDir) return '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 7.5A2.5 2.5 0 0 1 5.5 5h4l2 2H18.5A2.5 2.5 0 0 1 21 9.5v7a2.5 2.5 0 0 1-2.5 2.5h-13A2.5 2.5 0 0 1 3 16.5z"/></svg>';
  const ext = entry.name.split(".").at(-1).toLowerCase();
  const label = ext.length < 5 ? ext.toUpperCase() : "文件";
  return `<span class="file-type-icon type-${entry.type || "other"}">${label}</span>`;
}
function escapeHtml(text) { return String(text ?? "").replace(/[&<>"']/g, (char) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[char]); }

export function renderBrowser({ peer, path, entries = [], selection = [], sortBy, sortDirection }) {
  const parts = path.split("/").filter(Boolean);
  let cumulative = "";
  const crumbs = [`<button data-action="breadcrumb" data-path="/" class="${!parts.length ? "is-current" : ""}">共享文件夹</button>`];
  parts.forEach((part, index) => {
    cumulative += `/${part}`;
    crumbs.push(`<span class="crumb-separator">/</span><button data-action="breadcrumb" data-path="${escapeHtml(cumulative)}" class="${index === parts.length - 1 ? "is-current" : ""}">${escapeHtml(part)}</button>`);
  });
  const offline = peer?.online === false;
  const hasSelection = selection.length > 0;
  const singleSelection = selection.length === 1;
  return `<section class="browser-page">
    <header class="browser-header">
      <div class="browser-heading">
        <div><div class="eyebrow">${escapeHtml(peer?.name || "远程设备")}</div><h1>文件</h1></div>
        <div class="browser-head-actions"><button class="icon-button" data-action="refresh" title="刷新">↻</button><button class="button button-subtle" data-action="show-transfers">传输记录</button></div>
      </div>
      ${offline ? '<div class="browser-offline" role="alert"><i class="status-dot is-offline"></i> 设备已离线，当前显示的是上次加载的内容。</div>' : ""}
      <div class="breadcrumbs"><button class="icon-button back-button" data-action="up" title="返回上一级">←</button><div class="crumb-track">${crumbs.join("")}</div></div>
      <div class="toolbar">
        <button class="button button-primary" data-action="toolbar-upload" ${offline ? "disabled" : ""}>↑ 上传文件</button>
        <button class="button" data-action="toolbar-upload-folder" ${offline ? "disabled" : ""}>上传文件夹</button>
        <span class="toolbar-divider"></span>
        <button class="button" data-action="toolbar-mkdir" ${offline ? "disabled" : ""}>＋ 新建文件夹</button>
        <button class="button" data-action="toolbar-download" ${hasSelection && !offline ? "" : "disabled"}>↓ 下载</button>
        <button class="button" data-action="toolbar-rename" ${singleSelection && !offline ? "" : "disabled"}>重命名</button>
        <button class="button button-danger-quiet" data-action="toolbar-delete" ${hasSelection && !offline ? "" : "disabled"}>删除</button>
      </div>
    </header>
    <div class="file-list-wrap" data-file-drop-target="browser">
      <div class="drop-overlay"><div class="drop-card"><span class="drop-icon">↑</span><strong>松开即可上传到当前文件夹</strong><span>可以同时拖入多个文件或文件夹</span></div></div>
      <div class="file-list">
        <div class="file-table-head">
          <button class="file-name-head" data-action="sort" data-sort="name">名称 ${sortBy === "name" ? (sortDirection > 0 ? "↑" : "↓") : ""}</button>
          <button data-action="sort" data-sort="size">大小 ${sortBy === "size" ? (sortDirection > 0 ? "↑" : "↓") : ""}</button>
          <button data-action="sort" data-sort="modified">修改时间 ${sortBy === "modified" ? (sortDirection > 0 ? "↑" : "↓") : ""}</button>
        </div>
        ${entries.length ? `<div class="file-rows">${entries.map((entry) => `<div class="file-row ${selection.includes(entry.id) ? "is-selected" : ""}" data-entry-id="${escapeHtml(entry.id)}">
          <button class="file-cell file-name-cell" data-action="entry" data-id="${escapeHtml(entry.id)}" title="${escapeHtml(entry.name)}">
            <span class="entry-icon">${iconFor(entry)}</span><span class="file-name">${escapeHtml(entry.name)}</span>
          </button>
          <span class="file-cell file-size">${escapeHtml(entry.size)}</span><span class="file-cell file-modified">${escapeHtml(entry.modified)}</span>
          <button class="sr-double" data-action="row-double" data-id="${escapeHtml(entry.id)}" tabindex="-1" aria-hidden="true"></button>
        </div>`).join("")}</div>` : `<div class="empty-folder"><div class="empty-folder-art">${iconFor({ isDir: true })}</div><strong>这个文件夹是空的</strong><span>可以把文件拖到这里上传。</span></div>`}
      </div>
    </div>
    <footer class="browser-status"><span>${entries.length} 个项目</span><span>${selection.length ? `已选择 ${selection.length} 项` : "按住 ⌘ / Ctrl 可多选"}</span></footer>
  </section>`;
}
