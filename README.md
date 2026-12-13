<div align="center">

<img src="docs/assets/icon.png" alt="TailChat" width="112" />

# TailChat

**Account-free, pure-Go native P2P file & text transfer across all your devices**

Built with [**MyGo**](https://github.com/egoist/mygo) GPU-native UI · [**Tailscale Tailcat**](https://github.com/tailscale/tailcat) userspace WireGuard tunnels

[![Release](https://img.shields.io/github/v/release/jae-jae/tailchat?color=0A84FF)](https://github.com/jae-jae/tailchat/releases/latest)
[![App Store](https://img.shields.io/badge/App%20Store-iOS%20%26%20iPadOS-0D96F6?logo=apple&logoColor=white)](https://apps.apple.com/app/id6845945222)
[![Android](https://img.shields.io/badge/Android-APK-3DDC84?logo=android&logoColor=white)](https://github.com/jae-jae/tailchat/releases/latest)
[![Android TV](https://img.shields.io/badge/Android%20TV-APK-3DDC84?logo=android&logoColor=white)](#android-tv)
[![Go](https://img.shields.io/badge/Go-1.27+-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![UI](https://img.shields.io/badge/UI-MyGo%20GPU%20Native-2563EB)](#highlights)
[![Transport](https://img.shields.io/badge/Transport-Tailscale%20Tailcat-0F172A)](#highlights)
[![License: MIT](https://img.shields.io/badge/License-MIT-22C55E.svg)](LICENSE)

English | [简体中文](README.zh-CN.md)

<br />

<img src="docs/screenshots/hero.png" alt="TailChat Light and Dark Overview" width="100%" />

</div>

---

## Highlights

- **Zero Accounts, Full-Mesh P2P**: Every device generates local WireGuard + Ed25519 keys with no central control plane. All paired devices share one unified timeline — instant text sync and on-demand or threshold-based file transfer.
- **4-Tier Intelligent Direct Transport**: Automatically selects the fastest encrypted path — **Custom Direct IP (TCP+mTLS)** → **Auto-Discovered LAN Direct (TCP+mTLS)** → **Tailcat UDP P2P Direct** → **DERP Relay**. Configure per-peer direct IPs inline inside the Devices popover for instant hot session upgrades, or hot-swap to your own `derper` / custom `DERPMapURL` at any time **without losing paired devices**.
- **QR Code Pairing, Mesh-Wide Sync**: Click **Pair** in the toolbar to generate a pure-Go QR code (with white quiet-zone preservation in dark mode) or copy the pairing code in one click. Signed membership events gossip across your group automatically; revoke any device anytime to sever its tunnel immediately.
- **Resumable Large-File Transfers & Rich Media Previews**: 1 MiB BLAKE3 content-addressed chunks with persistent bitmaps and automatic CAS reclamation — pause, resume, cancel, rate-limit, and pull concurrently across multiple online peers. Includes inline image thumbnails with fullscreen lightbox, inline audio playback, custom download folder, and one-click **Show in Folder**.
- **Pure-Go GPU-Native Client (Light/Dark & Bilingual)**: Zero Electron / WebView overhead. Features **Zen Popover (Light)** and **Zen Slate (Dark)** themes with `System / Light / Dark` live preview, auto-detected **English / 简体中文** UI, Floating Capsule composer, 4-tab Settings, platform-native window chrome (macOS traffic lights; two-tier `32px` titlebar + `48px` toolbar on Windows & Linux), system tray, global `Cmd/Ctrl+Shift+T` hotkey, drag-and-drop / clipboard paste, and SQLite WAL + FTS5 full-text search.
- **Signed Auto-Updater & Multi-Platform Releases**: Built-in signed in-app updater with delta updates and release notes (`Settings → About`), plus SHA-256 verified in-app Android APK updates and automated releases for Android, macOS, Windows, Linux, and headless nodes.
- **Android TV, Built for the Remote**: The same universal APK switches to a TV UI on Android TV and Android-based smart TVs / boxes — left navigation rail, chronological timeline, clear focus ring, and an on-screen hint bar for every remote key. Photos, videos, and files from your phone or computer land on the big screen; pair by scanning the TV's QR code with your phone. See [Android TV](#android-tv).
- **Headless Always-On Node & Mobile Extensions**: Ships with `tailchat-headless` for NAS / Mac mini / VPS caching, plus an Android foreground-service/share plugin and a pure-Swift iOS Share Extension.

## Screenshots

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/screenshots/pairing-qr.png" alt="QR Pairing (Dark Mode)" width="100%" /><br />
      <sub><b>QR Pairing & One-Click Copy (Zen Slate Dark)</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/devices.png" alt="Paired Devices & Custom Direct IP" width="100%" /><br />
      <sub><b>4-Tier Direct Paths & Inline Custom Direct IP</b></sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/screenshots/settings-general.png" alt="4-Tab Settings: Language & Theme" width="100%" /><br />
      <sub><b>4-Tab Settings: Bilingual & Light / Dark Theme Switcher</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/settings-derp.png" alt="Network Settings: LAN Direct & DERP Hot-Switch" width="100%" /><br />
      <sub><b>LAN Direct Listen & Self-Hosted DERP Hot-Switch</b></sub>
    </td>
  </tr>
</table>

## Android TV

The universal Android APK detects a TV automatically (Android TV / leanback devices, including Android-compatible smart screens) and switches to a UI redesigned for the remote: a left rail (**Messages · Channels · Devices · Pair Device · Settings**), a chronological message timeline, and a bottom hint bar showing what each key does. It also shows up in the TV launcher.

<table>
  <tr>
    <td align="center" colspan="2">
      <img src="docs/screenshots/tv-messages-en.png" alt="TailChat on Android TV: message timeline with photos, a text message with Copy, and a PDF receiving, focus ring on a photo" width="100%" /><br />
      <sub><b>Timeline for the remote: D-pad to browse, OK to open / copy, → for actions</b></sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/screenshots/tv-pair-en.png" alt="Android TV pairing page with QR code and three steps" width="100%" /><br />
      <sub><b>No camera needed: scan the TV's QR code with your phone</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/tv-devices-en.png" alt="Android TV devices page listing paired devices with connection paths" width="100%" /><br />
      <sub><b>Paired devices, connection paths & latency</b></sub>
    </td>
  </tr>
</table>

- **Install**: download `TailChat-<version>-android-tv.apk` (identical to the universal APK) from [GitHub Releases](https://github.com/jae-jae/tailchat/releases/latest) and sideload it with a USB drive + file manager or `adb install`, allowing *Install unknown apps* when prompted.
- **Pair**: open **Pair Device** on the TV and scan the QR code from TailChat on a paired phone or computer (or enter a pairing code).
- **Use**: photos and videos open fullscreen with slideshow; files download with progress, and downloaded APKs open the system installer automatically; send text with the system keyboard; press **OK** on a text message to copy it.

## Download & Quick Start

### Download Prebuilt Packages

Grab the latest signed desktop, Android APK, and headless binaries from [**GitHub Releases**](https://github.com/jae-jae/tailchat/releases/latest) (verified via `SHA256SUMS.txt`), or install the iOS & iPadOS app directly from the [**App Store**](https://apps.apple.com/app/id6845945222):

| Platform | Architectures | Packages |
| --- | --- | --- |
| **iOS / iPadOS** | iPhone & iPad (`iOS 17+`) | [**App Store**](https://apps.apple.com/app/id6845945222) |
| **Android** | Universal (`Android 8.0+`) | [`.apk` (GitHub Releases)](https://github.com/jae-jae/tailchat/releases/latest) |
| **Android TV** | Universal (`Android 8.0+`, TV / leanback) | [`-android-tv.apk` (GitHub Releases)](https://github.com/jae-jae/tailchat/releases/latest) · same APK, sideload |
| **macOS** | `arm64`, `amd64` | `.dmg`, `.tar.gz` |
| **Windows** | `amd64`, `arm64` | `-setup.exe` installer, portable `.zip` |
| **Linux** | `amd64`, `arm64` | `.deb`, `.rpm`, `.tar.gz` |
| **Headless CLI** | Linux / macOS / Windows | `tailchat-headless` `.tar.gz` / `.zip` |

Click **Pair** in the top-right corner of an existing device, then scan the QR code or paste the pairing code on a new device to join your mesh.

### Build from Source

Requires **Go 1.27.4+**.

```bash
# 1. Build desktop app & headless node
go build -o ./tailchat ./cmd/tailchat
go build -o ./tailchat-headless ./cmd/tailchat-headless

# 2. Launch desktop client (use distinct -data-dir to run multiple local instances)
./tailchat -data-dir ~/.tailchat -name "MacBook Pro"

# 3. Run the full test suite
go test -race ./...
```

<details>
<summary><b>Optional: Headless Always-On Node (NAS / Linux / VPS) & Mobile Builds</b></summary>

```bash
# Join your device group and auto-cache files up to 200 MB
./tailchat-headless \
  -data-dir ~/.tailchat-headless \
  -name "HomeNAS" \
  -join "tailchat-pair://..." \
  -auto-download-mb 200

# Or generate a one-time pairing code from a headless node
./tailchat-headless -data-dir ~/.tailchat-headless -name "HomeNAS" -pair

# Use a self-hosted derper node or custom DERPMap URL
./tailchat-headless -data-dir ~/.tailchat-headless -name "HomeNAS" -derp-host derp.example.com
```

For Android / iOS builds, see [`mygo.json`](mygo.json) and [`ios/ShareExtension/README.md`](ios/ShareExtension/README.md):

```bash
go tool mygo build -platform android
go tool mygo build -platform ios
```

</details>

## Desktop AI Integration (Send-Only)

TailChat Desktop includes an opt-in, loopback-only (`127.0.0.1`) AI integration so external AI tools (Claude Code, Cursor, Codex, Claude Desktop, local agents, or shell scripts) can push text or local files directly into TailChat and sync them to your phone and paired devices.

- Enable it in **Settings → AI → Enable local AI service** (off by default, protected by a 256-bit Bearer token + Host/Origin checks, send-only with no history read/delete access).
- **MCP (Streamable HTTP)**: Click **Copy MCP Config (JSON)** in **Settings → AI** (`POST http://127.0.0.1:19842/mcp`, exposing `send_text` and `send_file`).
- **MCP (Stdio proxy)**: Run `tailchat mcp` for stdio-only MCP clients.
- **CLI**:
  ```bash
  tailchat send "Build ready"
  cat notes.md | tailchat send -
  tailchat send -f ./dist/report.pdf
  ```
- **Agent Skill**: Install directly from GitHub via `npx skills add jae-jae/tailchat --skill tailchat-send` (source: [`skills/tailchat-send/SKILL.md`](skills/tailchat-send/SKILL.md)), or copy the one-click install prompt in **Settings → AI**.

## Project Structure

```text
cmd/
├── tailchat/             # MyGo desktop & mobile app entry point
└── tailchat-headless/    # Zero-UI always-on caching node CLI
internal/
├── model/                # Domain models, Ed25519 / BLAKE3 / ULID & contracts
├── store/                # SQLite WAL + FTS5 store & 1 MiB BLAKE3 chunk CAS
├── transport/            # Tailcat mesh, LAN/Custom-IP TCP+mTLS direct & yamux muxing
├── syncproto/            # Signed membership gossip, pairing, vector clock & downloader
├── aiapi/                # Desktop-only loopback AI REST API, Streamable HTTP & stdio MCP
├── updater/              # Signed in-app auto-updater, delta patches & release notes
└── ui/                   # MyGo GPU-native UI, Light/Dark themes, i18n, QR, media & tray
plugins/mobilebridge/     # Android (Kotlin) / iOS (Swift) native bridge plugin
ios/ShareExtension/       # Pure-Swift iOS Share Extension (zero Go dependency)
```

## License

[MIT](LICENSE) © 2026 [jae-jae](https://github.com/jae-jae)
