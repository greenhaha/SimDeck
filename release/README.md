# SimDeck 3.5.0-preview.1 · 从源码复验

以下命令均从源码仓库根目录执行。使用独立构建目录，不往正在运行的应用写入文件。预览包仅有 Mac 本地临时签名；包完整性检查不等于平台发行许可。

## 1. 编译与静态检查

准备 Go 1.24+、Node 20+、Python 3.9+（仅源码检查，使用标准库）和完整 Xcode。首次构建应预先取得 go.mod 中的依赖、Windows 图标工具 rsrc v0.10.2 及其依赖。代码和模块缓存齐全后，测试和验包不依赖云账户。不要把个人 SDK、签名证书、模拟器数据或令牌放入源码目录。

```bash
go mod verify
go test -count=1 -p 2 ./...
go test -race -count=1 -p 2 ./...
go vet ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...
test -z "$(gofmt -l .)"
node --test tests/*.cjs
bash build-studio.sh build.noindex macos
bash build-studio.sh build.noindex windows
bash release/verify-studio.sh build.noindex
bash release/test-standalone.sh
bash build-mac.sh build.noindex
bash build-windows.sh build.noindex
bash release/verify-mac.sh build.noindex
```

Windows 本机可在命令提示符执行 `build-windows.cmd`；Mac 交叉编译不覆盖 Windows 原生窗口、WebView2、ADB 或文件权限验证。每次升级 go.mod、原生辅助进程或 SDK 均需复核 THIRD-PARTY.txt。

## 2. 隔离交互测试（Mac，可选）

测试用 Playwright Core（本轮为 1.66.1）、匹配的 Playwright WebKit 启动脚本和 Chrome。按实际安装位置设置三个绝对路径：

```bash
export NODE_PATH="/path/to/node_modules"
export WEBKIT_BIN="/path/to/webkit/pw_run.sh"
export CHROMIUM_BIN="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
export FLEET_BIN="$PWD/build.noindex/simfleet"
export STUDIO_BIN="$PWD/build.noindex/SimDeck-Studio-macOS/simdeck"
node tests/e2e/studio.cjs
STUDIO_UI=1 WALL_ROUNDS=8 bash tests/e2e/run.sh
WALL_ROUNDS=8 bash tests/e2e/run.sh
```

`studio.cjs` 用真实 CLI、临时用户目录、无效 Xcode 和仅允许查询的 Android 替身验证登录、重载、导入、设置、退出、重启和断开。`STUDIO_UI=1` 将合成管理页改走 Studio 票据，并检查打开的访客标签没有管理会话；默认执行桌面路径和完整访客套件。不要共享成功登录的链接或调试日志。

省略 FLEET_BIN 会在临时目录编译 CLI。测试脚本启用 `simdeck_e2e` 测试标签，临时创建 5 个回环服务、合成 JPEG、模拟 Controls 应答和独立配置目录，结束时退出并清理。只使用可信的本机程序。覆盖桌面恢复、权限、滑动录制和回放、双节点分片与断点、设备墙切换。网页测试覆盖 4 路合成画面和 32 个缓存会话（测试服务 D 将静态 JPEG 预置为有效缓存，不启动 32 个采集进程），以及测试服务 E 的两把隔离 Node 密钥。可用 `WEB_ONLY=1 bash tests/e2e/run.sh` 只测受限访客，设置 `WEB_SHOTS` 为已建的私有目录保存网页截图。墙测试默认 4 轮，可设 4–80 轮。此用例不调用真实 HID，不能证明模拟器性能或兼容性。

## 3. 离线验包与回退

1. 在交付目录运行 `shasum -a 256 -c SHA256SUMS.txt`。清单须来自可信来源；校验和只能验证内容一致性。
2. 将两个 Studio 包解压到同一私有目录，在源码根目录执行 `bash release/verify-studio.sh "/path/to/verify.noindex"`。验证通用架构、临时签名、CLI 帮助、无桌面依赖和 Windows 可执行格式。
3. 把 Mac 应用包和 Mac CLI 包解压至同一个新的私有目录，使 `SimDeck.app` 和 `simfleet` 同级。对可信的本地包运行下列命令（会执行 CLI 的 `-h`，不会启动 App）：

