<div align="center">

<img src="docs/assets/icon.png" alt="TailChat" width="112" />

# TailChat

**在你的手机、电脑和电视之间，随手互传文字和文件**

不用注册账号，不经过云端，原图原文件直达

[![Release](https://img.shields.io/github/v/release/jae-jae/tailchat?color=0A84FF)](https://github.com/jae-jae/tailchat/releases/latest)
[![App Store](https://img.shields.io/badge/App%20Store-iOS%20%26%20iPadOS-0D96F6?logo=apple&logoColor=white)](https://apps.apple.com/app/id6845945222)
[![Android](https://img.shields.io/badge/Android-手机%20%26%20电视-3DDC84?logo=android&logoColor=white)](https://github.com/jae-jae/tailchat/releases/latest)
[![License: MIT](https://img.shields.io/badge/License-MIT-22C55E.svg)](LICENSE)

[English](README.md) | 简体中文

<br />

<img src="docs/screenshots/hero.png" alt="TailChat 桌面端浅色与深色界面" width="100%" />

</div>

---

## 为什么用 TailChat

- 手机拍的照片和视频想传到电脑，用微信或网盘却要登录、会压缩、还限制大小。
- iPhone 和 Windows、安卓和 Mac 之间，没有一个好用的「隔空投送」。
- 电脑上复制的一段文字或一个链接，想马上发到手机上。
- 手机里的照片和视频，想直接放到客厅电视上看。

TailChat 把你自己的所有设备连成一个私人小群，在里面发什么，每台设备都能马上收到。

## 主要特性

- **全平台互通**：iPhone / iPad、Android 手机、安卓电视、Mac、Windows、Linux，装上就能互传。
- **扫码配对，不用账号**：新设备扫一下二维码就加入，之后所有设备自动互通。不需要注册，也没有服务器保存你的数据。
- **原图原画质**：照片和视频不压缩，GB 级大文件也能传，中途断了可以接着传。
- **快，在哪都能连**：同一 Wi‑Fi 下设备直连，速度最快；不在同一网络也能自动连上。全程端到端加密。
- **一条消息流，所有设备同步**：文字发出即到；可以按频道分开（比如「工作」「家里」），历史消息随时搜索。
- **电视大屏版**：手机里的照片和视频直接在电视上全屏看，用遥控器就能操作。详见 [安卓 TV 版](#安卓-tv-版)。
- **NAS 常驻（可选）**：在 NAS 或小主机上常驻一个节点，发文件的设备关机了，其他设备照样能取到文件。详见 [Docker Compose 部署（NAS / 服务器）](#docker-compose-部署nas--服务器)。
- **AI 直接发到手机（桌面版）**：Claude Code、Cursor 等 AI 工具做完事，可以把结果和文件直接推到你手机上。详见 [AI 集成](#ai-集成桌面端)。

## 界面预览

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/screenshots/pairing-qr.png" alt="扫码配对" width="100%" /><br />
      <sub><b>扫码即可加入你的设备群</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/devices.png" alt="已配对设备" width="100%" /><br />
      <sub><b>哪些设备在线、连接快不快，一眼看清</b></sub>
    </td>
  </tr>
</table>

## 安卓 TV 版

同一个安卓安装包，装在 Android TV、智能电视或电视盒子上，会自动变成为遥控器设计的电视界面。

<img src="docs/screenshots/tv-messages-zh.png" alt="TailChat 安卓 TV 版消息界面" width="100%" />

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/screenshots/tv-pair-zh.png" alt="电视上的配对二维码" width="100%" /><br />
      <sub><b>电视没有摄像头？用手机扫电视上的码</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/tv-devices-zh.png" alt="电视上的设备列表" width="100%" /><br />
      <sub><b>家里的设备都在这里</b></sub>
    </td>
  </tr>
</table>

- 手机、电脑发来的照片和视频，在电视上全屏看，还能幻灯片播放。
- 收到的 APK 下载完会直接弹出安装，给电视装应用更省事。
- 安装方法：下载 [Releases](https://github.com/jae-jae/tailchat/releases/latest) 里的 `TailChat-<版本>-android-tv.apk`，用 U 盘或 `adb install` 装到电视上。

## 下载

| 平台 | 下载 |
| --- | --- |
| **iPhone / iPad**（iOS 17+） | [App Store](https://apps.apple.com/app/id6845945222) |
| **Android 手机**（8.0+） | [`.apk`](https://github.com/jae-jae/tailchat/releases/latest) |
| **安卓电视 / 盒子** | [`-android-tv.apk`](https://github.com/jae-jae/tailchat/releases/latest) |
| **macOS** | [`.dmg`](https://github.com/jae-jae/tailchat/releases/latest) |
| **Windows** | [`-setup.exe`](https://github.com/jae-jae/tailchat/releases/latest) |
| **Linux** | [`.deb` / `.rpm` / `.tar.gz`](https://github.com/jae-jae/tailchat/releases/latest) |
| **NAS / 服务器** | [Docker（`ghcr.io/jae-jae/tailchat`）](#docker-compose-部署nas--服务器) · [`tailchat-headless`](https://github.com/jae-jae/tailchat/releases/latest) |

**开始使用**：在第一台设备上点「配对」显示二维码，用另一台设备扫一下，就连上了。之后再加设备，扫任意一台已连上的设备即可。

## AI 集成（桌面端）

在桌面端「设置 → AI」打开本地 AI 服务后，AI 工具就能把文字和文件发到你的所有设备。它只能发送，不能读取你的聊天记录。

- **MCP**：在「设置 → AI」一键复制 MCP 配置，粘贴到 Claude Code、Cursor、Claude Desktop 等工具里。
- **命令行**：`tailchat send "构建完成"`，或 `tailchat send -f ./report.pdf`。
- **Agent Skill**：`npx skills add jae-jae/tailchat --skill tailchat-send`。

## Docker Compose 部署（NAS / 服务器）

可以使用发布到 GitHub Container Registry 的多架构镜像 `ghcr.io/jae-jae/tailchat:latest`（支持 `linux/amd64`、`linux/arm64`），在 NAS、树莓派或 Linux 服务器上快速部署常驻缓存节点。

保存为 `docker-compose.yml`（仓库根目录已附带同名文件）：

```yaml
services:
  tailchat:
    image: ghcr.io/jae-jae/tailchat:latest
    container_name: tailchat-headless
    restart: unless-stopped
    # Linux / NAS 推荐开启，支持局域网满速直连；
    # macOS / Windows Docker Desktop 请删除这一行。
    network_mode: host
    volumes:
      - ./data:/data
    command:
      - -name=HomeNAS
      - -auto-download-mb=200
```

首次部署与配对：

```bash
# 1. 使用其他设备生成的配对码加入现有设备群
#    （看到日志打印 "joined group ... successfully" 后按 Ctrl+C 退出）
docker compose run --rm tailchat -name=HomeNAS -join="tailchat-pair://..."

# 2. 以后台常驻模式启动
docker compose up -d
```

如果想从服务端直接发起一个新设备群，把 `-join="..."` 换成 `-pair`，即可在终端打印一次性配对码供其他设备加入。

## 从源码构建

需要 Go 1.27.4+：

```bash
go build -o ./tailchat ./cmd/tailchat                    # 桌面端
go build -o ./tailchat-headless ./cmd/tailchat-headless  # NAS / 服务器常驻节点
go tool mygo build -platform android                     # Android（手机 + 电视）
go test ./...
```

TailChat 用 [MyGo](https://github.com/egoist/mygo) 绘制原生界面，通过 [Tailscale Tailcat](https://github.com/tailscale/tailcat) 的 WireGuard 隧道在设备之间点对点连接。

## License

[MIT](LICENSE) © 2026 [jae-jae](https://github.com/jae-jae)

本项目认可并支持 [LINUX DO 社区](https://linux.do)。
