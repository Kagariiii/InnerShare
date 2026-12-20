function escapeHtml(text) {
  return String(text ?? "").replace(/[&<>"']/g, (char) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[char]);
}

function formatBytes(value) {
  const size = Number(value || 0);
  if (!Number.isFinite(size) || size <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let result = size;
  let index = 0;
  while (result >= 1024 && index < units.length - 1) {
    result /= 1024;
    index++;
  }
  return `${result >= 100 || index === 0 ? Math.round(result) : result.toFixed(1)} ${units[index]}`;
}

function formatSpeed(value) {
  const speed = Number(value || 0);
  if (!Number.isFinite(speed) || speed <= 0) return "";
  return `${formatBytes(speed)}/s`;
}

function taskDetail(task) {
  if (task.status === "failed" && task.error) return task.error;
  if (task.status === "canceled") return "已取消";
  if (task.status === "completed") return `已完成 · ${formatBytes(task.total || task.transferred)}`;
  if (task.total > 0) {
    return `${formatBytes(task.transferred)} / ${formatBytes(task.total)}${task.speed ? ` · ${formatSpeed(task.speed)}` : ""}`;
  }
  return task.transferred > 0 ? `${formatBytes(task.transferred)}${task.speed ? ` · ${formatSpeed(task.speed)}` : ""}` : "等待传输";
}

function taskProgress(task) {
  if (task.status === "completed") return 100;
  if (task.total > 0) return Math.max(0, Math.min(100, (task.transferred / task.total) * 100));
  return 0;
}

function taskActions(task) {
  const active = task.status === "running" || task.status === "queued";
  return `${active ? `<button class="button button-compact transfer-action" data-action="transfer-cancel" data-id="${escapeHtml(task.id)}">取消</button>` : ""}
      ${task.status === "failed" || task.status === "canceled" ? `<button class="button button-compact transfer-action" data-action="transfer-retry" data-id="${escapeHtml(task.id)}">重试</button>` : ""}
      ${task.status === "completed" ? '<span class="completed-mark">✓</span>' : ""}`;
}

function renderTask(task) {
  const progress = taskProgress(task);
  const failed = task.status === "failed";
  return `<div class="transfer-item" data-task-id="${escapeHtml(task.id)}">
    <span class="transfer-file-icon">${task.direction === "upload" ? "↑" : "↓"}</span>
    <div class="transfer-info">
      <div class="transfer-file-line">
        <strong title="${escapeHtml(task.localPath || task.remotePath)}">${escapeHtml(task.name)}</strong>
        <span>${escapeHtml(task.statusText)}</span>
      </div>
      <div class="progress-track"><span class="progress-fill ${failed ? "progress-failed" : ""}" style="width:${progress}%"></span></div>
      <div class="transfer-detail"><span class="transfer-task-detail">${escapeHtml(taskDetail(task))}</span></div>
    </div>
    <div class="transfer-task-actions" data-status="${task.status}">${taskActions(task)}</div>
  </div>`;
}

function transferSummary(tasks) {
  const active = tasks.filter((task) => task.status === "running" || task.status === "queued");
  const running = tasks.filter((task) => task.status === "running");
  const summary = active.length
    ? `正在传输 ${active.length} 项${running.length ? `（${running.length} 个进行中）` : ""}`
    : tasks.length ? "全部传输已结束" : "暂无传输任务";
  return { active, summary };
}

// 在任务集合没有变化时原地更新，避免每 300 毫秒替换面板 DOM 导致按钮点击丢失。
export function updateTransfersPanel(panel, tasks) {
  const list = panel.querySelector(".transfer-list");
  const rows = list ? Array.from(list.querySelectorAll(".transfer-item")) : [];
  if (rows.length !== tasks.length) return false;
  for (let index = 0; index < tasks.length; index += 1) {
    if (rows[index].dataset.taskId !== tasks[index].id) return false;
  }
  tasks.forEach((task, index) => {
    const row = rows[index];
    const progress = taskProgress(task);
    const failed = task.status === "failed";
    const title = row.querySelector(".transfer-file-line strong");
    if (title) {
      title.textContent = task.name;
      title.title = task.localPath || task.remotePath;
    }
    const status = row.querySelector(".transfer-file-line > span");
    if (status) status.textContent = task.statusText;
    const fill = row.querySelector(".progress-fill");
    if (fill) {
      fill.style.width = `${progress}%`;
      fill.classList.toggle("progress-failed", failed);
    }
    const detail = row.querySelector(".transfer-task-detail");
    if (detail) detail.textContent = taskDetail(task);
    const actions = row.querySelector(".transfer-task-actions");
    if (actions && actions.dataset.status !== task.status) {
      actions.dataset.status = task.status;
      actions.innerHTML = taskActions(task);
    }
  });

  const { active, summary } = transferSummary(tasks);
  const heading = panel.querySelector(".transfer-heading-copy strong");
  if (heading) heading.textContent = active.length ? `正在传输 ${active.length} 项` : "传输";
  const small = panel.querySelector(".transfer-heading-copy small");
  if (small) small.textContent = summary;
  const count = panel.querySelector(".transfer-count");
  if (count) count.textContent = String(active.length || tasks.length);

  const actions = panel.querySelector(".transfer-actions");
  if (actions) {
    const existingClear = actions.querySelector(".transfer-clear");
    const shouldShowClear = !active.length && tasks.length > 0;
    if (shouldShowClear && !existingClear) {
      actions.insertAdjacentHTML("afterbegin", '<button class="button button-compact transfer-clear" data-action="transfer-clear">清除记录</button>');
    } else if (!shouldShowClear && existingClear) {
      existingClear.remove();
    }
  }
  return true;
}

export function renderTransfers({ tasks = [], expanded = true, visible = true } = {}) {
  if (!visible) {
    if (!tasks.length) return "";
    return `<button class="button transfer-reopen" data-action="show-transfers">↓ 显示传输面板</button>`;
  }
  const active = tasks.filter((task) => task.status === "running" || task.status === "queued");
  const running = tasks.filter((task) => task.status === "running");
  const summary = active.length
    ? `正在传输 ${active.length} 项${running.length ? `（${running.length} 个进行中）` : ""}`
    : tasks.length ? "全部传输已结束" : "暂无传输任务";
  return `<section class="transfer-panel ${expanded ? "is-expanded" : "is-collapsed"}">
    <header class="transfer-header">
      <button class="transfer-title" data-action="toggle-transfer" aria-expanded="${expanded}">
        <span class="transfer-title-icon">↕</span>
        <span class="transfer-heading-copy"><strong>${active.length ? `正在传输 ${active.length} 项` : "传输"}</strong><small>${escapeHtml(summary)}</small></span>
        <span class="transfer-count">${active.length || tasks.length}</span>
      </button>
      <div class="transfer-actions">
        ${!active.length && tasks.length ? '<button class="button button-compact transfer-clear" data-action="transfer-clear">清除记录</button>' : ""}
        <button class="icon-button icon-button-compact icon-button-plain transfer-toggle" data-action="toggle-transfer" title="${expanded ? "收起" : "展开"}" aria-label="${expanded ? "收起传输面板" : "展开传输面板"}"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg></button>
        <button class="icon-button icon-button-compact icon-button-plain transfer-close" data-action="hide-transfers" title="隐藏面板" aria-label="隐藏面板">×</button>
      </div>
    </header>
    ${expanded ? (tasks.length ? `<div class="transfer-list">${tasks.map(renderTask).join("")}</div>` : '<div class="transfer-empty">还没有传输任务。</div>') : ""}
  </section>`;
}
