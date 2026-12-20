# InnerShare

[English](README.md) | [简体中文](README.zh-CN.md)

InnerShare is a desktop app built with Wails v3, Go, and vanilla JavaScript (Vite). It shares a folder on your local network, discovers other InnerShare devices automatically, and lets you browse and transfer files between them.

Current version: 1.0.3.

## Features

- Share one folder from your computer and discover other InnerShare devices on the same network automatically (via mDNS).
- Browse, upload, download, rename, create, and delete files and folders.
- Preview images (including HEIC), PDF, txt, and md files.
- Redesigned interface (new in 1.0.3) with a consistent light and dark theme, fixed page headers, card-based layouts, and unified dialogs.
- Refresh button and a "More" menu (New Folder, Rename, Transfer History) on the device share page (new in 1.0.3).
- Ignore `.DS_Store` and `._` files option in Settings (new in 1.0.3, on by default): ignores these macOS files when browsing, uploading, and downloading.
- Show the IP address of each device in the device list (new in 1.0.1).
- Quick upload from a floating window (new in 1.0.1): when you drag files or folders in Finder on macOS or File Explorer on Windows, a floating window appears around the screen with your connected devices. Drop files onto a device's card to upload them to the root of that device's shared folder. You can turn this on or off in Settings and choose where the window appears (top or bottom center, or any of the four corners).
- Optional HTTP, WebDAV, and SFTP access for third-party software.
- Runs in the system tray or menu bar, with optional launch at login and sleep prevention. The Windows tray icon now uses the official app icon (1.0.1).
- The interface is available in Simplified Chinese and English. Dark mode now uses neutral colors, with a pure black background and title bar (1.0.1).

## Development Requirements

- Go 1.26 or later
- Node.js LTS and npm
- Wails CLI v3

## Run in Development

From the project root, run:

```sh
wails3 dev
```

Development mode supports recompiling the Go backend and hot-reloading the frontend.

## Build

Application identifier: `com.innershare.app`. The version is maintained in `build/config.yml`.

macOS universal build (Apple silicon + Intel, ad-hoc signed):

```sh
wails3 task darwin:package:universal
```

The output is `bin/innershare.app`. You can copy it to `InnerShare.app` before distributing it.

Windows 64-bit installer (cross-compiled on macOS; requires `makensis`):

```sh
wails3 task windows:package ARCH=amd64 INSTALL_SCOPE=user
```

The installer is written to `bin/InnerShare-amd64-installer.exe`. It installs to the current user's directory and does not require administrator rights. It checks for and installs WebView2, creates desktop and Start menu shortcuts, and lets you choose whether to keep user settings when uninstalling.

## Distribution

This repository does not include compiled installers. Future installers and release notes will be published on the GitHub Releases page. For installation steps and how to handle macOS Gatekeeper, Windows SmartScreen, and firewall prompts, see `dist/README-安装说明.txt`. That file is the installation guide, written in Chinese.

Windows 10/11 requires the Microsoft Edge WebView2 Runtime (usually already included on recent systems). The installer detects it and guides you through installing it if it is missing. If it is still missing at startup, the app shows a native dialog instead of quitting silently.

## Simulate Two Devices on One Computer

Use `--config-dir` to give the second instance a separate configuration directory, then set a different device channel port for it in the interface:

```sh
./bin/innershare --config-dir "$HOME/Library/Application Support/InnerShare-sim-A"
./bin/innershare --config-dir "$HOME/Library/Application Support/InnerShare-sim-B"
```

Give each instance its own configuration directory, and set a different device channel port in the second instance.
