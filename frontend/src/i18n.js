const LANGUAGE_STORAGE_KEY = "innershare.language";

// Keep UI strings here so additional supported locales can be added without
// changing the language-selection and persistence behavior.
const translations = {
  "en": {
    "本机共享": "Local sharing",
    "管理本机文件夹与访问方式": "Manage local folders and access",
    "共享未能正常运行": "Sharing is not working",
    "基本信息": "Basic information",
    "设备连接时将显示这些信息": "This information is shown when connecting",
    "设备通道端口 ": "Device channel port ",
    "设备名称": "Device name",
    "1–40 个字符": "1–40 characters",
    "尚未选择文件夹": "No folder selected",
    "选择文件夹": "Choose folder",
    "已设置密码；留空表示保持不变": "Password set. Leave blank to keep it unchanged.",
    "至少 8 位；所有协议共用同一组账号": "At least 8 characters. All protocols use the same credentials.",
    "访问协议": "Access protocols",
    "为其他设备或应用选择连接方式": "Choose how other devices or apps connect",
    "可同时启用多个协议": "Multiple protocols can be enabled",
    "运行中": "Running",
    "出错": "Error",
    "已停止": "Stopped",
    "通过浏览器访问共享文件夹": "Access the shared folder in a browser",
    "连接访达、资源管理器或影视库 App": "Connect Finder, File Explorer, or media apps",
    "使用 FileZilla、WinSCP 等客户端连接": "Connect with clients such as FileZilla or WinSCP",
    "保存更改": "Save changes",
    "设备已离线，当前显示的是上次加载的内容。": "Device is offline. Showing the contents from the last refresh.",
    "正在传输": "Transferring",
    "全部传输已结束": "All transfers complete",
    "暂无传输任务": "No transfer tasks",
    "已取消": "Canceled",
    "等待传输": "Waiting",
    "隐藏面板": "Hide panel",
    "已设置密码，留空保持不变": "Password set. Leave blank to keep unchanged.",
    "用户名": "Username",
    "密码": "Password",
    "端口": "Port",
    "连接到「": "Connect to “",
    "请输入这台设备的共享账号。": "Enter the shared account for this device.",
    "输入访问密码": "Enter the access password",
    "删除所选项目？": "Delete selected items?",
    "删除后无法恢复": "This action cannot be undone",
    "发现同名文件": "File name conflict",
    "已存在于当前文件夹。请选择如何处理：": " already exists in this folder. Choose what to do:",
    "对剩余文件都这样处理": "Apply this to the remaining files",
    "跳过": "Skip",
    "保留两者": "Keep both",
    "覆盖": "Replace",
    "安全证书发生变化": "Security certificate changed",
    "这台设备的安全证书发生了变化，可能是对方重装了 InnerShare，也可能有人冒充。是否继续信任？": "This device's certificate changed. The other person may have reinstalled InnerShare, or someone may be impersonating it. Trust it anyway?",
    "取消连接": "Cancel connection",
    "继续信任": "Trust anyway",
    "选择设备操作。": "Choose an action for this device.",
    "模拟证书变化": "Simulate certificate change",
    "↓ 下载": "↓ Download",
    "关闭": "Close",
    "等 ": "and ",
    "已下载“": "Downloaded “",
    "已连接到": "Connected to",
    "文件夹": "Folder",
    "未知错误": "Unknown error",
    "我的共享": "My Share",
    "共享已开启": "Sharing is on",
    "共享已关闭": "Sharing is off",
    "附近的设备": "Nearby devices",
    "已发现 ": "Found ",
    " 台": " devices",
    " 台设备": " devices",
    "搜索中": "Searching",
    "在线": "Online",
    "离线": "Offline",
    " · 手动": " · Manual",
    "更多操作": "More actions",
    "手动添加设备": "Add device manually",
    "设置": "Settings",
    "主导航": "Main navigation",
    "局域网设备自动发现": "Devices are discovered on your local network",
    "版本 ": "Version ",
    "欢迎使用 InnerShare": "Welcome to InnerShare",
    "从左侧选择一台附近的设备，开始浏览共享文件。": "Choose a nearby device on the left to browse its shared files.",
    "连接 ": "Connect to ",
    "正在搜索局域网内的设备…": "Searching for devices on your local network…",
    "设备已离线": "Device is offline",
    "在访达中显示": "Show in Finder",
    "在资源管理器中显示": "Show in File Explorer",
    "知道了": "OK",
    "连接设备": "Connect",
    "断开连接": "Disconnect",
    "移除设备": "Remove device",
    "已断开连接": "Disconnected",
    "将从列表中移除“": "“",
    "”。之后仍可重新手动添加。": "” will be removed from the list. You can add it again later.",
    "移除手动设备": "Remove manual device",
    "移除": "Remove",
    "名称不能为空": "Name cannot be empty",
    "名称不能是 . 或 ..": "Name cannot be . or ..",
    "名称不能超过 255 个字节": "Name cannot exceed 255 bytes",
    "名称不能包含控制字符": "Name cannot contain control characters",
    "名称不能包含 / \\\\ : * ? \" < > |": "Name cannot contain / \\\\ : * ? \" < > |",
    "名称不能以空格或句点结尾": "Name cannot end with a space or period",
    "该名称是 Windows 保留名称": "This name is reserved by Windows",
    "已更新信任的设备证书": "Trusted device certificate updated",
    "已更新信任的设备证书，请重新操作": "Trusted device certificate updated. Please try again.",
    "操作失败": "Operation failed",
    "请先打开一台设备的文件夹，再拖入文件": "Open a device folder before dropping files",
    "请先打开一台设备的文件夹": "Open a device folder first",
    "（共 ": " (",
    " 项）": " items)",
    "无法上传：": " could not be uploaded: ",
    "没有需要上传的文件": "No files to upload",
    "已开始上传 ": "Started uploading ",
    " 个文件": " files",
    "已创建空文件夹": "Empty folder created",
    "已下载空文件夹": "Empty folder downloaded",
    "已开始下载 ": "Started downloading ",
    " 项": " items",
    "已开始下载“": "Started downloading “",
    "”": "”",
    "新建文件夹": "New folder",
    "输入新文件夹的名称": "Enter a name for the new folder",
    "文件夹名称": "Folder name",
    "已新建文件夹“": "Created folder “",
    "重命名": "Rename",
    "为“": "Enter a new name for “",
    "”输入新名称": "”",
    "新名称": "New name",
    "已重命名为“": "Renamed to “",
    "已删除 ": "Deleted ",
    "预览": "Preview",
    "下载": "Download",
    "删除": "Delete",
    "刷新": "Refresh",
    "已刷新": "Refreshed",
    "输入设备 IP 地址，可选端口（默认 45200）": "Enter the device IP address, with an optional port (default 45200)",
    "192.168.1.20 或 192.168.1.20:45200": "192.168.1.20 or 192.168.1.20:45200",
    "已添加设备：": "Device added: ",
    "已选择共享文件夹，保存后生效": "Shared folder selected. Save to apply.",
    "连接地址已复制": "Address copied",
    "连接地址：": "Address: ",
    "显示": "Show",
    "隐藏": "Hide",
    "共享设置已保存": "Share settings saved",
    "设置已保存": "Settings saved",
    "悬浮窗": "Floating window",
    "拖动文件时显示可上传的共享设备": "Show accessible shared devices while dragging files",
    "悬浮窗位置": "Floating window position",
    "预览位置": "Preview position",
    "屏幕上方中央": "Top center",
    "屏幕下方中央": "Bottom center",
    "左上角": "Top left",
    "右上角": "Top right",
    "左下角": "Bottom left",
    "右下角": "Bottom right",
    "暂无可用设备": "No available devices",
    "正在加入上传…": "Preparing upload…",
    "已加入上传": "Added to uploads",
    "上传失败": "Upload failed",
    "悬浮窗功能已关闭": "The floating window is disabled",
    "悬浮窗尚未就绪": "The floating window is not ready",
    "目标设备当前无法访问，请先连接设备或保存访问密码": "This device is not currently accessible. Connect to it or save its password first.",
    "没有可上传的文件": "No files to upload",
    "已选择下载位置，保存后生效": "Download location selected. Save to apply.",
    "已打开日志文件夹": "Log folder opened",
    "请选择一个文件再预览": "Select a file to preview",
    "文件夹不能预览": "Folders cannot be previewed",
    "读取设置失败：": "Could not load settings: ",
    "配置文件已重置": "Configuration reset",
    "下载结束，": "Download finished: ",
    " 个文件失败": " file(s) failed",
    "下载已取消": "Download canceled",
    "下载完成，共 ": "Download complete: ",
    "上传结束，": "Upload finished: ",
    "上传已取消": "Upload canceled",
    "上传完成，共 ": "Upload complete: ",
    "文件": "File",
    "图片": "Image",
    "纯文本": "Plain text",
    "Markdown": "Markdown",
    "PDF": "PDF",
    "无法读取该文件": "Unable to read this file",
    "请输入访问密码": "Enter the access password",
    "此类型不支持预览，可以下载后打开": "Preview is not supported for this file type. Download it to open.",
    "图片暂不支持显示": "Image preview is unavailable",
    "用系统浏览器打开": "Open in system browser",
    "此链接无法在应用内打开": "This link cannot be opened in the app",
    "正在读取…": "Reading…",
    "文本编码": "Text encoding",
    "实际大小": "Actual size",
    "适应窗口": "Fit to window",
    "查看源文本": "View source",
    "查看渲染效果": "View rendered",
    "上一张（←）": "Previous (←)",
    "上一张图片": "Previous image",
    "下一张（→）": "Next (→)",
    "下一张图片": "Next image",
    "下载文件": "Download file",
    "关闭预览": "Close preview",
    "正在加载预览…": "Loading preview…",
    "无法预览": "Cannot preview",
    "文件过大，请下载后查看": "File is too large. Download it to view.",
    "暂不支持预览": "Preview not supported",
    "此系统不支持预览该格式": "This system cannot preview this format",
    "预览失败": "Preview failed",
    "偏好设置": "Preferences",
    "自定义 InnerShare 的运行方式": "Customize how InnerShare works",
    "应用行为": "App behavior",
    "按你的使用习惯调整应用设置": "Adjust the app to suit your preferences",
    "开机自动启动": "Launch at startup",
    "登录电脑后自动在后台运行": "Run in the background when you sign in",
    "共享时阻止电脑睡眠": "Prevent sleep while sharing",
    "屏幕仍可关闭，共享期间电脑保持唤醒": "The screen can turn off; the computer stays awake while sharing",
    "文件与日志": "Files and logs",
    "管理下载文件保存位置与诊断信息": "Manage downloads and diagnostic information",
    "下载位置": "Download location",
    "尚未设置": "Not set",
    "更改": "Change",
    "日志文件夹": "Log folder",
    "查看应用运行记录，帮助排查问题": "View app logs to help troubleshoot issues",
    "打开日志文件夹": "Open log folder",
    "语言": "Language",
    "选择应用显示语言": "Choose the app display language",
    "简体中文": "简体中文",
    "英文": "English",
    "保存设置": "Save settings",
    "远程设备": "Remote device",
    "传输记录": "Transfers",
    "返回上一级": "Go up",
    "上传文件": "Upload files",
    "上传文件夹": "Upload folder",
    "大小": "Size",
    "修改时间": "Modified",
    "名称": "Name",
    "松开即可上传到当前文件夹": "Drop files to upload them to this folder",
    "可以同时拖入多个文件或文件夹": "You can drop multiple files and folders",
    "这个文件夹是空的": "This folder is empty",
    "可以把文件拖到这里上传。": "Drop files here to upload them.",
    " 个项目": " items",
    "已选择 ": "Selected ",
    "按住 ⌘ / Ctrl 可多选": "Hold ⌘ / Ctrl to select multiple",
    "共享文件夹": "Shared folder",
    "正在传输 ": "Transferring ",
    " 项（": " (",
    " 个进行中）": " in progress)",
    "收起": "Collapse",
    "展开": "Expand",
    "收起传输面板": "Collapse transfers panel",
    "展开传输面板": "Expand transfers panel",
    "还没有传输任务。": "No transfer tasks yet.",
    "清除记录": "Clear history",
    "↓ 显示传输面板": "↓ Show transfers",
    "已完成 · ": "Completed · ",
    "取消": "Cancel",
    "重试": "Retry",
    "已设置，留空保持不变": "Set. Leave blank to keep unchanged.",
    "至少 8 位": "At least 8 characters",
    "未加密，仅建议在家庭或可信网络使用": "Unencrypted; use only on a trusted network",
    "Windows 资源管理器映射时，单个文件默认最大 50 MB，大文件建议用 InnerShare 或 SFTP 传输。": "When mapped in Windows File Explorer, files are limited to 50 MB. Use InnerShare or SFTP for larger files.",
    "连接地址": "Connection addresses",
    "在同一局域网内使用以下地址访问": "Use these addresses on the same local network",
    "本机地址": "Local addresses",
    "复制": "Copy",
    "启用访问协议后，将在这里显示本机的局域网连接地址。": "Local network addresses will appear here when an access protocol is enabled.",
    "设置仅保存在本机": "Settings are stored on this device",
    "共享文件夹是空的": "Shared folder is empty",
    "请确认": "Please confirm",
    "确定": "OK",
    "记住密码": "Remember password",
    " 已存在于当前文件夹。请选择如何处理：": " already exists in this folder. Choose what to do:",
    " 已完成": " completed",
  },
};

