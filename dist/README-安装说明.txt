InnerShare 1.0.0 安装与使用说明
================================

InnerShare 是一个只在局域网内使用的文件夹共享工具。它不会连接互联网，也没有账号、
云同步或自动更新。这个文件夹里有以下文件：

  InnerShare-1.0.0-mac.zip              macOS 版（Apple 芯片 + Intel 芯片通用）
  InnerShare.app                        macOS 版解压后的程序（已临时签名）
  InnerShare-1.0.0-Setup.exe            Windows 64 位安装包（推荐）
  InnerShare-1.0.0-win-portable.zip     Windows 64 位免安装版（备用）
  README-安装说明.txt                   本说明


一、macOS 怎么安装
------------------

1. 双击 InnerShare-1.0.0-mac.zip，会解压出 InnerShare.app。
2. 把 InnerShare.app 拖到“应用程序”文件夹。
   建议一定放在“应用程序”里再使用，这样开机自启记录的路径最稳定。
3. 第一次打开：在“应用程序”里右键点 InnerShare，选择“打开”，
   在弹出的窗口里再点“打开”。
4. 如果双击时提示“无法打开，因为 Apple 无法检查其是否包含恶意软件”：
   - 打开“系统设置”→“隐私与安全性”，向下找到 InnerShare，点“仍要打开”；
   - 如果提示“已损坏，无法打开”，打开“终端”，执行下面这一行，然后再打开：
     xattr -dr com.apple.quarantine /Applications/InnerShare.app
5. 打开后不会出现程序坞（Dock）图标，只在屏幕右上角菜单栏出现一个 InnerShare 图标。
   这是正常的：InnerShare 是常驻状态栏的工具。
   如果菜单栏图标没有出现，可能是菜单栏项目太多被收进了右侧的“<<”折叠区；
   点“<<”展开，或在“系统设置”的“控制中心 / 菜单栏”设置里允许 InnerShare 显示。
6. 第一次打开时，系统会问“InnerShare 想要查找并连接到本地网络上的设备吗？”，
   请点“允许”。如果不允许，就看不到局域网里的其他电脑，但手动输入 IP 仍然可用。
7. 第一次打开共享时，macOS 防火墙可能问“是否允许 InnerShare 接受传入网络连接？”，
   请点“允许”。如果当时点了拒绝，可以到：
   “系统设置”→“网络”→“防火墙”→“选项”，把 InnerShare 设为允许。

为什么要右键打开？
  这个版本没有购买 Apple 开发者账号，只做了免费的临时签名（ad-hoc），
  也没有做 Apple 公证。macOS 对从网上下载的未公证程序会提示“无法验证开发者”。
  这是系统的安全提醒，不代表程序有毒。用上面的“右键打开”或“仍要打开”即可。


二、macOS 第一次使用
--------------------

1. 点菜单栏的 InnerShare 图标，选“打开 InnerShare”，会显示主窗口。
2. 在“我的共享”里：
   - 选择要共享的文件夹（建议先新建一个测试文件夹，不要一开始就共享重要资料）；
   - 设置访问用户名（默认 innershare）和密码（至少 8 位）；
   - 需要的话再打开 HTTP、WebDAV、SFTP（可以都不开，不影响 InnerShare 之间互传）；
   - 打开“共享”总开关。
3. 主窗口左上角会出现可以复制的连接地址。其他电脑装好 InnerShare 后，
   通常 10 秒内会在“附近的设备”里看到这台 Mac。
4. 关闭主窗口只是隐藏窗口，共享还在运行。要彻底退出，必须点菜单栏图标，
   选“退出 InnerShare”，再确认。
5. 开机自启：在“设置”里打开“开机时自动启动 InnerShare”。
   如果之后把 InnerShare.app 从别的位置移动到“应用程序”，下次启动时会自动更新启动项路径；
   也可以在设置里先关掉再打开一次。
   启动项文件在：~/Library/LaunchAgents/com.innershare.app.plist


三、Windows 怎么安装（推荐用安装包）
------------------------------------

1. 把 InnerShare-1.0.0-Setup.exe 拷到 Windows 电脑上，双击运行。
2. 如果出现蓝色的“Windows 已保护你的电脑”：
   点“更多信息”，再点“仍要运行”。这是因为安装包没有购买代码签名证书，
   属于正常提示，不是病毒。
3. 安装过程不需要管理员权限，不会弹出“用户账户控制（UAC）”。
   程序会安装到当前用户目录：
     C:\Users\<你的用户名>\AppData\Local\Programs\InnerShare
