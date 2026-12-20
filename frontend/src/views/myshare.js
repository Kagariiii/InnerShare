function escapeHtml(text) {
  return String(text ?? "").replace(/[&<>"']/g, (char) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[char]);
}

const protocolMeta = [
  { id: "http", name: "HTTP" },
  { id: "webdav", name: "WebDAV" },
  { id: "sftp", name: "SFTP" },
];

export function renderMyShare({ shareEnabled, config }) {
  const protocols = config?.protocols || {};
  const hasPassword = Boolean(config?.hasPassword);
  const addresses = Array.isArray(config?.addresses) ? config.addresses : [];
  const shareError = String(config?.shareError || "");
  const peerPort = Number(config?.peerPort) || 45200;

  return `<section class="settings-page myshare-page">
    <header class="page-header myshare-header">
      <div class="myshare-title-row">
        <h1 id="myshare-title">本机共享</h1>
        <label class="switch-row share-master"><input class="switch-input" type="checkbox" role="switch" aria-labelledby="myshare-title" data-action="toggle-share" ${shareEnabled ? "checked" : ""}><span class="switch-ui switch-ui-live"></span></label>
        <button class="icon-button share-transfer-button" type="button" data-action="show-transfers" aria-label="展开传输面板" title="展开传输面板"><svg viewBox="0 0 24 24" aria-hidden="true"><rect x="2" y="4" width="20" height="16" rx="2"/><path class="share-transfer-pane" d="M15 4h5a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-5z"/><path d="m9 9-3 3 3 3m-3-3h6"/></svg></button>
      </div>
      <div class="share-save-row">
        <h2>共享设置</h2>
        <button class="button button-primary button-compact" type="button" data-action="save-share">保存更改</button>
        <span>点击「保存更改」后，下方的设置才会生效</span>
      </div>
    </header>
    <div class="page-scroll">
    ${shareError ? `<div class="share-alert" role="alert"><span class="share-alert-icon">!</span><div><b>共享未能正常运行</b><p>${escapeHtml(shareError)}</p></div></div>` : ""}
    <form id="share-form" class="settings-form" onsubmit="return false">
      <input type="hidden" name="peerPort" value="${peerPort}">
      <section class="settings-card">
        <h2 class="share-card-title">基本信息</h2>
        <div class="form-grid">
          <div class="form-column">
            <label class="field"><span>设备名称</span><input class="input" name="deviceName" value="${escapeHtml(config?.deviceName || "")}" maxlength="40"></label>
            <label class="field"><span>用户名</span><input class="input" name="username" value="${escapeHtml(config?.username || "")}" autocomplete="username" maxlength="64"></label>
          </div>
          <div class="form-column">
            <div class="field"><label for="share-path">共享文件夹</label><div class="input inline-field"><input id="share-path" name="sharePath" value="${escapeHtml(config?.sharePath || "")}" readonly><button type="button" class="inline-field-action" data-action="choose-share-folder">变更共享文件夹</button></div></div>
            <div class="field"><label for="share-password">密码</label><div class="input inline-field"><input id="share-password" name="password" type="password" value="" autocomplete="new-password" placeholder="${hasPassword ? "已设置，留空保持不变" : ""}"><button type="button" class="inline-field-action" data-action="toggle-password">显示</button></div></div>
          </div>
        </div>
      </section>
      <section class="settings-card protocol-section">
        <h2 class="share-card-title">共享协议</h2>
        <div class="protocol-grid">${protocolMeta.map(({ id, name }) => {
          const protocol = protocols[id];
          return `<div class="protocol-option" role="group" aria-labelledby="${id}-label">
            <label class="switch-row protocol-toggle">
              <span id="${id}-label">${name}</span><input class="switch-input" type="checkbox" role="switch" name="${id}Enabled" data-action="toggle-protocol" ${protocol?.enabled ? "checked" : ""}><span class="switch-ui"></span>
            </label>
            <fieldset class="protocol-port" ${protocol?.enabled ? "" : "disabled"}>
              <label for="${id}-port">端口：</label>
              <div class="input protocol-stepper">
                <input id="${id}-port" name="${id}Port" type="number" min="1024" max="65535" value="${Number(protocol?.port) || ""}">
                <button type="button" data-action="step-protocol-port" data-step="-1" aria-label="减小端口号">−</button>
                <button type="button" data-action="step-protocol-port" data-step="1" aria-label="增大端口号">+</button>
              </div>
            </fieldset>
          </div>`;
        }).join("")}</div>
      </section>
      <section class="settings-card addresses-card">
        <h2 class="share-card-title">一键复制连接地址</h2>
        <div class="address-list">
          ${addresses.map((address) => `<div class="address-row"><span class="address-type">${escapeHtml(address.type)}</span><code title="${escapeHtml(address.value)}">${escapeHtml(address.value)}</code><button type="button" class="button button-compact" data-action="copy-address" data-value="${escapeHtml(address.value)}">复制</button></div>`).join("")}
        </div>
      </section>
    </form>
    </div>
  </section>`;
}
