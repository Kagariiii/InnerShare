# InnerShare 项目说明

局域网文件夹共享桌面应用，支持 macOS 和 Windows。功能：共享本机一个文件夹；通过 mDNS 自动发现其他 InnerShare 设备，浏览、上传、下载、重命名、新建、删除，预览图片（含 HEIC）、PDF、txt、md；可选 HTTP、WebDAV、SFTP 协议供第三方软件使用；常驻托盘或状态栏，支持开机自启和防睡眠。界面支持简体中文与英文。当前版本 1.0.3，新增界面改版（浅色/深色主题、固定页头、卡片与弹窗）、设备共享页刷新按钮和“更多”菜单、忽略 `.DS_Store` 和 `._` 文件设置；1.0.3 新增功能待手动验收。

技术栈：Wails v3、Go 1.26+、原生 JavaScript + Vite（不用框架）。

## Agent 工作方式

- 先根据下面的模块表直接定位文件，只读需要改的部分，不要通读整个项目。
- 只做需求要求的最小改动，不重构，不顺手加功能。
- 完成后只报告改了哪些文件、测试结果和需要用户手动确认的事项，不要输出整段代码。
- 新增、删除、改名了模块（`internal/` 下的包，或 `frontend/src/` 下的文件），或者改变了某个模块的职责，要同步更新下面的模块表，每个模块一行。只改模块内部代码时不用动模块表。
- 新增必须遵守的约定，或者修好一个以后容易再犯的问题时，在“必须遵守的规则”或“容易踩的坑”里补一行。本文件保持精简，总长度不超过 10 KB。

## 常用命令

- 开发运行：`wails3 dev`
- 测试：`go test ./internal/<包名>/...`，只跑受影响的包；改动较大时再跑 `go test ./...` 和 `go vet ./...`
- 构建：`wails3 build`，产物在 `bin/`，构建时会重新生成 `frontend/bindings/`
- 单机模拟两台设备：`./bin/innershare --config-dir <另一份配置目录>`，在界面里给它换一个设备通道端口
- 打包：macOS 用 `wails3 task darwin:package:universal`；Windows 用 `wails3 task windows:package ARCH=amd64 INSTALL_SCOPE=user`（需要 makensis）。正式产物复制到 `dist/`，并更新 `dist/SHA256SUMS.txt`。

## 模块表

| 位置 | 职责 |
|---|---|
| `main.go` | 应用入口：主/悬浮窗、托盘菜单、单实例、`--hidden`、`--config-dir`，以及拖动检测回调接线 |
| `internal/app/` | 暴露给前端的 Wails 方法：`service.go` 总入口，`share.go` 共享开关，`peers.go` 远程设备，`transfers.go` 传输，`preview.go` 预览，`floating.go` 悬浮窗与上传转发 |
| `internal/config` | 配置文件 `config.json` 的读写和默认值，保存时原子写入 |
| `internal/floating` | 创建无焦点透明悬浮窗，并按鼠标所在屏幕和配置位置定位 |
| `internal/dragwatch` | 外部文件拖动检测接口。darwin：`dragwatch_darwin.go`（cgo）+ `dragwatch_darwin.m`，用 NSEvent 全局/本地鼠标监听 + 拖动剪贴板 changeCount，前台为 Finder 时才报告开始。windows：`dragwatch_windows.go` 用 WH_MOUSE_LL 低级鼠标钩子（专用线程 LockOSThread + GetMessage），`explorer_windows.go` 判断左键按在资源管理器（CabinetWClass / Progman / WorkerW）客户区且移动超过系统拖动阈值才报告开始，松开报告结束；其他平台为空实现。开关由 `main.go` 的 `setDragWatch` 启停 |
| `internal/auth` | 密码哈希（bcrypt 和 Digest HA1）、`auth.Authenticate` 和失败锁定 |
| `internal/fsguard` | 共享文件夹内所有文件操作的唯一入口：路径越界保护、文件名规则（含忽略 `.DS_Store` 和 `._` 文件的判断）、`.part` 临时文件 |
| `internal/peer` | 设备通道（HTTPS，端口 45200）：`server.go` 服务端接口，`client.go` 客户端和证书指纹校验，`tls.go` 自签名证书 |
| `internal/discovery` | mDNS（`_innershare._tcp`）广播与搜索，在线状态以每 30 秒探测 `/api/info` 为主 |
| `internal/transfer` | 传输队列：最多 3 个并发，支持进度、取消、断点续传 |
| `internal/preview` | 预览数据：图片与 PDF 转 data URL，文本按 UTF-8 / GB18030 识别编码，执行大小限制 |
| `internal/protocols/` | `manager.go` 负责启停各协议；`httpshare` 浏览器页面，`webdavshare` WebDAV（Digest + Basic），`sftpshare` SFTP（ed25519、ECDSA、RSA 三种主机密钥） |
| `internal/privatenet` | 只接受局域网私有地址来源的连接，所有监听都要用它包装 |
| `internal/supervise` | 后台 goroutine 的 panic 保护和自动重启 |
| `internal/autostart`、`keepawake`、`netwatch` | 开机自启（LaunchAgent / 注册表 Run 项）、防睡眠（caffeinate / SetThreadExecutionState）、IP 变化后重新广播 |
| `internal/logx`、`buildinfo` | 日志轮转；区分开发版和正式版构建 |
| `frontend/src/api.js` | 前端调用 Go 和监听事件的唯一封装层，包含悬浮窗设备、预览与拖放上传接口 |
| `frontend/src/i18n.js` | 首次启动语言检测、语言偏好保存和界面翻译，含悬浮窗词条 |
| `frontend/src/main.js` | 主窗口状态与交互：路由、文件操作、刷新与“更多”菜单、忽略文件过滤、悬浮窗上传转发 |
| `frontend/src/views/` | `devices.js` 左侧栏，`browser.js` 文件浏览器（含刷新和“更多”），`myshare.js` 我的共享，`settings.js` 设置（含悬浮窗、忽略 `.DS_Store`） |
| `frontend/src/components/` | `dialog.js` 弹窗，`preview.js` 预览，`transfers.js` 传输面板 |
| `frontend/src/floating.js`、`frontend/floating.html` | 悬浮窗独立页面：设备卡片、每卡片原生文件拖放接管与上传状态 |
| `frontend/src/styles/` | `theme.css` 深浅色、字体、间距及圆角变量，`app.css` 主界面布局及公共组件样式，`floating.css` 悬浮窗布局 |
| `frontend/vite.config.js` | Vite 多页面构建（主窗口和悬浮窗） |
| `build/` | 打包配置：`config.yml` 版本号，`darwin/Info.plist`，`windows/` NSIS 安装包 |

