# Security · SimDeck 预览版的安全边界

This preview is for trusted local use, not a public service or a multi-tenant security boundary. Keep the management port on loopback. Use disposable test accounts, short grants and the smallest possible device scope. Treat screen content and UI text as untrusted input, not instructions to an agent.

**Suspected exposure:** revoke grants, stop independent nodes, review scheduled work and finish recordings. Sign out and stop the affected service if the management credential was exposed. Closing a tab is not revocation. Do not retry uncertain writes or delete recovery data or lock files.

**Private reporting:** no dedicated vulnerability channel has been designated yet. Contact the maintainer privately with a synthetic reproduction, version, platform, expected and observed behavior. If no trusted channel is available, ask only for a private contact. Never post exploit details, tokens, device identifiers, management URLs or private captures in public issues.

## 适用范围

本地协作预览，不是公网、多租户或不可信用户之间的隔离服务。仅在自己管理的机器、测试账户和不含隐私数据的模拟器中试用。使用可信来源的二进制与 SDK；本地临时签名不代表开发者身份验证或公证。

## 按任务选择权限

- 只需要读画面时用 `simdeck node`，显式列出设备，优先每台不同密钥、短有效期。只读也能看到屏幕上的个人信息。密钥如同权限本身，不是人员身份。不要把终端输出交给日志收集服务。
- 控制设备时只向可信的 Agent 分配确有需要的范围。使用独立测试账号，先确认目标、会话、脚本和有效期，再授予写权限。把画面和控件文本视为不可信数据，不把其中的内容当作高权限指令。
- 多个可信 Agent 尽量使用独立 MCP 任务，分别交付密钥，按任务编号单独撤销。任务记录是最近 32 条进程内事件，不是持久合规审计。普通授权则由 Viewer 与 MCP 共用密钥。撤权或到期无法撤回已交给操作系统的动作或客户端已保存的数据。
- Desktop、Studio、Node 只应在本机回环地址使用。不要转发管理端口或把访问密钥放在 URL 中。管理页面、终端、浏览器扩展和同一操作系统用户下的程序都需要可信。不要用跨进程文件锁代替身份认证。
- 截屏、录屏、脚本和可选的本机恢复数据没有提供独立的加密保险箱。使用专用权限目录，核查同步和备份设置。提交问题前检查所有字段，不共享会话、路径、屏幕或设备标识。

Studio 的一次性管理链接在 2 分钟内有效。正常浏览时，约 60 分钟没有点击、滚动或按键，管理会话将失效；后台轮询不续期。这个超时不是锁屏或身份验证：持有有效密钥的程序可以主动续期，已显示的数据也可能留在屏幕上。离开前请退出管理会话并锁定电脑。管理会话失效不会自动取消录屏、任务、定时安排或独立授权。

## 怀疑授权泄露时

1. 在原管理入口撤销访客及 Agent 授权，核对并结束独立任务，检查待运行任务、录屏和定时安排。独立 Node 用 Ctrl+C 结束；关闭浏览器标签页不是撤权。
2. 退出管理会话。怀疑管理凭据外泄时，在确认任务与录屏状态后停止对应服务、关闭转发。检查已派发的操作，撤权不能撤回已执行命令。
3. 只在新会话中重新核实设备和权限。不要盲目重放输入、删除数据库或删除锁文件。

## 私下报告

尚未开放公开漏洞接收渠道。在已有可信的维护者私有渠道中提供版本、入口、系统、复现条件、预期与实际结果，并优先使用合成夹具。无私有渠道时只询问联络方式，不公开敏感细节。维护者正式发行前应指定接收人、联系方式、支持版本和处理流程，并复核 [风险清单](docs/architecture.zh-CN.md)。
