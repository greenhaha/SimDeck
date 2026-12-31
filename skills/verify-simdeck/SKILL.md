---
name: verify-simdeck
description: 在 SimDeck 源码中复验设备写锁、采集、Studio、Desktop、Viewer、只读节点与 simfleet。用于回归、改动复核和预览版验收，不启动真实设备或发布。
---

# SimDeck 项目复验

从包含 `go.mod`、`cmd/simdeck`、`release/check.sh` 的源码根目录执行。先看 `CONTRIBUTING.md` 和 `release/README.md`。这是项目操作手册，不要求安装第三方插件。不要把它当作安装、联网、发布、生成授权或使用真实设备的许可。

1. 用一句话记录待验证的用户行为、失败条件和波及的其他入口。修缺陷时优先写最小回归，记录改前失败与改后通过，不能为了补红灯而覆盖用户修改。
2. 默认运行 `bash release/check.sh`。签发授权、并发、输入、存储、跨平台或嵌入资源改动再执行 `bash release/check.sh --full`。缺少依赖、非支持平台或环境不可信则停止并列出阻塞项，不自动安装。
3. 改动页面、HTTP、MCP、CLI 或凭据时，按 `release/README.md` 设置本地可信程序，使用当前源码新构建的二进制运行 `bash release/check.sh --browser`。可与 `--full` 合并。不要把标签页测试当成原生窗口验收。
4. 交付前做独立目录解压验证、架构检查、摘要比对和临时目录回退测试。不得替换已安装的 App。不要在测试输出、报告或聊天里记录管理链接、票据、设备序列号和真实画面。

| 变更 | 定位命令 / 关键反例 |
|---|---|
| 写互斥与接管 | `go test -race -count=1 -run 'TestCompetingWriters|TestWriter' ./internal/core`；进程死亡后释放，已派发动作不能提前放锁，别的设备不受影响 |
| Node / 访客 | `go test -race -count=1 -run TestNode ./cmd/simdeck ./internal/core`；范围外 ID、旧会话、管理路径不能读，两把密钥互不干扰 |
| 续跑与分片 | `go test -race -count=1 ./cmd/simfleet`；授权变化后开启校验不能把旧进度当本轮通过，也不能重放缓存项 |
| 独立任务 | `go test -race -count=1 -run 'TestIsolatedTasks|TestTask' ./internal/core`，使用交互套件确认签发后只读、拒绝 Viewer、撤销后旧密钥无效、记录不含密钥 |
| 源码导出 | `python3 release/source.py --self-test`，在源码外用两个新文件运行 `--zip` 并比较；模式筛查不能替代人工检查 |
| 帧与交互 | `go test -race -count=1 -run 'Burst|TestProducer' ./internal/core`，`node --test tests/burst.test.cjs tests/preview.test.cjs`，再跑浏览器层；检查帧来源、节流、取消、首帧、隐藏和恢复、滑动抬手、离线与授权撤销 |

报告格式：版本与系统 → 变更及失败复现 → 命令、结果、失败或跳过原因 → 观察范围与剩余风险。分开写静态缓存会话、合成动态源、真实运行设备；请求或采样次数不等于屏幕呈现帧率。无明确授权时，禁止开关/清理用户模拟器、清理工作树、连接远程主机、扩大监听范围、真实输入、付费模型、推送或创建 PR。