4. 如果电脑没有 Microsoft Edge WebView2 Runtime（Windows 10 可能没有），
   安装程序会先弹窗说明，然后自动联网安装。请保持联网，点“确定”继续。
   如果自动安装失败，可以手动安装：
   - 在 PowerShell 里运行：winget install Microsoft.EdgeWebView2Runtime
   - 或访问：https://developer.microsoft.com/microsoft-edge/webview2/
5. 安装完成后会创建：
   - 桌面快捷方式“InnerShare”
   - 开始菜单里的“InnerShare”
   安装向导最后一页可以直接勾选“立即运行 InnerShare”。
6. 第一次打开时，Windows 防火墙会询问是否允许 InnerShare 访问网络。
   请勾选“专用网络”，点“允许访问”。不要勾选“公用网络”。
   如果当时点了取消，可以到：
   “Windows 安全中心”→“防火墙和网络保护”→“允许应用通过防火墙”，
   找到 InnerShare，只勾选“专用”。
7. 程序平时只显示在任务栏右下角的托盘区。关闭窗口不会退出；
   要彻底退出，右键托盘图标，选“退出 InnerShare”。
8. 开机自启：在“设置”里打开“开机时自动启动 InnerShare”。
   启动项写在：
     HKEY_CURRENT_USER\Software\Microsoft\Windows\CurrentVersion\Run
   值名是 InnerShare，内容是安装目录里的 InnerShare.exe 加 --hidden。
9. 卸载：打开“设置”→“应用”→“已安装的应用”，找到 InnerShare，点“卸载”。
   卸载会删除桌面和开始菜单快捷方式，并删除开机自启项。
   卸载最后会问“是否同时删除配置、证书、已记住的密码和日志”：
   - 选“否”（默认）：保留 %APPDATA%\InnerShare，重新安装后继续用原来的设置；
   - 选“是”：连同配置一起删除。
   卸载前请先从托盘退出 InnerShare，否则正在运行的文件可能删不掉。


四、Windows 免安装版（备用）
----------------------------

如果安装包被公司电脑策略拦截，或者你不想安装，可以用 InnerShare-1.0.0-win-portable.zip：

1. 解压到一个固定文件夹，例如 D:\InnerShare\。
2. 双击 InnerShare.exe。首次运行同样可能出现 SmartScreen 提示，点“更多信息”→“仍要运行”。
3. 同样需要 WebView2 和防火墙“专用网络”权限。
4. 免安装版没有卸载程序。删除 InnerShare.exe 即可；
   如果开启过开机自启，请先在设置里关闭，或删除前面说的注册表值。


五、数据保存在哪里
------------------

macOS：
  ~/Library/Application Support/InnerShare/
  - config.json          设置、共享文件夹、密码哈希、已信任设备
  - peer-cert.pem/key.pem  本机设备证书
  - logs/                日志（单个 5 MB，最多 5 个）
  - 连接其他设备时“记住的密码”保存在 macOS 钥匙串，不写在配置文件里。

Windows：
  %APPDATA%\InnerShare\
  - config.json
  - peer-cert.pem / peer-key.pem
  - logs\
  - 连接其他设备时“记住的密码”保存在 Windows 凭据管理器。

配置文件里没有明文密码，只有密码哈希。日志也不会记录密码。


六、常见问题
------------

问：macOS 提示“无法验证开发者”，是不是程序有问题？
答：不是。这个版本只做了免费的临时签名，没有 Apple 开发者签名和公证。
    按第一部分第 4 步右键打开或“仍要打开”即可。

问：Windows 提示“Windows 已保护你的电脑”，怎么办？
答：点“更多信息”→“仍要运行”。安装包和程序没有购买代码签名证书，
    这是 Windows 对未知发布者的常规提醒。

问：两台电脑互相看不到？
答：1. 确认两台电脑连的是同一个 Wi‑Fi/路由器；
    2. 确认两边都打开了“共享”总开关；
    3. 确认 macOS 的“本地网络”权限和防火墙、Windows 的防火墙“专用网络”都已允许；
    4. 公司网络、酒店 Wi‑Fi、开启“AP 隔离”的路由器可能禁止设备互访，
       可以换家里的网络测试，或在左侧“手动添加设备”里输入对方 IP（端口 45200）。

问：手机能访问吗？
答：打开 HTTP 协议后，手机浏览器访问“我的共享”里显示的 http://地址:端口 即可；
    也可以用支持 WebDAV 或 SFTP 的文件 App。手机不需要安装 InnerShare。

问：为什么关闭窗口后程序还在？
答：InnerShare 设计为常驻托盘/状态栏，关闭窗口只是隐藏。要退出请用托盘菜单。

