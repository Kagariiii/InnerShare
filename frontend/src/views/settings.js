function escapeHtml(text) {
  return String(text ?? "").replace(/[&<>"']/g, (char) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[char]);
}

export function renderSettings({ settings, language = "zh-CN", languages = [] }) {
  const autoStart = Boolean(settings?.autoStart);
  const keepAwake = Boolean(settings?.keepAwake);
  const floatingEnabled = settings?.floatingEnabled !== false;
  const floatingPosition = settings?.floatingPosition || "top-center";
  const ignoreDSStore = settings?.ignoreDSStore !== false;
  const downloadDir = settings?.downloadDir || "";
  const version = settings?.version || "0.1.0";
  const languageOptions = languages.map(({ value, label }) => `<option value="${escapeHtml(value)}" ${language === value ? "selected" : ""}>${escapeHtml(label)}</option>`).join("");
  const floatingPositions = [
    ["top-center", "屏幕上方中央"], ["bottom-center", "屏幕下方中央"],
    ["top-left", "左上角"], ["top-right", "右上角"],
    ["bottom-left", "左下角"], ["bottom-right", "右下角"],
  ].map(([value, label]) => `<option value="${value}" ${floatingPosition === value ? "selected" : ""}>${label}</option>`).join("");

  return `<section class="settings-page">
    <header class="page-header settings-header"><h1>设置</h1><button class="button button-primary button-compact" type="button" data-action="save-settings">保存设置</button></header>
    <div class="page-scroll">
    <form id="settings-form" onsubmit="return false">
      <section class="settings-card preferences-card">
        <div class="card-title-row"><h2>应用行为</h2></div>
        <div class="preference-list">
          <label class="preference-row"><span class="preference-icon" aria-hidden="true">↗</span><span class="preference-copy"><strong>开机自动启动</strong><small>登录电脑后自动在后台运行</small></span><input class="switch-input" name="autoStart" type="checkbox" ${autoStart ? "checked" : ""}><span class="switch-ui"></span></label>
          <label class="preference-row"><span class="preference-icon" aria-hidden="true">☾</span><span class="preference-copy"><strong>共享时阻止电脑睡眠</strong><small>屏幕仍可关闭，共享期间电脑保持唤醒</small></span><input class="switch-input" name="keepAwake" type="checkbox" ${keepAwake ? "checked" : ""}><span class="switch-ui"></span></label>
          <label class="preference-row language-row"><span class="preference-icon" aria-hidden="true">文</span><span class="preference-copy"><strong>语言</strong><small>选择应用显示语言</small></span><select name="language" class="input language-select" aria-label="语言">${languageOptions}</select></label>
        </div>
      </section>
      <section class="settings-card floating-card">
        <div class="card-title-row"><h2>悬浮窗</h2></div>
        <div class="preference-list">
          <label class="preference-row"><span class="preference-icon" aria-hidden="true">⇧</span><span class="preference-copy"><strong>悬浮窗</strong><small>拖动文件时显示可上传的共享设备</small></span><input class="switch-input" name="floatingEnabled" type="checkbox" ${floatingEnabled ? "checked" : ""}><span class="switch-ui"></span></label>
          <div class="preference-row">
            <span class="preference-icon" aria-hidden="true">◎</span>
            <label class="preference-copy" for="floating-position"><strong>悬浮窗位置</strong><small>选择悬浮窗在屏幕上的位置</small></label>
            <div class="preference-control">
              <select id="floating-position" name="floatingPosition" class="input language-select floating-control" ${floatingEnabled ? "" : "disabled"}>${floatingPositions}</select>
              <button type="button" class="button floating-control" data-action="preview-floating" ${floatingEnabled ? "" : "disabled"}>预览位置</button>
            </div>
          </div>
        </div>
      </section>
      <section class="settings-card download-card">
        <div class="card-title-row"><h2>文件与日志</h2></div>
        <div class="preference-list">
          <label class="preference-row"><span class="preference-icon" aria-hidden="true">⊘</span><span class="preference-copy"><strong>忽略 .DS_Store 和 ._ 文件</strong><small>开启后不显示、不上传、不下载 macOS 生成的 .DS_Store 和 ._ 开头的文件</small></span><input class="switch-input" name="ignoreDSStore" type="checkbox" ${ignoreDSStore ? "checked" : ""}><span class="switch-ui"></span></label>
          <div class="preference-row">
            <span class="preference-icon" aria-hidden="true">↓</span>
            <label class="preference-copy" for="download-dir"><strong>下载位置</strong><small>下载的文件会保存到这里</small></label>
            <div class="preference-control path-control download-control">
              <input id="download-dir" class="input" name="downloadDir" value="${escapeHtml(downloadDir)}" readonly placeholder="尚未设置">
              <button type="button" class="button" data-action="change-download">更改</button>
            </div>
          </div>
          <div class="preference-row">
            <span class="preference-icon" aria-hidden="true">≡</span>
            <span class="preference-copy"><strong>日志文件夹</strong><small>查看应用运行记录，帮助排查问题</small></span>
            <button type="button" class="button" data-action="open-logs">打开日志文件夹 <span aria-hidden="true">↗</span></button>
          </div>
        </div>
      </section>
      <span class="version-label">InnerShare <b>${escapeHtml(version)}</b></span>
    </form>
    </div>
  </section>`;
}
