function escapeHtml(text) {
  return String(text ?? "").replace(/[&<>"']/g, (char) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[char]);
}

const protocolMeta = [
  { id: "http", name: "HTTP", description: "通过浏览器访问共享文件夹", insecure: true },
  { id: "webdav", name: "WebDAV", description: "连接访达、资源管理器或影视库 App", insecure: true },
  { id: "sftp", name: "SFTP", description: "使用 FileZilla、WinSCP 等客户端连接", insecure: false },
];

const protocolStates = {
  running: { label: "运行中", className: "state-running" },
  error: { label: "出错", className: "state-error" },
  stopped: { label: "已停止", className: "state-stopped" },
};

export function renderMyShare({ shareEnabled, config }) {
  const protocols = config?.protocols || {};
  const hasPassword = Boolean(config?.hasPassword);
  const addresses = Array.isArray(config?.addresses) ? config.addresses : [];
  const passwordHint = hasPassword ? "已设置密码；留空表示保持不变" : "至少 8 位；所有协议共用同一组账号";
  const shareError = String(config?.shareError || "");
  const peerPort = Number(config?.peerPort) || 45200;

  return `<section class="settings-page myshare-page">
    <header class="page-header"><div><div class="eyebrow">本机共享</div><h1>我的共享</h1><p>管理本机文件夹与访问方式</p></div>
      <label class="switch-row share-master"><span class="switch-label">${shareEnabled ? "共享已开启" : "共享已关闭"}</span><input class="switch-input" type="checkbox" data-action="toggle-share" ${shareEnabled ? "checked" : ""}><span class="switch-ui switch-ui-live"></span></label>
    </header>
    ${shareError ? `<div class="share-alert" role="alert"><span class="share-alert-icon">!</span><div><b>共享未能正常运行</b><p>${escapeHtml(shareError)}</p></div></div>` : ""}
    <form id="share-form" class="settings-form" onsubmit="return false">
      <input type="hidden" name="peerPort" value="${peerPort}">
      <section class="settings-card">
        <div class="card-title-row"><div><h2>基本信息</h2><p>设备连接时将显示这些信息</p></div><span class="card-mark">设备通道端口 ${peerPort}</span></div>
        <div class="form-grid">
          <label class="field"><span>设备名称</span><input class="input" name="deviceName" value="${escapeHtml(config?.deviceName || "")}" maxlength="40" placeholder="1–40 个字符"></label>
          <div class="field"><span>共享文件夹</span><div class="path-control"><input class="input" name="sharePath" value="${escapeHtml(config?.sharePath || "")}" placeholder="尚未选择文件夹" readonly><button type="button" class="button" data-action="choose-share-folder">选择文件夹</button></div></div>
          <label class="field"><span>用户名</span><input class="input" name="username" value="${escapeHtml(config?.username || "")}" autocomplete="username" maxlength="64"></label>
          <label class="field"><span>密码</span><div class="password-control"><input class="input" id="share-password" name="password" type="password" value="" autocomplete="new-password" placeholder="${hasPassword ? "已设置，留空保持不变" : "至少 8 位"}"><button type="button" class="button button-compact text-button" data-action="toggle-password">显示</button></div><small>${passwordHint}</small></label>
        </div>
      </section>
      <section class="protocol-section">
        <div class="section-heading"><div><h2>访问协议</h2><p>为其他设备或应用选择连接方式</p></div><span class="section-caption">可同时启用多个协议</span></div>
        <div class="protocol-grid">${protocolMeta.map((meta) => {
          const protocol = protocols[meta.id] || { enabled: false, port: 0, status: "stopped" };
          const state = protocolStates[protocol.status] || protocolStates.stopped;
          const reason = protocol.status === "error" ? String(protocol.reason || "") : "";
          return `<article class="protocol-card${reason ? " has-error" : ""}">
          <div class="protocol-top"><label class="checkbox-label"><input type="checkbox" name="${meta.id}Enabled" ${protocol.enabled ? "checked" : ""}><span class="checkmark"></span></label><div class="protocol-title"><h3>${meta.name}</h3><span>${meta.description}</span></div><span class="state-pill ${state.className}"${reason ? ` title="${escapeHtml(reason)}"` : ""}><i></i>${state.label}</span></div>
          <div class="protocol-bottom"><label class="port-field"><span>端口</span><input class="input input-compact" name="${meta.id}Port" type="number" min="1024" max="65535" value="${Number(protocol.port) || ""}"></label>
            ${meta.insecure ? '<div class="security-note"><span>ⓘ</span> 未加密，仅建议在家庭或可信网络使用</div>' : ""}
          </div>
          ${reason ? `<div class="protocol-error">${escapeHtml(reason)}</div>` : ""}
          ${meta.id === "webdav" ? '<div class="protocol-note">Windows 资源管理器映射时，单个文件默认最大 50 MB，大文件建议用 InnerShare 或 SFTP 传输。</div>' : ""}
        </article>`;
        }).join("")}</div>
      </section>
      <section class="settings-card addresses-card">
        <div class="card-title-row"><div><h2>连接地址</h2><p>在同一局域网内使用以下地址访问</p></div><span class="address-live"><i></i>本机地址</span></div>
        <div class="address-list">
          ${addresses.length ? addresses.map((address) => `<div class="address-row"><span class="address-type">${escapeHtml(address.type)}</span><code title="${escapeHtml(address.value)}">${escapeHtml(address.value)}</code><button type="button" class="button button-compact" data-action="copy-address" data-value="${escapeHtml(address.value)}">复制</button></div>`).join("") : '<div class="address-empty">启用访问协议后，将在这里显示本机的局域网连接地址。</div>'}
        </div>
      </section>
      <div class="form-actions"><span class="save-hint">设置仅保存在本机</span><button class="button button-primary" type="button" data-action="save-share">保存更改</button></div>
    </form>
  </section>`;
}
