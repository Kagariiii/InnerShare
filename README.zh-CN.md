# InnerShare

[English](README.md) | [简体中文](README.zh-CN.md)

InnerShare 是一个使用 Wails v3、Go 和原生 JavaScript（Vite）构建的桌面应用：在同一局域网内共享一个文件夹，自动发现其他 InnerShare 设备并浏览、传输文件。

当前版本 1.0.3。

## 主要功能

- 共享本机一个文件夹，通过 mDNS 自动发现局域网内的其他 InnerShare 设备。
- 浏览、上传、下载、重命名、新建和删除文件与文件夹。
- 预览图片（含 HEIC）、PDF、txt 和 md 文件。
- 界面改版（1.0.3 新增）：统一浅色和深色主题、固定页头、卡片式布局和弹窗样式。
- 设备共享页新增刷新按钮和“更多”菜单（新建文件夹、重命名、传输记录）（1.0.3 新增）。
- 设置中新增忽略 `.DS_Store` 和 `._` 文件的开关（1.0.3 新增，默认开启）：浏览、上传和下载时忽略这些 macOS 生成的文件。
- 设备列表显示对方的 IP 地址（1.0.1 新增）。
- 悬浮窗快速上传（1.0.1 新增）：在 macOS 的 Finder 或 Windows 的资源管理器中拖动文件或文件夹时，屏幕周围会出现悬浮窗，显示已连接的共享设备。把文件拖到某个设备的卡片上，即可上传到该设备共享文件夹的根目录。可在设置中开关该功能，并选择悬浮窗位置（屏幕上方或下方中央，或四个角）。
- 可选的 HTTP、WebDAV、SFTP 协议，供第三方软件访问共享文件夹。
- 常驻系统托盘或状态栏，支持开机自启和防睡眠。Windows 托盘图标已更新为正式图标（1.0.1）。
- 界面支持简体中文和英文。深色模式改为中性色，背景和标题栏为纯黑色（1.0.1）。

## 开发环境

- Go 1.26 或更高版本
- Node.js LTS 和 npm
- Wails CLI v3

## 运行开发版

在项目根目录执行：

```sh
wails3 dev
```

开发模式支持 Go 后端重编译和前端热更新。

## 构建

应用标识符：`com.innershare.app`，版本在 `build/config.yml` 中维护。

macOS 通用版（Apple 芯片 + Intel，已做 ad-hoc 签名）：

```sh
wails3 task darwin:package:universal
```

产物为 `bin/innershare.app`，可复制为 `InnerShare.app` 后分发。

Windows 64 位安装包（在 macOS 交叉编译，需要 `makensis`）：

```sh
wails3 task windows:package ARCH=amd64 INSTALL_SCOPE=user
```

安装包输出到 `bin/InnerShare-amd64-installer.exe`。安装到当前用户目录，
不需要管理员权限，包含 WebView2 检测与安装、桌面/开始菜单快捷方式，
卸载时可选择是否保留用户配置。

## 分发包

代码仓库不包含已编译的安装包。后续发布的安装包和版本说明会放在
GitHub Releases 页面；安装步骤、macOS Gatekeeper / Windows SmartScreen
与防火墙提示的处理方法见 `dist/README-安装说明.txt`。

Windows 10/11 需要 Microsoft Edge WebView2 Runtime（新版系统通常已自带）；
安装程序会检测并引导安装，缺少时程序也会弹出原生提示框，而不是静默退出。

## 同一台电脑模拟两台设备

使用 `--config-dir` 为第二个实例指定另一份配置目录，并在界面里给它设置不同的设备通道端口：

```sh
./bin/innershare --config-dir "$HOME/Library/Application Support/InnerShare-sim-A"
./bin/innershare --config-dir "$HOME/Library/Application Support/InnerShare-sim-B"
```

请为每个实例指定不同的配置目录，并在第二个实例中设置不同的设备通道端口。
