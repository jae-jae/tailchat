---
name: tailchat-send
description: Send text snippets, summaries, links, or local files from an AI assistant directly into a running TailChat desktop app so they sync P2P to the user's phone and paired devices. Use when the user asks to send text, notes, code, screenshots, builds, or files to TailChat or to their phone via TailChat.
---

# TailChat Desktop Send (Write-Only)

Use this skill to push text messages or local files into a running TailChat desktop instance on the local machine. TailChat immediately displays the message in the timeline and syncs it P2P to the user's paired devices (iPhone, Android, other desktops).

> **Scope:** Send-only (`send_text` and `send_file`). Reading history, searching, deleting messages, and pairing management are intentionally not exposed.

## Prerequisites

1. **TailChat desktop** must be running on this machine.
2. Enable **Settings → AI → Enable local AI service** (binds `127.0.0.1:19842` by default and writes an owner-only `0600` discovery file `ai-api.json` inside TailChat's config directory).

## Option 1: MCP Tools (Recommended for Claude Code / Cursor / Codex / Claude Desktop)

If the `tailchat` MCP server is connected (either via Streamable HTTP `http://127.0.0.1:19842/mcp` or stdio `tailchat mcp`):

- **Send text:** call `send_text` with `{"text": "..."}`
- **Send local file:** call `send_file` with `{"path": "/absolute/path/to/file"}`

Copy the ready-to-use MCP JSON config directly from **TailChat Desktop → Settings → AI → Copy MCP Config (JSON)**.

## Option 2: CLI (`tailchat send`)

On macOS (`/Applications/TailChat.app/Contents/MacOS/tailchat` or `tailchat` on `$PATH`) and Linux (`tailchat`), the CLI automatically discovers the running desktop endpoint and bearer token from `ai-api.json`:

```bash
# Send short text
tailchat send "Build finished and verified."

# Pipe multi-line text / Markdown from stdin
cat release-notes.md | tailchat send -

# Send one or more local files (relative paths are resolved automatically)
tailchat send --file ./dist/app.apk
tailchat send -f ./report.pdf -f ./screenshot.png

# Machine-readable JSON output
tailchat send --json "Hello from AI"
```

Optional overrides:
- `--data-dir <dir>` to target a custom TailChat data directory
- `TAILCHAT_API_URL` and `TAILCHAT_API_TOKEN` environment variables

## Option 3: Local HTTP API (`curl`)

All write endpoints require `Authorization: Bearer <token>` and strictly accept loopback requests (`127.0.0.1` / `localhost`, no browser `Origin` header):

```bash
# Send text
curl -sS -X POST http://127.0.0.1:19842/api/v1/send/text \
  -H "Authorization: Bearer $TAILCHAT_API_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"text":"Hello from AI"}'

# Send an existing local file (must be a regular file, not a directory)
curl -sS -X POST http://127.0.0.1:19842/api/v1/send/file \
  -H "Authorization: Bearer $TAILCHAT_API_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"path":"/absolute/path/to/file.pdf"}'
```

## Troubleshooting

- **"TailChat desktop is not running or AI integration is disabled"**: Ask the user to launch TailChat desktop and toggle **Settings → AI → Enable local AI service**.
- **HTTP 401**: Token was regenerated; re-copy the MCP JSON config or let `tailchat send` re-read `ai-api.json`.
- **File rejected**: Ensure the path points to an existing regular file (directories and special files are rejected).