const languageNames = {
  "zh-CN": "简体中文",
  en: "English",
};

let currentLanguage = "zh-CN";
let observer = null;

function isSupportedLanguage(language) {
  return Boolean(languageNames[language]);
}

function detectSystemLanguage() {
  const preferred = navigator.languages?.length ? navigator.languages : [navigator.language];
  for (const candidate of preferred) {
    const code = String(candidate || "").toLowerCase();
    if (code.startsWith("zh")) return "zh-CN";
    const supported = Object.keys(languageNames).find((language) => code === language.toLowerCase() || code.startsWith(`${language.toLowerCase()}-`));
    if (supported) return supported;
  }
  return "en";
}

function translateString(value) {
  if (currentLanguage === "zh-CN" || !value) return value;
  const dictionary = translations[currentLanguage] || {};
  if (Object.hasOwn(dictionary, value)) return dictionary[value];
  // Exact matches handle labels. Longer phrase fragments handle interpolated
  // counts and messages without translating short words inside file names.
  const terms = Object.keys(dictionary)
    .filter((source) => source.length >= 3 || (source.length >= 2 && (/^\s/u.test(source) || source === "等 ")) || /^[\s\d…·（）↑↓⌘/＋]+$/.test(source))
    .sort((a, b) => b.length - a.length);
  let translated = value;
  for (const source of terms) {
    if (source) translated = translated.split(source).join(dictionary[source]);
  }
  return translated;
}

