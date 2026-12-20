function escapeHtml(text) {
  return String(text ?? "").replace(/[&<>"']/g, (char) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[char]);
}

export function renderSettings({ settings, language = "zh-CN", languages = [] }) {
  const autoStart = Boolean(settings?.autoStart);
  const keepAwake = Boolean(settings?.keepAwake);
  const floatingEnabled = settings?.floatingEnabled !== false;
  const floatingPosition = settings?.floatingPosition || "top-center";
  const downloadDir = settings?.downloadDir || "";
  const version = settings?.version || "0.1.0";
  const languageOptions = languages.map(({ value, label }) => `<option value="${escapeHtml(value)}" ${language === value ? "selected" : ""}>${escapeHtml(label)}</option>`).join("");
  const floatingPositions = [
    ["top-center", "屏幕上方中央"], ["bottom-center", "屏幕下方中央"],
    ["top-left", "左上角"], ["top-right", "右上角"],
    ["bottom-left", "左下角"], ["bottom-right", "右下角"],
  ].map(([value, label]) => `<option value="${value}" ${floatingPosition === value ? "selected" : ""}>${label}</option>`).join("");

  return `<section class="settings-page">
    <header class="page-header"><div><div class="eyebrow">偏好设置</div><h1>设置</h1><p>自定义 InnerShare 的运行方式</p></div></header>
    <form id="settings-form" onsubmit="return false">
      <section class="settings-card preferences-card">
        <div class="card-title-row"><div><h2>应用行为</h2><p>按你的使用习惯调整应用设置</p></div><span class="card-mark">01</span></div>
        <label class="preference-row"><span class="preference-icon">↗</span><span class="preference-copy"><strong>开机自动启动</strong><small>登录电脑后自动在后台运行</small></span><input class="switch-input" name="autoStart" type="checkbox" ${autoStart ? "checked" : ""}><span class="switch-ui"></span></label>
        <label class="preference-row"><span class="preference-icon">☾</span><span class="preference-copy"><strong>共享时阻止电脑睡眠</strong><small>屏幕仍可关闭，共享期间电脑保持唤醒</small></span><input class="switch-input" name="keepAwake" type="checkbox" ${keepAwake ? "checked" : ""}><span class="switch-ui"></span></label>
        <label class="preference-row"><span class="preference-icon">⇧</span><span class="preference-copy"><strong>悬浮窗</strong><small>拖动文件时显示可上传的共享设备</small></span><input class="switch-input" name="floatingEnabled" type="checkbox" ${floatingEnabled ? "checked" : ""}><span class="switch-ui"></span></label>
        <div class="floating-settings-row">
          <label class="field"><span>悬浮窗位置</span><select name="floatingPosition" class="input language-select floating-control" ${floatingEnabled ? "" : "disabled"}>${floatingPositions}</select></label>
          <button type="button" class="button floating-control" data-action="preview-floating" ${floatingEnabled ? "" : "disabled"}>预览位置</button>
        </div>
        <label class="preference-row language-row"><span class="preference-icon">文</span><span class="preference-copy"><strong>语言</strong><small>选择应用显示语言</small></span><select name="language" class="input language-select">${languageOptions}</select></label>
      </section>
      <section class="settings-card download-card">
        <div class="card-title-row"><div><h2>文件与日志</h2><p>管理下载文件保存位置与诊断信息</p></div><span class="card-mark">02</span></div>
        <div class="field download-field"><span>下载位置</span><div class="path-control"><input class="input" name="downloadDir" value="${escapeHtml(downloadDir)}" readonly placeholder="尚未设置"><button type="button" class="button" data-action="change-download">更改</button></div></div>
        <div class="log-row"><div><strong>日志文件夹</strong><small>查看应用运行记录，帮助排查问题</small></div><button type="button" class="button" data-action="open-logs">打开日志文件夹 <span>↗</span></button></div>
      </section>
      <div class="form-actions"><span class="version-label">InnerShare <b>${escapeHtml(version)}</b></span><button class="button button-primary" type="button" data-action="save-settings">保存设置</button></div>
    </form>
  </section>`;
}
