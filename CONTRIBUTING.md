# Contributing to SimDeck · 参与开发

Start with the [English setup guide](README.md) or [中文安装说明](README.zh-CN.md). This is a source preview with no project license yet. Please discuss contribution terms with the maintainer before submitting code.

- Keep Studio independent of the desktop framework. Put shared behavior in `internal/core` and shared UI in `ui`.
- Run `bash release/check.sh` from the repository root on macOS. For concurrency, API or packaging changes, add `--full`; for UI changes also follow the [browser test setup](release/README.md). Use fixtures, not the developer's devices.
- In a change proposal, include scope, reproduction steps, test results and any remaining platform limitations. For performance claims, distinguish synthetic frames from real devices and report the host, active and visible devices, and P95 latency.
- Do not commit binaries, SDKs, credentials, logs or device data. Report security issues [privately](SECURITY.md).

## Interface translations

Use a complete Chinese sentence as the source in `tr('…', value)` and add its English translation to `ui/en.js`. Preserve numbered placeholders (`{0}`, `{1}`), escape user data before inserting HTML, and include tooltips, accessibility labels and empty states. Only localize known service messages for display in `ui/i18n.js`. Keep identifiers, scripts and the wire format unchanged. Run `node --test tests/i18n.test.cjs` and exercise both languages in WebKit and Chromium.

## 参与开发前

本目录是预览源码。项目自身的开源许可证、商标及打包分发范围尚待维护者确认；`THIRD-PARTY.txt` 仅说明第三方许可，不代表对项目自身授予许可。发布前请核查依赖和原生接口的分发条件。

## 修改入口

- 只开发浏览器版本：从 `cmd/simdeck`、`internal/core/studio.go`、`ui/studio.js` 入手。使用 `bash studio.sh`（Mac）或 `studio.cmd`（Windows），不需要先构建桌面。前端通过 Go embed 打包，编辑静态文件后重新启动构建。
- 只开发桌面：`cmd/desktop` 管理原生窗口、系统菜单和目录对话框。运行构建包，不要求用户先安装 Studio。
- 设备、采集、授权、任务逻辑写在 `internal/core`；共享界面在 `ui`；脚本校验在 `internal/scenario`。不得从引擎或 Web 命令反向依赖桌面框架。新增管理接口不可默认授予访客或 Agent。
- 变更依赖时，检查 `go.mod`、`go.sum` 及 `THIRD-PARTY.txt`。不要提交由构建生成的二进制、密钥或运行时数据。

## 界面翻译

动态文案用 `tr('…', value)` 包裹完整中文句子，在 `ui/en.js` 补充英文并保留编号占位符（`{0}`、`{1}`）。插入 HTML 前转义用户数据，别漏掉悬浮提示、无障碍标签和空状态。仅在 `ui/i18n.js` 展示层翻译已知服务消息，不修改标识符、脚本和协议。运行 `node --test tests/i18n.test.cjs`，再用 WebKit 和 Chromium 验证两种语言。

## 验证

按 [发行复验步骤](release/README.md) 运行 Go 测试、竞态检查、双目标 vet、前端调度测试和相关浏览器测试。涉及任一入口或共享模块时，同时构建两种发行包。涉及预览的修改须注明画面来源、可见台数、操作对象、P95 延迟和平台压力，区分缓存、合成和实际模拟器。默认测试不得启动、关机、重置或向开发者已有设备注入输入。

## 报告问题

描述系统、宿主入口（Studio / Desktop / Viewer / MCP）、版本、SDK、设备数量、复现步骤和期望结果。只提供脱敏后的错误；不得附管理链接、授权密钥、设备序列号、未经同意的截图、录屏、脚本及数据库。安全问题先私下交给维护者，不公开工作凭据或敏感设备数据。

## 一条命令做本地复验

默认 `bash release/check.sh`；并发、接口或打包变动用 `bash release/check.sh --full`。按发行说明设置浏览器与本机构建路径后可加 `--browser`。具体反例见 [项目验证技能](skills/verify-simdeck/SKILL.md)。不使用插件也能跑所有检查。