问：重装或换电脑后，连接过的设备提示“证书发生变化”？
答：如果对方重装了 InnerShare，证书会重新生成，确认是本人设备后点“信任”即可。


七、在 Windows 电脑上需要检查的事项清单
--------------------------------------

建议按下面顺序逐项检查，发现问题时记录屏幕提示和
%APPDATA%\InnerShare\logs\innershare.log 里的内容。

[ ] 1. 安装包能以普通用户运行，不弹 UAC（不需要管理员密码）。
[ ] 2. 安装目录是 C:\Users\<用户名>\AppData\Local\Programs\InnerShare，
       里面有 InnerShare.exe、uninstall.exe。
[ ] 3. 桌面和开始菜单都有 InnerShare 快捷方式，双击能打开。
[ ] 4. 在没有 WebView2 的干净 Windows 10 上，安装时会弹窗说明并自动安装；
       装好后能正常显示窗口。已有 WebView2 的电脑不应重复安装。
[ ] 5. 首次运行出现 SmartScreen 时，“更多信息”→“仍要运行”可以继续。
[ ] 6. 程序启动后只在托盘区出现；关闭窗口后进程仍在；
       右键托盘可以退出，退出后进程消失。
[ ] 7. “我的共享”里能选择文件夹、设置 8 位以上密码、打开共享开关；
       第一次开启时防火墙弹窗选“专用网络”并允许。
[ ] 8. 开启共享后，在 PowerShell 运行：
       netstat -ano | findstr :45200
       应看到 LISTENING；浏览器访问 https://127.0.0.1:45200/api/info
       应返回包含 deviceName、appVersion":"1.0.0" 的 JSON（证书警告可忽略）。
[ ] 9. 另一台 Mac/Windows 能在 10 秒左右发现这台 Windows，能浏览、上传、下载、
       重命名、新建文件夹、删除；中文文件名正常。
[ ] 10. 开启“开机自启动”后，注册表里存在：
        reg query "HKCU\Software\Microsoft\Windows\CurrentVersion\Run" /v InnerShare
        内容应指向安装目录的 InnerShare.exe 并带 --hidden；
        重启电脑后不弹窗口，托盘有图标，共享自动恢复。
[ ] 11. 关闭“开机自启动”后，上面的注册表值消失。
[ ] 12. 卸载时快捷方式和开机自启项被删除；选择“否”时
        %APPDATA%\InnerShare 仍然保留，选择“是”时被删除。
[ ] 13. HTTP（手机浏览器）、WebDAV（资源管理器“映射网络驱动器”）、
        SFTP（FileZilla）分别开启和同时开启都可用。
[ ] 14. 断网再连 Wi‑Fi 后，共享仍可用，另一台电脑能重新发现。
[ ] 15. 连续运行数小时，任务管理器里 InnerShare 内存没有持续上涨。


八、已知限制
------------

- macOS 版是 ad-hoc 临时签名，没有 Apple 开发者签名和公证，因此 Gatekeeper 会提示。
  这不影响 Apple 芯片和 Intel 芯片运行，但需要用户手动允许一次。
- Windows 版没有代码签名，SmartScreen 会提示“未知发布者”。
- 本次在 Mac 上交叉编译了 Windows 程序和 NSIS 安装包，但没有真实的 Windows 电脑
  做双击安装和运行的最终验证。上面的第七条就是给你在 Windows 上验收用的。
- Windows 版只提供 64 位 x64。Windows 11 ARM64 电脑没有测试；
  由于安装程序会检查原生处理器架构，可能提示“架构不受支持”。
- macOS 版最低要求 macOS 12.0；构建时链接器有一条“目标版本 13.0 高于 12.0”的警告，
  在 macOS 12 上的实际兼容性未验证。
- 程序只接受局域网私有地址，不能从互联网访问；没有端口映射、云同步、自动更新。


九、文件校验值（SHA-256）
------------------------

InnerShare-1.0.0-mac.zip
  edcaa706bd7ef464ada28c1909ab88c5989568c658a3d6a4927f0dc860d6fb18

InnerShare-1.0.0-Setup.exe
  8c775c1a4f18613381a9e85680bacb7a0179b5e7030b43792100ae353e69f4fe

InnerShare-1.0.0-win-portable.zip
  6107adfc7e883ccf97f4d352e828fa397ea784ed8e55db876771342b9317abec

在 macOS 上校验：
  shasum -a 256 文件名
在 Windows PowerShell 上校验：
  Get-FileHash 文件名 -Algorithm SHA256


InnerShare 1.0.0
