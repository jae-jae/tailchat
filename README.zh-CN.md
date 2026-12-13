<div align="center">

<img src="docs/assets/icon.png" alt="TailChat" width="112" />

# TailChat

**零账号、纯 Go 原生界面的跨平台多设备 P2P 文件与文字传输助手**

基于 [**MyGo**](https://github.com/egoist/mygo) GPU 自绘原生界面 · [**Tailscale Tailcat**](https://github.com/tailscale/tailcat) 纯用户态 WireGuard 加密隧道

[![Release](https://img.shields.io/github/v/release/jae-jae/tailchat?color=0A84FF)](https://github.com/jae-jae/tailchat/releases/latest)
[![App Store](https://img.shields.io/badge/App%20Store-iOS%20%26%20iPadOS-0D96F6?logo=apple&logoColor=white)](https://apps.apple.com/app/id6845945222)
[![Android](https://img.shields.io/badge/Android-APK-3DDC84?logo=android&logoColor=white)](https://github.com/jae-jae/tailchat/releases/latest)
[![Android TV](https://img.shields.io/badge/Android%20TV-APK-3DDC84?logo=android&logoColor=white)](#安卓-tv-版)
[![Go](https://img.shields.io/badge/Go-1.27+-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![UI](https://img.shields.io/badge/UI-MyGo%20GPU%20Native-2563EB)](#核心特性)
[![Transport](https://img.shields.io/badge/Transport-Tailscale%20Tailcat-0F172A)](#核心特性)
[![License: MIT](https://img.shields.io/badge/License-MIT-22C55E.svg)](LICENSE)

[English](README.md) | 简体中文

<br />

<img src="docs/screenshots/hero.png" alt="TailChat 日夜间主题界面总览" width="100%" />

</div>

---

## 核心特性

- **零账号全互联**：每台设备本地生成 WireGuard + Ed25519 密钥，无中心控制面；所有已配对设备共享同一条「我的设备群」时间线，文字秒同步，文件按需或按阈值自动拉取。
- **4 级智能直连与 DERP 热切**：自动按最优加密链路建连与热升级——**自定义指定 IP 直连 (TCP+mTLS)** → **局域网自动发现直连 (TCP+mTLS)** → **Tailcat UDP P2P 直连** → **DERP 中继**。支持在设备浮层内联配置逐设备直连 IP，也可随时在设置中热切换自建 `derper` 或自定义 `DERPMapURL`，**更换 DERP 不掉配对**。
- **扫码即配对，一次加入全群互通**：点击顶部 **配对** 生成高对比纯 Go 二维码（深色模式下保留纯白静默区）并支持一键复制配对码；签名成员事件自动 Gossip 扩散至群内所有设备，随时一键移除设备并即时断开隧道。
- **大文件分块断点续传 & 富媒体预览**：1 MiB BLAKE3 内容寻址分块 + 持久化位图与自动空间回收，支持暂停/恢复/取消、限速及多台在线设备并发拉取；内置图片缩略图与全屏灯箱预览、音频内联播放、自定义下载目录以及一键「打开所在目录」。
- **纯 Go GPU 原生客户端（日夜间主题 & 双语）**：零 Electron / 零 WebView 开销；支持 **Zen Popover（浅色）** 与 **Zen Slate（深色）** 主题及 `跟随系统 / 浅色 / 深色` 实时预览、系统语言自动识别（中英双语）、悬浮胶囊输入栏、4 分类设置弹窗、跨平台原生顶栏适配（macOS 单行交通灯；Windows & Linux 采用独立 `32px` 标题栏 + `48px` 全宽工具栏），并集成系统托盘、`Cmd/Ctrl+Shift+T` 全局唤出、拖拽/粘贴发送与 SQLite WAL + FTS5 全文检索。
- **签名自动更新 & 多平台安装包**：内置带签名校验与增量补丁的应用内更新（`设置 → 关于`）及 Android 应用内 SHA-256 校验 APK 更新，配合 GitHub Releases 自动发布 Android、macOS、Windows、Linux 与无头节点安装包。
- **安卓 TV 版，为遥控器重新设计**：同一个通用 APK 装到 Android TV 或安卓兼容的智能电视 / 盒子上，会自动切换为 TV 界面——左侧导航栏 + 时间线、醒目的焦点框、底部按键提示栏。手机和电脑发来的照片、视频、文件直接上大屏；用手机扫电视上的二维码即可配对。详见 [安卓 TV 版](#安卓-tv-版)。
- **无头节点 & 移动端扩展**：提供零 UI 的 `tailchat-headless` 常驻节点（适合 NAS / Mac mini / VPS），以及 Android 前台保活/分享插件与纯 Swift iOS Share Extension。

## 界面预览

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/screenshots/pairing-qr.png" alt="扫码配对（深色主题）" width="100%" /><br />
      <sub><b>扫码配对 & 一键复制（Zen Slate 深色）</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/devices.png" alt="已配对设备与自定义直连 IP" width="100%" /><br />
      <sub><b>4 级连接状态 & 浮层内联配置直连 IP</b></sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/screenshots/settings-general.png" alt="4 分类设置：语言与日夜间主题" width="100%" /><br />
      <sub><b>4 分类设置：中英双语与日夜间主题实时切换</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/settings-derp.png" alt="网络设置：局域网直连监听与 DERP 热切" width="100%" /><br />
      <sub><b>局域网直连监听 & 自建 DERP 热切换</b></sub>
    </td>
  </tr>
</table>

## 安卓 TV 版

通用 Android APK 会自动识别电视（Android TV / Leanback 设备，以及安卓兼容的智能电视），切换为专为遥控器设计的界面：左侧导航栏（**消息 · 频道 · 设备 · 配对新设备 · 设置**）、按时间排列的消息流，底部提示栏告诉你每个按键的作用；应用也会出现在电视桌面。

<table>
  <tr>
    <td align="center" colspan="2">
      <img src="docs/screenshots/tv-messages-zh.png" alt="TailChat 安卓 TV 版：消息时间线，含照片、可复制的文本消息与正在接收的 PDF，焦点框停在照片上" width="100%" /><br />
      <sub><b>为遥控器设计的消息流：方向键浏览，OK 打开 / 复制，→ 进入操作按钮</b></sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/screenshots/tv-pair-zh.png" alt="安卓 TV 配对页：二维码与三步说明" width="100%" /><br />
      <sub><b>电视无需摄像头：用手机扫电视上的二维码配对</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/tv-devices-zh.png" alt="安卓 TV 设备页：已配对设备、连接路径与延迟" width="100%" /><br />
      <sub><b>已配对设备、连接路径与延迟一目了然</b></sub>
    </td>
  </tr>
</table>

- **安装**：在 [GitHub Releases](https://github.com/jae-jae/tailchat/releases/latest) 下载 `TailChat-<版本>-android-tv.apk`（与通用 APK 完全相同），用 U 盘 + 文件管理器或 `adb install` 侧载安装，按提示允许「安装未知应用」。
- **配对**：在电视上打开「配对新设备」，用已配对的手机或电脑上的 TailChat 扫码（也可输入配对码）。
- **使用**：照片、视频全屏查看并支持幻灯片；文件带进度下载，下载好的 APK 会自动拉起系统安装；可用系统输入法发送文字；在文本消息上按 **OK** 即可复制。

## 下载与快速开始

### 直接下载安装包

前往 [**GitHub Releases**](https://github.com/jae-jae/tailchat/releases/latest) 下载桌面端、Android APK 与无头节点最新签名版本（附 `SHA256SUMS.txt` 校验），或前往 [**App Store**](https://apps.apple.com/app/id6845945222) 直接下载 iOS / iPadOS 正式版：

| 平台 | 架构 | 安装包 / 下载渠道 |
| --- | --- | --- |
| **iOS / iPadOS** | iPhone / iPad（`iOS 17+`） | [**App Store 下载**](https://apps.apple.com/app/id6845945222) |
| **Android** | 通用架构（`Android 8.0+`） | [**`.apk` 安装包（GitHub Releases）**](https://github.com/jae-jae/tailchat/releases/latest) |
| **安卓 TV** | 通用架构（`Android 8.0+`，TV / Leanback） | [**`-android-tv.apk`（GitHub Releases）**](https://github.com/jae-jae/tailchat/releases/latest) · 同一 APK，侧载安装 |
| **macOS** | `arm64`, `amd64` | `.dmg`, `.tar.gz` |
| **Windows** | `amd64`, `arm64` | `-setup.exe` 安装程序, 绿色 `.zip` |
| **Linux** | `amd64`, `arm64` | `.deb`, `.rpm`, `.tar.gz` |
| **无头节点 CLI** | Linux / macOS / Windows | `tailchat-headless` `.tar.gz` / `.zip` |

在已有设备点击右上角 **配对**，用新设备扫码或粘贴配对码即可完成组网。

### 从源码编译

需要 **Go 1.27.4+**。

```bash
# 1. 编译桌面端与无头节点
go build -o ./tailchat ./cmd/tailchat
go build -o ./tailchat-headless ./cmd/tailchat-headless

# 2. 启动桌面端（本地双开可指定不同 -data-dir）
./tailchat -data-dir ~/.tailchat -name "MacBook Pro"

# 3. 运行全仓测试
go test -race ./...
```

<details>
<summary><b>可选：部署常驻无头节点（NAS / Linux / VPS）与移动端构建</b></summary>

```bash
# 加入设备群并自动缓存 ≤ 200 MB 的文件
./tailchat-headless \
  -data-dir ~/.tailchat-headless \
  -name "HomeNAS" \
  -join "tailchat-pair://..." \
  -auto-download-mb 200

# 或在无头节点上生成一次性配对码供其他设备加入
./tailchat-headless -data-dir ~/.tailchat-headless -name "HomeNAS" -pair

# 指定自建 derper 节点（也支持 -derp-map-url）
./tailchat-headless -data-dir ~/.tailchat-headless -name "HomeNAS" -derp-host derp.example.com
```

移动端（Android / iOS）参考 [`mygo.json`](mygo.json) 与 [`ios/ShareExtension/README.md`](ios/ShareExtension/README.md)：

```bash
go tool mygo build -platform android
go tool mygo build -platform ios
```

</details>

## 桌面端 AI 集成（仅发送）

TailChat 桌面端内置可选的本机回环（`127.0.0.1`）AI 集成服务，支持从 Claude Code、Cursor、Codex、Claude Desktop 或本地 Agent 直接向 TailChat 发送文本与本地文件，并实时 P2P 同步到手机和其他已配对设备。

- 在桌面端 **设置 → AI → 启用本地 AI 服务** 开启（默认关闭，仅开放 `send_text` / `send_file` 只写能力，带 256-bit Bearer Token 与 Host/Origin 安全校验，不开放历史读取与删除）。
- **MCP（Streamable HTTP）**：在 **设置 → AI** 中一键点击「复制 MCP 配置 (JSON)」（端点 `http://127.0.0.1:19842/mcp`）。
- **MCP（Stdio 代理）**：对仅支持 stdio 的 MCP 客户端可直接运行 `tailchat mcp`。
- **CLI 命令行**：
  ```bash
  tailchat send "构建已完成"
  cat notes.md | tailchat send -
  tailchat send -f ./dist/report.pdf
  ```
- **Agent Skill**：直接从 GitHub 安装 `npx skills add jae-jae/tailchat --skill tailchat-send`（源文件见 [`skills/tailchat-send/SKILL.md`](skills/tailchat-send/SKILL.md)），或在 **设置 → AI** 一键复制安装提示词发给 AI。

## 仓库结构

```text
cmd/
├── tailchat/             # MyGo 桌面/移动主程序
└── tailchat-headless/    # 无头常驻缓存节点 CLI
internal/
├── model/                # 领域模型、Ed25519 / BLAKE3 / ULID 与接口契约
├── store/                # SQLite WAL + FTS5 存储与 1 MiB BLAKE3 分块 CAS
├── transport/            # Tailcat 网格、局域网/自定义 IP TCP+mTLS 直连与 yamux 多路复用
├── syncproto/            # 签名成员 Gossip、配对、Vector Clock 同步与续传下载器
├── aiapi/                # 桌面端本机回环 AI REST API、Streamable HTTP 与 stdio MCP
├── updater/              # 签名应用内自动更新、增量补丁与 Release Notes 解析
└── ui/                   # MyGo GPU 原生界面、日夜间主题、双语、二维码、媒体预览与系统托盘
plugins/mobilebridge/     # Android (Kotlin) / iOS (Swift) 原生桥接插件
ios/ShareExtension/       # 纯 Swift iOS Share Extension（零 Go 依赖）
```

## License

[MIT](LICENSE) © 2026 [jae-jae](https://github.com/jae-jae)
