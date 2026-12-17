<div align="center">

<img src="docs/assets/icon.png" alt="TailChat" width="112" />

# TailChat

**Send text and files between your phone, computer, and TV — instantly**

No account, no cloud. Original photos and files, straight to your other devices.

[![Release](https://img.shields.io/github/v/release/jae-jae/tailchat?color=0A84FF)](https://github.com/jae-jae/tailchat/releases/latest)
[![App Store](https://img.shields.io/badge/App%20Store-iOS%20%26%20iPadOS-0D96F6?logo=apple&logoColor=white)](https://apps.apple.com/app/id6845945222)
[![Android](https://img.shields.io/badge/Android-Phone%20%26%20TV-3DDC84?logo=android&logoColor=white)](https://github.com/jae-jae/tailchat/releases/latest)
[![License: MIT](https://img.shields.io/badge/License-MIT-22C55E.svg)](LICENSE)

English | [简体中文](README.zh-CN.md)

<br />

<img src="docs/screenshots/hero.png" alt="TailChat desktop in light and dark mode" width="100%" />

</div>

---

## Why TailChat

- You want photos and videos from your phone on your computer, but messengers and cloud drives make you sign in, compress your files, and cap their size.
- There's no good AirDrop between iPhone and Windows, or Android and Mac.
- You copied a link or some text on your computer and want it on your phone right now.
- You want the photos and videos on your phone up on the living-room TV.

TailChat links all your own devices into one private group. Whatever you send there shows up on every device right away.

## Features

- **Every platform**: iPhone / iPad, Android phones, Android TV, Mac, Windows, and Linux all talk to each other.
- **Pair by QR, no account**: scan a QR code to add a device, and from then on all your devices stay connected. No sign-up, and no server keeps your data.
- **Original quality**: photos and videos are never compressed, multi-GB files are fine, and interrupted transfers pick up where they left off.
- **Fast, from anywhere**: devices on the same Wi‑Fi connect directly for full speed, and they still find each other on different networks. End-to-end encrypted.
- **One timeline on every device**: text arrives instantly; split topics into channels (say, "Work" and "Home") and search your history anytime.
- **Big-screen TV app**: watch your phone's photos and videos fullscreen on the TV, all with the remote. See [Android TV](#android-tv).
- **Always-on NAS (optional)**: run a node on a NAS or mini PC so files stay available even when the device that sent them is off. See [Docker Compose (NAS / server)](#docker-compose-nas--server).
- **AI sends to your phone (desktop)**: let Claude Code, Cursor, and other AI tools push results and files straight to your phone. See [AI integration](#ai-integration-desktop).

## Screenshots

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/screenshots/pairing-qr.png" alt="QR code pairing" width="100%" /><br />
      <sub><b>Scan once to join your device group</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/devices.png" alt="Paired devices" width="100%" /><br />
      <sub><b>See which devices are online and how well they're connected</b></sub>
    </td>
  </tr>
</table>

## Android TV

The same Android app turns into a TV interface built for the remote when you install it on an Android TV, smart TV, or TV box.

<img src="docs/screenshots/tv-messages-en.png" alt="TailChat on Android TV: message timeline" width="100%" />

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/screenshots/tv-pair-en.png" alt="Pairing QR code on the TV" width="100%" /><br />
      <sub><b>No camera on the TV? Scan its code with your phone</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/tv-devices-en.png" alt="Device list on the TV" width="100%" /><br />
      <sub><b>All your devices in one place</b></sub>
    </td>
  </tr>
</table>

- Photos and videos from your phone or computer open fullscreen on the TV, with a slideshow.
- APKs you receive offer to install as soon as they finish downloading, so putting apps on the TV is easy.
- To install, grab `TailChat-<version>-android-tv.apk` from [Releases](https://github.com/jae-jae/tailchat/releases/latest) and sideload it with a USB drive or `adb install`.

## Download

| Platform | Download |
| --- | --- |
| **iPhone / iPad** (iOS 17+) | [App Store](https://apps.apple.com/app/id6845945222) |
| **Android phone** (8.0+) | [`.apk`](https://github.com/jae-jae/tailchat/releases/latest) |
| **Android TV / TV box** | [`-android-tv.apk`](https://github.com/jae-jae/tailchat/releases/latest) |
| **macOS** | [`.dmg`](https://github.com/jae-jae/tailchat/releases/latest) |
| **Windows** | [`-setup.exe`](https://github.com/jae-jae/tailchat/releases/latest) |
| **Linux** | [`.deb` / `.rpm` / `.tar.gz`](https://github.com/jae-jae/tailchat/releases/latest) |
| **NAS / server** | [Docker (`ghcr.io/jae-jae/tailchat`)](#docker-compose-nas--server) · [`tailchat-headless`](https://github.com/jae-jae/tailchat/releases/latest) |

**Getting started**: tap **Pair** on your first device to show a QR code, then scan it from the second one. To add more devices later, scan the code from any device that's already connected.

## AI integration (desktop)

Turn on the local AI service in **Settings → AI** on the desktop app, and AI tools can send text and files to all your devices. They can only send; they can't read your history.

- **MCP**: copy the MCP config from **Settings → AI** into Claude Code, Cursor, Claude Desktop, and similar tools.
- **CLI**: `tailchat send "Build ready"` or `tailchat send -f ./report.pdf`.
- **Agent Skill**: `npx skills add jae-jae/tailchat --skill tailchat-send`.

## Docker Compose (NAS / server)

Run an always-on headless node on a NAS, Raspberry Pi, or Linux server using the multi-arch image (`linux/amd64`, `linux/arm64`) published to GitHub Container Registry (`ghcr.io/jae-jae/tailchat:latest`).

Save this as `docker-compose.yml` (also included at the root of this repo):

```yaml
services:
  tailchat:
    image: ghcr.io/jae-jae/tailchat:latest
    container_name: tailchat-headless
    restart: unless-stopped
    # Recommended on Linux / NAS for full-speed LAN direct transfers.
    # Remove this line on macOS / Windows Docker Desktop.
    network_mode: host
    volumes:
      - ./data:/data
    command:
      - -name=HomeNAS
      - -auto-download-mb=200
```

First-time setup:

```bash
# 1. Join your existing device group with a pairing code from another device
#    (press Ctrl+C after the log prints "joined group ... successfully")
docker compose run --rm tailchat -name=HomeNAS -join="tailchat-pair://..."

# 2. Start the node in the background
docker compose up -d
```

To bootstrap a brand-new group from the server instead, replace `-join="..."` with `-pair` to print a one-time pairing code.

## Build from source

Requires Go 1.27.4+:

```bash
go build -o ./tailchat ./cmd/tailchat                    # desktop app
go build -o ./tailchat-headless ./cmd/tailchat-headless  # always-on NAS / server node
go tool mygo build -platform android                     # Android (phone + TV)
go test ./...
```

TailChat draws its native UI with [MyGo](https://github.com/egoist/mygo) and connects devices peer-to-peer over [Tailscale Tailcat](https://github.com/tailscale/tailcat) WireGuard tunnels.

## License

[MIT](LICENSE) © 2026 [jae-jae](https://github.com/jae-jae)

This project proudly supports and recognizes the [LINUX DO community](https://linux.do).