## 必须遵守的规则

- 任何协议的文件访问都必须经过 `fsguard`，不能直接用 `os` 操作共享目录。
- 认证一律调用 `auth.Authenticate`，所有协议共用一套失败锁定计数。
- 新增网络监听必须用 `privatenet` 包装；新增后台 goroutine 用 `supervise` 启动。
- 明文密码不能写入配置文件或日志，日志也不能记录 Authorization 头。记住的远程设备密码存在系统钥匙串，用 go-keyring 读写。
- 前端只通过 `api.js` 调用后端，不要手改 `frontend/bindings/`。
- Markdown 渲染结果必须经过 DOMPurify 清理；HTTP 页面输出必须做 HTML 转义。
- 文件名规则以 Windows 的限制为准，前端和后端都要校验。
- 新增任何文件操作都不能在共享文件夹里留下文件，`.part` 上传临时文件除外。

## 容易踩的坑

- 关闭共享后，设备通道仍保留 `/api/info`（带 `shareEnabled` 字段），不会释放端口。
- 文件拖放：前端接管了 `window._wails.handlePlatformFileDrop`，可放置区域要带 `data-file-drop-target` 属性。不要依赖 `WindowFilesDropped` 事件自动广播到前端。
- 多窗口文件拖放：每个启用 `EnableFileDrop` 的 Wails 窗口都必须由自己的页面接管 `handlePlatformFileDrop`；悬浮窗卡片还要校验 `data-file-drop-target` 命中的设备 ID，不能把路径广播给主窗口的当前目录上传逻辑。
- macOS 隐藏了原生标题栏，窗口靠 `#titlebar-drag` 元素（CSS 变量 `--wails-draggable: drag`）拖动，改顶部布局时不要遮挡或删掉它。
- macOS 应用图标只用 `build/darwin/icons.icns`，不要恢复 `Assets.car` 和 `CFBundleIconName`。
- Windows 托盘图标：`assets/tray/tray-win-on.ico`（开启）是正式图标原色，`tray-win.ico`（关闭）是它的灰色版；两者的 16/20px 是按像素网格单独画的简化版，重新生成时不要直接拿大图缩小，否则小尺寸会糊成一团。
- 浏览器访问 WebDAV 根地址时，会返回一个中文说明页，这是正常行为。
- 开发环境只有一台 Mac，没有 Windows 实机。涉及 Windows 的改动要提醒用户在 Windows 上手动验证。
- 根目录的 `com.innershare.app` 是早期遗留文件，不要动。
- macOS 拖动检测：NSEvent 监听回调在主线程，只能往 channel 里放事件编号，不能做耗时操作；安装和移除监听要用主线程（`dispatch_sync`）。cgo 的 `//export` 函数只能放在 `.go` 文件里，该文件的前言只能声明 C 函数，C 实现放在 `.m` 文件。
- macOS 拖动检测用的 `dragwatch_darwin.go` 的 `Run` 持有全局互斥锁，开关快速切换时新一套监听会等旧的移除完才安装，不要去掉这把锁。
- 悬浮窗的隐藏完全依赖拖动结束事件（鼠标松开）；松开事件若被拖放会话吞掉，窗口会一直停留。悬浮窗右上角有关闭按钮兜底，不要删掉。
- Windows 拖动检测：低级鼠标钩子回调必须立即返回，只做坐标比较和非阻塞投递；窗口、进程判断放到 `Run` 的 goroutine；回调必须调用 `CallNextHookEx`。`syscall.NewCallback` 每次都占用全局回调槽，只能在 `sync.Once` 里创建一次。
- Windows 拖动检测：传给 user32 的指针要用包级变量或 x/sys 的封装函数，不要用栈上变量的地址（`uintptr(unsafe.Pointer(&x))`），栈增长后地址会失效。
- Wails 的 `Windows.ExStyle` 会整体替换扩展样式，悬浮窗的 `WS_EX_TOPMOST` 必须写在 `floating/window.go` 的 ExStyle 里，否则置顶丢失。
- `wails3 build` 报 `build output "bin/innershare" already exists and is not an object file` 时，是 `bin/` 里残留的 universal 产物，删掉 `bin/innershare` 再构建即可。
- 忽略 `.DS_Store` 和 `._` 开头的文件只在客户端过滤，删除文件夹时仍要删除其中的这些文件。
