function escapeHtml(text) {
  return String(text).replace(/[&<>"']/g, (char) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[char]);
}

export class Dialogs {
  constructor() {
    this.root = null;
    this.resolve = null;
  }

  attach(root) {
    this.root = root;
    root.addEventListener("click", (event) => {
      if (event.target === root) this.close(null);
      const action = event.target.closest("[data-dialog-action]")?.dataset.dialogAction;
      if (action === "close" || action === "cancel") this.close(null);
      else if (action === "confirm") this.close(true);
      else if (action === "connect") {
        const username = root.querySelector('[name="username"]')?.value || "innershare";
        const password = root.querySelector('[name="password"]')?.value || "";
        const remember = root.querySelector('[name="remember"]')?.checked ?? true;
        this.close({ username, password, remember });
      } else if (action === "input-confirm") {
        this.close(root.querySelector(".dialog-input")?.value?.trim() || null);
      } else if (action === "conflict") {
        const mode = event.target.closest("[data-mode]")?.dataset.mode;
        if (mode) {
          const applyToAll = Boolean(root.querySelector('[name="conflictRemember"]')?.checked);
          this.close({ mode, applyToAll });
        }
      } else if (action === "peer-action") {
        this.close(event.target.closest("[data-choice]")?.dataset.choice || null);
      }
    });
    root.addEventListener("submit", (event) => {
      event.preventDefault();
      const input = root.querySelector(".dialog-input");
      this.close(input?.value?.trim() || null);
    });
    root.addEventListener("keydown", (event) => {
      if (event.key !== "Escape" || !this.isOpen()) return;
      event.preventDefault();
      event.stopPropagation();
      this.close(null);
    });
  }

  isOpen() {
    return Boolean(this.root?.querySelector(".modal-backdrop"));
  }

  show({ title, body, footer = "", danger = false, wide = false }) {
    if (!this.root) return Promise.resolve(null);
    this.close(null);
    this.root.innerHTML = `<div class="modal-backdrop"><section class="dialog ${wide ? "dialog-wide" : ""}" role="dialog" aria-modal="true" aria-label="${escapeHtml(title)}" tabindex="-1">
      <button class="icon-button icon-button-compact icon-button-plain dialog-x" data-dialog-action="close" aria-label="关闭" title="关闭">×</button>
      <div class="dialog-heading"><h2>${escapeHtml(title)}</h2></div>
      <div class="dialog-body">${body}</div>
      ${footer ? `<div class="dialog-footer">${footer}</div>` : ""}
    </section></div>`;
    const dialog = this.root.querySelector(".dialog");
    const textInput = this.root.querySelector(".dialog-input");
    const firstInput = textInput || this.root.querySelector("input:not([type=checkbox])");
    if (firstInput) {
      firstInput.focus();
      textInput?.select?.();
    } else {
      dialog?.focus();
    }
    return new Promise((resolve) => { this.resolve = resolve; });
  }

  close(value = null) {
    if (this.root) this.root.innerHTML = "";
    if (this.resolve) {
      const resolve = this.resolve;
      this.resolve = null;
      resolve(value);
    }
  }

  confirm(message, { title = "请确认", confirmText = "确定", danger = false } = {}) {
    return this.show({
      title,
      body: `<p class="dialog-message">${escapeHtml(message)}</p>`,
      footer: `<button class="button" data-dialog-action="cancel">取消</button><button class="button ${danger ? "button-danger" : "button-primary"}" data-dialog-action="confirm">${escapeHtml(confirmText)}</button>`,
    });
  }

  input(title, message, value = "", placeholder = "") {
    return this.show({
      title,
      body: `<p class="dialog-message">${escapeHtml(message)}</p><form class="dialog-form"><input class="input dialog-input" value="${escapeHtml(value)}" placeholder="${escapeHtml(placeholder)}" maxlength="255" aria-label="${escapeHtml(message)}"></form>`,
      footer: `<button class="button" data-dialog-action="cancel">取消</button><button class="button button-primary" data-dialog-action="input-confirm">确定</button>`,
    });
  }

  connect(peerName, { username = "innershare", error = "" } = {}) {
    return this.show({
      title: `连接到「${escapeHtml(peerName)}」`,
      body: `<p class="dialog-message">请输入这台设备的共享账号。</p>
        ${error ? `<p class="dialog-error">${escapeHtml(error)}</p>` : ""}
        <label class="dialog-field">用户名<input class="input" name="username" value="${escapeHtml(username)}" autocomplete="username"></label>
        <label class="dialog-field">密码<input class="input" name="password" type="password" autocomplete="current-password" placeholder="输入访问密码"></label>
        <label class="dialog-check"><input name="remember" type="checkbox" checked><span>记住密码</span></label>`,
      footer: `<button class="button" data-dialog-action="cancel">取消</button><button class="button button-primary" data-dialog-action="connect">连接设备</button>`,
    });
  }

  delete(names) {
    const list = names.slice(0, 5).map((name) => `<li title="${escapeHtml(name)}">${escapeHtml(name)}</li>`).join("");
    const remaining = names.length > 5 ? `<li class="more-items">等 ${names.length - 5} 项</li>` : "";
    return this.show({
      title: "删除所选项目？",
      body: `<ul class="delete-list">${list}${remaining}</ul><p class="warning-copy"><span>!</span> 删除后无法恢复</p>`,
      footer: `<button class="button" data-dialog-action="cancel">取消</button><button class="button button-danger" data-dialog-action="confirm">删除</button>`,
    });
  }

  conflict(filename) {
    return this.show({
      title: "发现同名文件",
      body: `<p class="dialog-message"><strong>${escapeHtml(filename)}</strong> 已存在于当前文件夹。请选择如何处理：</p>
        <label class="dialog-check conflict-remember"><input name="conflictRemember" type="checkbox" checked><span>对剩余文件都这样处理</span></label>`,
      footer: `<button class="button" data-dialog-action="conflict" data-mode="skip">跳过</button><button class="button" data-dialog-action="conflict" data-mode="rename">保留两者</button><button class="button button-primary" data-dialog-action="conflict" data-mode="overwrite">覆盖</button>`,
    });
  }

  certificateChanged() {
    return this.show({
      title: "安全证书发生变化",
      body: `<div class="certificate-alert"><span class="certificate-icon">!</span><p>这台设备的安全证书发生了变化，可能是对方重装了 InnerShare，也可能有人冒充。是否继续信任？</p></div>`,
      footer: `<button class="button" data-dialog-action="cancel">取消连接</button><button class="button button-danger" data-dialog-action="confirm">继续信任</button>`,
    });
  }

  peerActions(peerName) {
    return this.show({
      title: escapeHtml(peerName),
      body: `<p class="dialog-message">选择设备操作。</p>`,
      footer: `<button class="button" data-dialog-action="peer-action" data-choice="connect">连接设备</button><button class="button" data-dialog-action="peer-action" data-choice="certificate">模拟证书变化</button><button class="button" data-dialog-action="cancel">关闭</button>`,
    });
  }
}