function shouldSkipText(node) {
  const element = node.parentElement;
  return Boolean(element?.closest(
    ".file-name, .peer-name, .preview-title-block h2, .preview-text-content, .preview-markdown-body, .dialog-message strong, .delete-list, input, textarea, code, pre, .file-size, .file-modified",
  ));
}

export function translateDOM(root = document.body) {
  if (!root || currentLanguage === "zh-CN") return;
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  const nodes = [];
  while (walker.nextNode()) nodes.push(walker.currentNode);
  for (const node of nodes) {
    if (shouldSkipText(node)) continue;
    const translated = translateString(node.nodeValue);
    if (translated !== node.nodeValue) node.nodeValue = translated;
  }

  const elements = root.querySelectorAll?.("[title], [aria-label], [placeholder]") || [];
  for (const element of elements) {
    if (element.matches(".peer-item, .file-name-cell")) continue;
    for (const attribute of ["title", "aria-label", "placeholder"]) {
      const value = element.getAttribute(attribute);
      if (value) element.setAttribute(attribute, translateString(value));
    }
  }
}

function observeDOM() {
  if (observer || typeof MutationObserver === "undefined") return;
  observer = new MutationObserver((records) => {
    for (const record of records) {
      if (record.type === "childList") {
        record.addedNodes.forEach((node) => {
          if (node.nodeType === Node.ELEMENT_NODE) translateDOM(node);
          else if (node.nodeType === Node.TEXT_NODE && !shouldSkipText(node)) {
            const translated = translateString(node.nodeValue);
            if (translated !== node.nodeValue) node.nodeValue = translated;
          }
        });
      } else if (record.type === "attributes" && record.target.nodeType === Node.ELEMENT_NODE) {
        const element = record.target;
        if (element.matches(".peer-item, .file-name-cell")) continue;
        const value = element.getAttribute(record.attributeName);
        const translated = translateString(value);
        if (value && translated !== value) element.setAttribute(record.attributeName, translated);
      }
    }
  });
  observer.observe(document.body, { childList: true, subtree: true, attributes: true, attributeFilter: ["title", "aria-label", "placeholder"] });
}

export function initializeLanguage() {
  let stored = "";
  try {
    stored = localStorage.getItem(LANGUAGE_STORAGE_KEY) || "";
  } catch {
    // The app can still use the system language when storage is unavailable.
  }
  currentLanguage = isSupportedLanguage(stored) ? stored : detectSystemLanguage();
  document.documentElement.lang = currentLanguage;
  observeDOM();
  translateDOM();
  return currentLanguage;
}

export function setLanguage(language) {
  if (!isSupportedLanguage(language)) return false;
  currentLanguage = language;
  document.documentElement.lang = language;
  try {
    localStorage.setItem(LANGUAGE_STORAGE_KEY, language);
  } catch {
    // Keep the selected language for this session even if persistence fails.
  }
  translateDOM();
  return true;
}

export function getLanguage() {
  return currentLanguage;
}

export function getLanguageOptions() {
  return Object.entries(languageNames).map(([value, label]) => ({ value, label }));
}
