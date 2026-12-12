package main

import (
	"context"
	"embed"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	appservice "com.innershare.app/internal/app"
	"com.innershare.app/internal/auth"
	"com.innershare.app/internal/config"
	"com.innershare.app/internal/dragwatch"
	"com.innershare.app/internal/floating"
	"com.innershare.app/internal/logx"
	"com.innershare.app/internal/supervise"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed assets/tray/tray-mac-template.png
var macTrayIcon []byte

//go:embed assets/tray/tray-mac-off-template.png
var macTrayOffIcon []byte

//go:embed assets/tray/tray-win.ico
var windowsTrayOffIcon []byte

//go:embed assets/tray/tray-win-on.ico
var windowsTrayIcon []byte

func main() {
	startHidden := hasHiddenArgument()

	store, err := openConfig()
	if err != nil {
		log.Fatalf("无法加载 InnerShare 配置：%v", err)
	}
	cfg := store.Snapshot()
	logger, err := logx.New(filepath.Join(store.Dir(), "logs"))
	if err != nil {
		log.Printf("无法初始化日志文件，将只输出到标准错误：%v", err)
		logger = nil
	}
	authService := auth.New(store)
	service := appservice.NewService(store, authService, logger)
	if logger != nil {
		logger.Infof("InnerShare %s 启动，配置目录：%s", appservice.Version, store.Dir())
	}

	var window *application.WebviewWindow
	var tray *application.SystemTray
	quitting := false

	// 拖动检测只在悬浮窗开关打开时运行；每次启动都会先取消旧的一套，再按需启动。
	var dragWatchMu sync.Mutex
	var cancelDragWatch context.CancelFunc
	setDragWatch := func(enabled bool) {
		dragWatchMu.Lock()
		defer dragWatchMu.Unlock()
		if cancelDragWatch != nil {
			cancelDragWatch()
			cancelDragWatch = nil
		}
		if !enabled {
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancelDragWatch = cancel
		supervise.Loop(logger, "外部文件拖动检测", supervise.DefaultRestartDelay, ctx.Done(), func() {
			err := dragwatch.New().Run(ctx, dragwatch.Callbacks{
				DragStarted: func() { service.ShowFloatingWindow() },
				DragEnded:   func() { service.HideFloatingWindowAfter(1500 * time.Millisecond) },
			})
			if err != nil && logger != nil {
				logger.Warnf("外部文件拖动检测停止：%v", err)
			}
		})
	}

	app := application.New(application.Options{
		Name:        "InnerShare",
		Description: "InnerShare 局域网文件夹共享工具",
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Services: []application.Service{
			application.NewService(service),
		},
		SingleInstance: &application.SingleInstanceOptions{
			// 以 deviceId 区分实例：同一份配置目录仍然只允许一个实例，
			// 不同的 --config-dir 可以在同一台电脑上模拟两台设备。
			// 只使用字母数字，避免 Windows 命名对象/窗口类名和 Linux D-Bus 的字符限制。
			UniqueID: "com.innershare.app.id" + strings.ReplaceAll(cfg.DeviceID, "-", ""),
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				showMainWindow(window)
			},
		},
		Mac: application.MacOptions{
			ActivationPolicy: application.ActivationPolicyAccessory,
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		Windows: application.WindowsOptions{
			DisableQuitOnLastWindowClosed: true,
		},
		OnShutdown: func() {
			setDragWatch(false)
			if tray != nil {
				tray.Destroy()
			}
			if logger != nil {
				_ = logger.Close()
			}
		},
	})

	// Windows 上没有 WebView2 Runtime 时 Wails 会静默退出；先给出明确提示。
	if !ensureWebView2(app) {
		const reason = "未检测到 Microsoft Edge WebView2 Runtime，无法创建窗口。请安装后重试。"
		log.Println(reason)
		if logger != nil {
			logger.Warnf("%s", reason)
			_ = logger.Close()
		}
		return
	}

	service.SetApp(app)

	// Windows 原生标题栏跟随系统深浅色。深色模式下标题栏改为纯黑，和窗口背景一致；
	// 浅色模式用 DWMWA_COLOR_DEFAULT 恢复系统默认配色，保持原样。
	// 颜色格式为 0x00BBGGRR。
	darkTitleBar := &application.WindowTheme{
		TitleBarColour:  windowColour(0x00000000),
		TitleTextColour: windowColour(0x00F2F2F2),
		BorderColour:    windowColour(0x00272727),
	}
	defaultLightTitleBar := &application.WindowTheme{
		TitleBarColour:  windowColour(0xFFFFFFFF),
		TitleTextColour: windowColour(0xFFFFFFFF),
		BorderColour:    windowColour(0xFFFFFFFF),
	}

	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:           "main",
		Title:          "InnerShare",
		Width:          1000,
		Height:         680,
		MinWidth:       800,
		MinHeight:      520,
		Hidden:         startHidden,
		URL:            "/",
		EnableFileDrop: true,
		Mac: application.MacWindow{
			TitleBar: application.MacTitleBarHiddenInsetUnified,
		},
		Windows: application.WindowsWindow{
			CustomTheme: application.ThemeSettings{
				DarkModeActive:    darkTitleBar,
				DarkModeInactive:  darkTitleBar,
				LightModeActive:   defaultLightTitleBar,
				LightModeInactive: defaultLightTitleBar,
			},
		},
	})
	service.SetMainWindow(window)
	floatingWindow := floating.NewWindow(app)
	service.SetFloatingWindow(floatingWindow)
	window.Center()
	// Wails v3 在 macOS/Windows 上把原生文件拖放交给 Go 侧事件；
	// JS 侧的 common:WindowFilesDropped 事件不会自动广播，因此这里转发给前端。
	window.OnWindowEvent(events.Common.WindowFilesDropped, func(event *application.WindowEvent) {
		files := event.Context().DroppedFiles()
		if len(files) > 0 {
			app.Event.Emit("files:dropped", files)
		}
	})
	window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		if !quitting {
			event.Cancel()
			window.Hide()
		}
	})

	service.SetFloatingWatch(setDragWatch)
	setDragWatch(cfg.FloatingEnabled)

	tray = app.SystemTray.New()
	if runtime.GOOS == "darwin" {
		tray.SetTemplateIcon(macTrayOffIcon)
	} else if runtime.GOOS == "windows" {
		tray.SetIcon(windowsTrayOffIcon)
	} else {
		tray.SetIcon(macTrayOffIcon)
	}
	if runtime.GOOS == "darwin" {
		tray.SetLabel("")
	} else {
		tray.SetTooltip("InnerShare")
	}

	menu := app.NewMenu()
	menu.Add("打开 InnerShare").OnClick(func(*application.Context) {
		showMainWindow(window)
	})
	shareMenuItem := menu.Add("共享：已关闭").OnClick(func(*application.Context) {
		go service.ToggleShare()
	})
	shareErrorItem := menu.Add("共享错误").SetHidden(true)
	menu.AddSeparator()
	menu.Add("退出 InnerShare").OnClick(func(*application.Context) {
		message := "退出后，其他设备将无法访问你的共享文件夹。确定退出？"
		if pending := service.PendingTransfers(); pending > 0 {
			message = fmt.Sprintf("还有 %d 个传输未完成，退出将中断它们。确定退出？", pending)
		}
		confirm := app.Dialog.Question().
			SetTitle("退出 InnerShare").
			SetMessage(message)

		quitButton := confirm.AddButton("退出")
		quitButton.OnClick(func() {
			quitting = true
			app.Quit()
		})
		cancelButton := confirm.AddButton("取消")
		confirm.SetDefaultButton(cancelButton)
		confirm.SetCancelButton(cancelButton)
		confirm.Show()
	})
	tray.SetMenu(menu)

	// 共享状态变化时同步菜单标签、错误说明和托盘图标。
	updateShareUI := func(enabled bool, reason string) {
		application.InvokeAsync(func() {
			if enabled {
				shareMenuItem.SetLabel("共享：已开启")
			} else {
				shareMenuItem.SetLabel("共享：已关闭")
			}
			if reason != "" {
				shareErrorItem.SetLabel("共享错误：" + reason)
				shareErrorItem.SetHidden(false)
				tray.SetTooltip("InnerShare - " + reason)
			} else {
				shareErrorItem.SetHidden(true)
				tray.SetTooltip("InnerShare")
			}

			if runtime.GOOS == "darwin" {
				if enabled {
					tray.SetTemplateIcon(macTrayIcon)
				} else {
					tray.SetTemplateIcon(macTrayOffIcon)
				}
			} else if runtime.GOOS == "windows" {
				if enabled {
					tray.SetIcon(windowsTrayIcon)
				} else {
					tray.SetIcon(windowsTrayOffIcon)
				}
			} else if enabled {
				tray.SetIcon(macTrayIcon)
			} else {
				tray.SetIcon(macTrayOffIcon)
			}
		})
	}
	service.SetShareStateListener(updateShareUI)
	tray.OnRightClick(func() {
		tray.OpenMenu()
	})
	tray.OnClick(func() {
		if runtime.GOOS == "darwin" {
			tray.OpenMenu()
			return
		}
		showMainWindow(window)
	})

	if !startHidden {
		window.Show()
		window.Focus()
	}

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

func hasHiddenArgument() bool {
	for _, arg := range os.Args[1:] {
		if arg == "--hidden" {
			return true
		}
	}
	return false
}

// windowColour 返回 Windows 原生窗口主题颜色指针（0x00BBGGRR）。
func windowColour(value uint32) *uint32 {
	return &value
}

// openConfig 支持用 --config-dir 指定另一份配置目录，便于在一台电脑上
// 用两个进程模拟两台设备（详见 docs/PROGRESS.md）。
func openConfig() (*config.Store, error) {
	for index, arg := range os.Args[1:] {
		var dir string
		switch {
		case arg == "--config-dir":
			if index+1 < len(os.Args[1:]) {
				dir = os.Args[index+2]
			}
		case strings.HasPrefix(arg, "--config-dir="):
			dir = strings.TrimPrefix(arg, "--config-dir=")
		}
		if dir == "" {
			continue
		}
		absolute, err := filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		return config.Open(absolute)
	}
	return config.Load()
}

func showMainWindow(window *application.WebviewWindow) {
	if window == nil {
		return
	}
	window.Restore()
	window.Show()
	window.Focus()
}