```bash
bash release/verify-mac.sh "/path/to/verify.noindex"
bash release/rollback-smoke.sh "/path/to/3.4/SimDeck.app" "/path/to/verify.noindex/SimDeck.app"
```

检查应用标识、版本、最低系统声明、四个通用二进制的架构和签名完整性。第二条命令仅在 mktemp 目录复制并切换 3.4 build 14 → 3.5 build 15 → 3.4 build 14，复查各阶段包签名和版本；不更新“应用程序”、不修改使用中的设置。独立的 `upgrade_test.go` 验证保存位置和恢复库的兼容性。

真实回退：先停止并确认录屏文件已保存，撤销授权、确认定时安排并退出，备份配置，再换回已验证的旧包。3.4 与 3.5 桌面版使用同一恢复库格式，旧版 2.5 不负责读取或继续定时任务；不要直接移除正在使用的数据库和锁文件。

## 4. 检查并导出可复验的源码包

Studio 与 Windows Desktop 根据 `release/docs.txt` 复制两种语言的说明和离线资源。更新文档后请核对包内相对链接。两份 README 分别引用英文（`*-en.png`）和中文（无后缀）界面截图。演示截图必须使用隔离、无个人数据的测试设备和示例画面，检查无真实设备标识、路径、授权信息或敏感元数据后，再更新 `release/source.py` 中对应的 SHA-256（`shasum -a 256 docs/screenshots/*.png`）。新增截图还需显式更新 `.gitignore` 和清单，不要放行整个目录。

```bash
python3 release/source.py --self-test
python3 release/source.py --zip ../SimDeck-source-A.zip
python3 release/source.py --zip ../SimDeck-source-B.zip
cmp ../SimDeck-source-A.zip ../SimDeck-source-B.zip
```

仅新建文件，目标放在源码树外。固定条目顺序、权限、时间和无压缩存储，适用于相同源码内容和可执行位；不承诺应用二进制可复现。拒绝符号链接、未知目录类型、未经审核的媒体、数据库、编译产物和常见敏感文本模式。已知根目录（含 Git 历史和构建目录）不纳入；两份原生图标不扫描文本。若报错，请先在本地逐一核查，勿把原始敏感内容发到公开渠道。规则不是完备的脱敏器；历史、文件名、图标、版权和第三方许可仍需人工审核。

## 5. 正式发行前必须补做

- 使用可清理的测试账号和设备，在 Apple Silicon、Intel Mac 和 Windows x64 上分别做首次安装、启动、重启、原生升级、回退和卸载。验证不同系统、工具链、权限、外接盘断开、睡眠唤醒、录屏中断和磁盘不足。验证真实 idb 控件边界、ADB 服务重启与实例重用，错误时不得写入错误设备。
- 在压力正常的主机按 2、4、8、12 台逐档复验，出现系统警告立即停止加压。相同 App 页面记录滑动首变、P50/P95/P99、长帧、丢帧、采集失败、回退、RSS、交换量与设备进程总占用。重复长稳测试；将原生窗口及真实客体数据与合成流分开。
- 两台独立实体主机经已认证本地转发，验证断网、授权过期、替换会话、部分返回、并发锁和重复执行。未完成前不得宣称跨主机高可用。
- 仅在获得明确授权的发布环境，使用 Developer ID 从辅助进程到主程序再到包逐层签名，并核验运行时权限、公证、装订和隔离下载启动。Windows 需另行签名及信任检查。完成后重新制作包、生成哈希并复验；本地临时签名不可代替此步骤。

## 快捷复验（Mac）

- `bash release/check.sh`：Go、前端调度、临时 HOME 的 CLI 安装与撤销，不修改真实 PATH。
- `bash release/check.sh --full`：加源码隐私规则自测与扫描、模块检查、竞态、双目标 vet、格式与语法检查、去掉桌面源码的独立构建。依赖第 1 节的预置工具与模块缓存。
- `bash release/check.sh --browser`：加第 2 节的三个隔离交互套件；请先设置第 2 节变量，使用新构建的程序。可同时传 `--full`。脚本不安装工具，不替代实际发行包检查和原生系统验收。
