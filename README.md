<p align="center">
  <img src="native/SimDeck.svg" width="84" height="84" alt="SimDeck">
</p>
<h1 align="center">SimDeck</h1>
<p align="center">
  Run iOS simulators and Android emulators side by side. Test them by hand, with a script, or with an AI agent.
</p>
<p align="center">
  <strong>English</strong> · <a href="README.zh-CN.md">简体中文</a> &nbsp; | &nbsp; 3.5.0-preview.1 · Source preview
</p>

[Prerequisites](#prerequisites) · [Install and run](#install-and-run) · [Language](#language) · [First device](#first-device) · [Testing](#testing) · [AI agents](#ai-agents) · [Troubleshooting](#troubleshooting) · [Development](#development)

![SimDeck Studio showing iOS and Android devices with three live preview panels](docs/screenshots/studio-en.png)

*Studio running in an isolated test environment. Device names and sample app screens are fixtures, not a hardware benchmark.*

## What can I do with SimDeck?

- **Developers:** discover existing devices, create new ones from local images, interact with live previews, and save screenshots or recordings.
- **QA engineers:** check several screens at once, record and replay gestures, wait for UI elements, and export JSON reports.
- **Agent developers:** grant a local client temporary access to specific sessions. Start with screenshots, then authorize inspection or input only when needed.

| Choose one interface | How it works | Best for |
| --- | --- | --- |
| **Studio** | A local process serves the UI to your browser and calls the SDKs. No desktop app required. | Trying SimDeck, browser workflows, read-only nodes |
| **Desktop** | A native window with the same device engine, system menus and folder pickers. No Studio installation required. | Daily use and separate screenshot and recording destinations |

Both run on the computer that hosts your simulators. Studio is **not** a static website or hosted service. The two interfaces store preferences separately; use one to manage a given device to avoid duplicate capture work. Neither needs a cloud account, Docker, Node.js or an external database at runtime.

## Prerequisites

This preview is distributed as **source code**. Install [Git](https://git-scm.com/downloads) and [Go 1.24 or later](https://go.dev/doc/install). The first build downloads Go modules. Set up only the mobile platforms you need.

| Host | Device support | Additional requirements |
| --- | --- | --- |
| macOS 14+ · Apple silicon or Intel | iOS and/or Android | Apple command-line tools (`xcode-select --install` if missing); full Xcode for iOS |
| Windows 10/11 · x64 | Android | [WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/) for **Desktop** only |

**iOS on Mac.** Install [Xcode](https://developer.apple.com/xcode/), launch it to finish setup, select its Command Line Tools under **Settings → Locations**, then install an iOS Simulator runtime in **Settings → Components**. Check `xcrun simctl list devices available`. You can create devices in **Window → Devices and Simulators** or later in SimDeck.

**Android on either host.** In [Android Studio](https://developer.android.com/studio) → **SDK Manager**, install Android SDK Platform-Tools, Android Emulator and a system image that matches the host (typically `arm64-v8a` on Apple silicon or `x86_64` on Intel/Windows). Create an Android Virtual Device (AVD) in **Device Manager**. To create AVDs *inside SimDeck*, also install **Android SDK Command-line Tools (latest)** and configure Java, for example via `JAVA_HOME` pointing to Android Studio's JBR. For a nonstandard SDK location, set `ANDROID_HOME` to the SDK root before starting SimDeck.

Linux hosts and physical phones are not supported in this preview. SimDeck does not install SDKs or download system images.

## Install and run

From Terminal on macOS or PowerShell on Windows:

```sh
git clone https://github.com/greenhaha/SimDeck.git
cd SimDeck
go mod download
```

### Option A — Studio in a browser

**macOS**

```bash
bash studio.sh
```

**Windows**

```powershell
.\studio.cmd
```

Keep the terminal open. Studio binds to a random loopback port and opens the management page in your default browser. If the tab closes, **press Enter in the original terminal** to sign in again. To open it manually, start with `--no-open` and use the one-time link within two minutes. Never share that link. Finish recordings, review scheduled tasks and revoke grants before stopping the service with **Ctrl+C**. This does not shut down your simulators.

For a movable Mac build, run `bash build-studio.sh build macos` and open `build/SimDeck-Studio-macOS/Studio.command`. Keep the entire directory together, including `simdeck`, `Frames` and `Controls`. See the [Studio guide](docs/studio.zh-CN.md) for packaging and node mode.

### Option B — Desktop

**macOS** — build a universal app and launch it:

```bash
bash build-mac.sh
open build/SimDeck.app
```

For regular use, quit the app and **move** it to Applications rather than keeping two indexed copies.

**Windows** — the build script also fetches the pinned `rsrc` icon tool on first use:

```powershell
.\build-windows.cmd
.\build\SimDeck-Windows-x64\SimDeck.exe
```

The Mac build is ad hoc signed, not notarized. Windows builds are unsigned; cross-compilation does not establish native Windows compatibility. Verify the source before running it. Do not disable OS security protections.

## Language

SimDeck includes **English and Simplified Chinese**. Automatic uses the first language reported by the browser or desktop web view: Chinese locales select Simplified Chinese, and all others select English. Both languages are bundled; switching requires neither a download nor a restart.

- **Studio and Desktop:** open **Preferences → General → Interface language** (偏好设置 → 操作与通用 → 界面语言). Select **Automatic**, **简体中文** or **English**. Studio and Desktop remember their choices separately on this computer.
- **Viewer:** use the language selector in the header before or after connecting. Switching keeps the current grant. Reloading resets the language to Automatic; Viewer writes no preference to browser storage.
- **Terminal:** `simdeck studio` and `simdeck node` use the first nonempty value of `LC_ALL`, `LC_MESSAGES` or `LANG` for their own help and startup messages. For example, `LANG=C bash studio.sh --help` selects English unless a higher-priority variable is set.

The setting changes SimDeck, not the apps running in the simulators. Device names, paths, input, script JSON and MCP identifiers are not translated. Raw reports and external tool errors may retain their original language.

## First device

1. Click **＋ → Import local devices → Import all**. This refreshes the inventory without copying images or booting devices.
2. If the list is empty, choose **View setup and import guide**. With a runtime or image installed, choose **＋ → Create simulator**, select the platform, image and model, name the device and click **Create**. A new device uses local disk space.
3. Click **Start devices**. Wait for a live frame and controls to become ready. Click, drag or scroll in the preview, then try **Screenshot** or **Start recording** in the device toolbar.
4. In Desktop, open **Preferences → Storage** to choose separate folders. In Studio, set `SIMDECK_CAPTURES` to a writable absolute directory **before launch** to change the capture root.

## Testing

| Language and controls | Batch checks |
| --- | --- |
| ![Interface language and input options in General preferences](docs/screenshots/settings-en.png) | ![Batch check setup with sample devices](docs/screenshots/checks-en.png) |

**First read-only check.** Open **Tests & Agents → Batch checks**, select ready devices, choose **Readable screen** and click **Run checks**. A pass means the image header and dimensions were readable, not that the app loaded or the screen was nonblank. Review the results in **Reports** and copy the JSON if needed.

**First script.** In **Scripts**, select a ready session, paste this JSON array and click **Run script**. It checks two frames 500 ms apart without sending input.

```json
[{"op":"frame"},{"op":"wait","ms":500},{"op":"frame"}]
```

For a UI assertion, use `expect` or `wait_for` on a device with inspection available. Review recorded gestures and targets before enabling writes. A batch accepts 1–32 ready devices, with up to four checks in parallel (two under pressure). These are scheduling limits, not a claim that 32 simulators will run smoothly on one computer.

## AI agents

1. Open **Tests & Agents → Local access**. Choose the intended sessions and a short expiry. Start with screen access only. A standard grant shares one key between Viewer and MCP; an isolated agent task issues a separate MCP-only key per device.
2. In an HTTP client that supports the required headers, configure the displayed local `/mcp` endpoint and `Authorization: Bearer <temporary-key>` using the client's secret store. Never put the key in a URL, repository, prompt or log.
3. Discover tools with `tools/list`, call `list_sessions`, then pass the returned `id` and `session` to `screenshot`. Revoke access when finished. If an input acknowledgement is lost, inspect the screen again instead of automatically replaying the action.

**Need only read access?** From the Mac Studio build directory, run the following in a private terminal. Replace the placeholder with a full ID from the first command.

```bash
./simdeck node --list
./simdeck node --device '<full-device-id>' --minutes 5
```

Node exposes only selected, already-running sessions. It does not boot devices or serve the management page. Stop with **Ctrl+C**. The `simfleet` CLI built alongside Desktop can distribute read-only checks across nodes and resume interrupted runs.

> **Local trust boundary:** keep management ports on loopback. Use dedicated test accounts. Screenshots may contain private data. Closing a tab or expiring an idle management session does not revoke independent grants or stop recordings. See [Security](SECURITY.md).

## Troubleshooting

| Symptom | What to check |
| --- | --- |
| No Android devices | With SDK tools on `PATH`, run `emulator -list-avds` for configured AVDs and `adb devices` for connected instances. Check `ANDROID_HOME`, restart SimDeck and import again. |
| iOS previews work but taps do not | Check `xcode-select -p` points to full Xcode, the `Controls` helper is present and the device has finished booting. Choose **Retry control**. Input uses nonpublic CoreSimulator interfaces that may change; use Apple's Simulator for input if incompatible. |
| Swipes lag with several screens | Under **Preferences → Performance**, select **Active first** and **Smart device wall**. The first thumbnail click changes focus without sending input. Sample 15 seconds with at least five swipes on one device. A 60 fps target is not guaranteed throughput. |
| Browser sign-in expired | Press Enter in the running Studio terminal. Management sessions normally expire after about 60 minutes without interaction. Do not reuse a saved login URL. |

## Development

Studio (`cmd/simdeck`) and Desktop (`cmd/desktop`) embed the shared `ui/` assets and call `internal/core` for device discovery, frame scheduling, input and access control. Platform helpers live in `native/`. `internal/scenario` validates scripts, `internal/config` handles preferences, and `cmd/simfleet` runs read-only fleet checks. Optional local SQLite recovery is off by default. Rebuild after changing embedded assets.

On macOS, with Go and Node.js 20+ installed:

```bash
bash release/check.sh
```

Add `--full` for race detection, vet, source checks and standalone builds (also requires Python 3.9+ and the build toolchain). For isolated Chromium and WebKit tests, follow the [verification instructions](release/README.md) before adding `--browser`. Synthetic fixtures do not measure real simulator capacity.

### Documentation and contributions

Detailed guides are currently in Simplified Chinese.

- [User manual](docs/guide.zh-CN.md) · [Studio and read-only nodes](docs/studio.zh-CN.md)
- [Architecture and risks](docs/architecture.zh-CN.md) · [Verification results](docs/verification.zh-CN.md) · [Roadmap](docs/roadmap.zh-CN.md)
- [Contributing](CONTRIBUTING.md) · [Security and private reporting](SECURITY.md) · [Build and test](release/README.md)

For a reproducible bug, include the host OS, SDK, SimDeck version, interface and redacted steps in a [GitHub issue](https://github.com/greenhaha/SimDeck/issues). Never attach access keys, device IDs, unredacted recordings or private vulnerability details.

## License

This is a public source preview. **No project license has been selected yet.** Public visibility is not an open-source license. [THIRD-PARTY.txt](THIRD-PARTY.txt) covers dependencies only.
