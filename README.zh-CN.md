<p align="center">
  <img src="native/SimDeck.svg" width="84" height="84" alt="SimDeck">
</p>
<h1 align="center">SimDeck</h1>
<p align="center">
  在同一屏操作 iOS 和 Android 模拟器，手动调试、运行回归脚本，或让 AI Agent 参与测试。
</p>
<p align="center">
  <a href="README.md">English</a> · <strong>简体中文</strong> &nbsp; | &nbsp; 3.5.0-preview.1 · 源码预览版
</p>

[使用准备](#使用准备) · [安装与启动](#安装与启动) · [切换语言](#切换语言) · [接入第一台设备](#接入第一台设备) · [自动化测试](#自动化测试) · [接入 AI Agent](#接入-ai-agent) · [常见问题](#常见问题) · [开发与验证](#开发与验证)

![SimDeck Studio 设备总览，三个预览窗口并排显示 iOS 与 Android 示例应用](docs/screenshots/studio.png)

*截图来自隔离测试环境中实际运行的 Studio。设备名称和手机内的示例应用画面均为演示数据，不代表真实设备性能。*

## SimDeck 能做什么？

- **移动端开发者**：发现本机已有模拟器，用本地镜像创建设备，在实时预览中操作，保存截屏和录屏。
- **测试工程师**：批量检查画面，录制和回放手势，等待指定控件出现，导出 JSON 报告。
- **AI Agent 开发者**：给本机客户端临时授权，只允许访问选定的设备会话。先读取画面，按需开放控件检查或输入权限。

| 入口（二选一） | 工作方式 | 适合场景 |
| --- | --- | --- |
| **Studio 网页版** | 本机服务调用 SDK，用浏览器打开管理页。无需安装桌面版。 | 快速体验、浏览器工作流、只读节点 |
| **Desktop 桌面版** | 原生窗口，使用同一套设备引擎，支持系统菜单和目录选择。不依赖 Studio。 | 日常开发、分别设置截屏和录屏目录 |

两个入口都运行在安装了模拟器的电脑上。Studio **不是静态网页或云端服务**。两端分别保存偏好设置，建议用一个入口管理同一台设备，避免重复采集。运行时不需要云账号、Docker、Node.js 或外部数据库。

## 使用准备

当前提供**源码构建**方式。先安装 [Git](https://git-scm.com/downloads) 和 [Go 1.24 或更高版本](https://go.dev/doc/install)，首次构建需要联网下载 Go 依赖。只配置你要使用的移动平台即可。

| 电脑系统 | 可管理设备 | 额外要求 |
| --- | --- | --- |
| macOS 14 及以上 · Apple 芯片或 Intel | iOS 和 Android，可只选一种 | Apple 命令行工具（未安装时执行 `xcode-select --install`）；iOS 需要完整 Xcode |
| Windows 10 / 11 · x64 | Android | 仅**桌面版**需要 [WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/) |

**iOS（仅 Mac）：** 安装 [Xcode](https://developer.apple.com/xcode/)，首次打开并完成初始化。在 **Settings → Locations** 选择对应的 Command Line Tools，在 **Settings → Components** 安装 iOS Simulator 运行时。用 `xcrun simctl list devices available` 查看可用设备。可以在 **Window → Devices and Simulators** 中创建，也可以稍后在 SimDeck 内创建。

**Android（Mac 或 Windows）：** 在 [Android Studio](https://developer.android.com/studio) 的 **SDK Manager** 安装 Android SDK Platform-Tools、Android Emulator 和匹配电脑架构的系统镜像（Apple 芯片通常选 `arm64-v8a`，Intel 或 Windows 通常选 `x86_64`）。在 **Device Manager** 创建 Android 虚拟设备（AVD）。如要在 **SimDeck 内创建** AVD，还需安装 **Android SDK Command-line Tools (latest)** 并配置 Java，例如将 `JAVA_HOME` 指向 Android Studio 自带的 JBR。使用自定义 SDK 目录时，请在启动前将 `ANDROID_HOME` 设为 SDK 根目录。

当前预览版不支持 Linux 主机或物理手机。SimDeck 不会自动安装 SDK 或下载系统镜像。

## 安装与启动

在 macOS 终端或 Windows PowerShell 中获取源码：

```sh
git clone https://github.com/greenhaha/SimDeck.git
cd SimDeck
go mod download
```

### 方式 A：用浏览器打开 Studio

**macOS**

```bash
bash studio.sh
```

**Windows**

```powershell
.\studio.cmd
```

保持终端开启。Studio 在本机回环地址上随机分配端口，自动用默认浏览器打开管理页。关掉标签页后，**在原终端按回车**即可重新登录。想手动打开时，可在启动命令后加 `--no-open`，在两分钟内使用终端显示的一次性链接。请勿分享管理链接。退出前先完成录屏、检查定时任务并撤销授权，再按 **Ctrl+C** 停止服务。停止服务不会批量关闭模拟器。

要生成可移动的 Mac 目录，执行 `bash build-studio.sh build macos`，再双击 `build/SimDeck-Studio-macOS/Studio.command`。请保持整个目录完整，不要拆开 `simdeck`、`Frames` 和 `Controls`。打包和节点模式详见 [Studio 使用指南](docs/studio.zh-CN.md)。

### 方式 B：构建 Desktop 桌面版

**macOS**：构建通用应用并打开。

```bash
bash build-mac.sh
open build/SimDeck.app
```

长期使用时，先退出应用，再将它**移动**到「应用程序」。避免同时保留两个能被系统搜索到的应用副本。

**Windows**：首次构建还会下载固定版本的 `rsrc` 图标工具。

```powershell
.\build-windows.cmd
.\build\SimDeck-Windows-x64\SimDeck.exe
```

Mac 构建使用本地临时签名，未经 Apple 公证；Windows 构建未签名。交叉编译通过不等于完成 Windows 原生环境验证。运行前请核实源码来源，无需关闭系统安全保护。

## 切换语言

SimDeck 内置**简体中文和英语**，无需下载语言包或重启。默认跟随浏览器或桌面内嵌浏览器的首选语言：中文环境显示简体中文，其余环境显示英文。

- **Studio 和 Desktop**：打开 **偏好设置 → 操作与通用 → 界面语言**（Preferences → General → Interface language），选择「跟随系统」「简体中文」或「English」。网页版和桌面版分别在本机保存偏好，互不影响。
- **访客视图 Viewer**：连接前后都可以用顶部的语言选择器切换，不会中断当前授权。访客页不向浏览器存储写入偏好，刷新后恢复「跟随系统」。
- **终端**：`simdeck studio` 和 `simdeck node` 的帮助和启动提示依次读取 `LC_ALL`、`LC_MESSAGES`、`LANG` 中首个非空值。比如在 macOS 执行 `LC_ALL=zh_CN.UTF-8 bash studio.sh --help` 可查看中文选项。

切换的是 SimDeck 界面，不会改变模拟器内的系统或应用语言。设备名、文件路径、输入内容、脚本 JSON 和 MCP 标识符保持原样。原始报告和外部工具错误可能保留原文。

## 接入第一台设备

1. 点击 **＋ → 导入本机设备 → 一键导入**。这一步只刷新本机设备列表，不复制镜像，也不会自动开机。
2. 如果列表为空，点击**查看安装与导入指引**。已有运行时或镜像时，选择 **＋ → 创建模拟器**，选择平台、镜像和型号，填写名称后点击**创建**。新设备会占用本机磁盘空间。
3. 点击**启动设备**，等实时画面和控制通道就绪。在预览中点击、拖动或滚动，再试试设备工具栏上的**截屏**或**开始录屏**。
4. 桌面版在 **偏好设置 → 保存位置** 分别选择截屏和录屏目录。网页版可在**启动前**将 `SIMDECK_CAPTURES` 环境变量设为可写的绝对路径，指定保存根目录。

## 自动化测试

| 界面语言与操作设置 | 多设备批量检查 |
| --- | --- |
| ![偏好设置中的界面语言与操作选项](docs/screenshots/settings.png) | ![为示例设备配置批量检查](docs/screenshots/checks.png) |

**第一次只读检查。** 打开 **测试与 Agent → 批量检查**，勾选已就绪设备，选择**画面可读性**，点击**运行检查**。通过只表示能读取图像头和尺寸，不能证明 App 已加载或画面不是黑屏。打开**报告**查看结果，按需复制 JSON。

**第一个脚本。** 在**脚本**页选择已就绪会话，粘贴下面的 JSON 数组，点击**运行脚本**。它会间隔 500 毫秒检查两次画面，不向设备发送输入。

```json
[{"op":"frame"},{"op":"wait","ms":500},{"op":"frame"}]
```

需要验证页面内容时，可在具备控件读取能力的设备上用 `expect` 或 `wait_for`。回放录制手势前，先核对步骤和目标，再按次确认写入权限。单批可选 1–32 台就绪设备，最多并行检查 4 台，压力较大时降为 2 台。**这是调度限制，不代表一台电脑能流畅运行 32 台模拟器。**

## 接入 AI Agent

1. 打开 **测试与 Agent → 本机连接**，选择要授权的会话，设置较短的有效期，先只开放画面读取。普通授权由 Viewer 和 MCP 共用一把密钥；独立 Agent 任务则为每台设备生成一把仅限 MCP 的密钥。
2. 在支持自定义请求头的 HTTP 客户端中配置界面给出的本机 `/mcp` 地址，用客户端的安全凭据配置传入 `Authorization: Bearer <临时密钥>`。请勿把密钥写进 URL、代码仓库、提示词或日志。
3. 先用 `tools/list` 查看可用工具，再调用 `list_sessions`，将返回的 `id` 和 `session` 原样传给 `screenshot`。完成后主动撤销授权。若输入操作未收到回执，先重新查看画面，不要自动重发。

**只需要看画面？** 在 Mac Studio 构建目录内，使用私有终端执行以下命令。将占位符替换为第一条命令返回的完整设备 ID。

```bash
./simdeck node --list
./simdeck node --device '<完整设备ID>' --minutes 5
```

只读节点仅开放选定且已运行的会话，不启动模拟器，也不提供管理页。按 **Ctrl+C** 停止。随桌面版一同构建的 `simfleet` 命令行工具可以向多个节点分发只读检查并断点续跑。

> **本机安全边界：** 管理端口只用于本机回环地址。建议使用专用测试账号，注意截图可能包含个人信息。关闭标签页或管理会话因闲置而过期，都不会自动撤销独立授权或停止录屏。详见[安全说明](SECURITY.md)。

## 常见问题

| 现象 | 建议检查 |
| --- | --- |
| 找不到 Android 设备 | 将 SDK 工具加入 `PATH` 后，用 `emulator -list-avds` 查看已配置的 AVD，用 `adb devices` 查看已连接实例。核对 `ANDROID_HOME`，重启 SimDeck 并重新导入。 |
| iOS 能看画面但点不动 | 用 `xcode-select -p` 确认选中完整 Xcode，检查 `Controls` 辅助程序是否齐全，等待设备启动完毕后点**重试控制**。输入依赖非公开的 CoreSimulator 接口，版本不兼容时请先用 Apple 的 Simulator 操作。 |
| 多台设备一起滑动卡顿 | 在 **偏好设置 → 预览性能** 选择**操作优先**并开启**智能设备墙**。第一次点缩略图只切换主屏，不向设备输入。可在同一台设备上采样 15 秒，至少滑动 5 次，查看响应报告。60 fps 是目标上限，不是实测保证。 |
| 浏览器登录失效 | 正常情况下约 60 分钟没有交互，管理会话会过期。在仍运行的 Studio 终端按回车，不要复用旧管理链接。 |

## 开发与验证

Studio（`cmd/simdeck`）和 Desktop（`cmd/desktop`）将共享的 `ui/` 静态资源嵌入程序，通过 `internal/core` 处理设备发现、画面调度、输入和授权。`native/` 存放平台辅助程序，`internal/scenario` 校验脚本，`internal/config` 管理偏好，`cmd/simfleet` 执行多节点只读检查。可选的本机 SQLite 恢复功能默认关闭。修改内嵌界面后需要重新构建。

在已安装 Go 和 Node.js 20+ 的 macOS 上执行：

```bash
bash release/check.sh
```

加 `--full` 可执行竞态检测、vet、源码检查和独立构建，另需 Python 3.9+ 及构建工具链。按[复验说明](release/README.md)配置浏览器和程序路径后，可加 `--browser` 运行隔离的 Chromium 与 WebKit 测试。合成测试不代表真实模拟器容量。

### 文档与参与开发

- [进阶使用手册](docs/guide.zh-CN.md) · [Studio 与只读节点](docs/studio.zh-CN.md)
- [架构与风险](docs/architecture.zh-CN.md) · [验证记录](docs/verification.zh-CN.md) · [版本路线图](docs/roadmap.zh-CN.md)
- [贡献指南](CONTRIBUTING.md) · [安全问题与私下报告](SECURITY.md) · [构建与复验](release/README.md)

如遇可复现的问题，请在 [GitHub Issues](https://github.com/greenhaha/SimDeck/issues) 提供系统、SDK、SimDeck 版本、使用入口和脱敏后的复现步骤。请勿附上访问密钥、设备标识、原始录屏或未公开的安全漏洞细节。

## 许可证

当前为公开源码预览版，**项目自身的许可证尚未选定**。仓库公开不等于已授予开源许可。[THIRD-PARTY.txt](THIRD-PARTY.txt) 仅说明第三方依赖的许可。
