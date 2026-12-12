---
name: tailchat-send
description: Send text messages, summaries, links, code snippets, screenshots, or local files from an AI assistant directly into the user's running TailChat desktop app so they sync P2P to their phone and paired devices. Use whenever the user asks to send text or files to TailChat or to their phone via TailChat.
---

# TailChat Desktop Send (Write-Only)

Use this skill to push text messages or local files into a running **TailChat** desktop app on the local machine. TailChat displays the item immediately and syncs it P2P to the user's paired devices (iPhone, Android, and other desktops).

> **Scope:** Send-only (`send_text` and `send_file`). Reading history, searching, deleting messages, and pairing management are intentionally disabled.

## Prerequisites

1. **TailChat desktop** is running on this machine.
2. **Settings → AI → Enable local AI service** is turned on.
   - Default loopback endpoint: `http://127.0.0.1:19842`
   - Runtime discovery file (`0600`, auto-updated when enabled or token rotated):
     - **macOS:** `~/Library/Application Support/tailchat/ai-api.json`
     - **Linux:** `~/.config/tailchat/ai-api.json` (or `$XDG_CONFIG_HOME/tailchat/ai-api.json`)
     - **Windows:** `%APPDATA%\tailchat\ai-api.json`

## Option 1: MCP Tools (if `tailchat` MCP server is connected)

- **Send text:** call `send_text` with `{"text": "..."}`
- **Send local file:** call `send_file` with `{"path": "/absolute/path/to/file"}`

## Option 2: CLI (`tailchat send`, macOS / Linux)

The CLI automatically reads `url` and `token` from `ai-api.json` (no manual token setup needed). Check `tailchat` on `$PATH` or `/Applications/TailChat.app/Contents/MacOS/tailchat` on macOS:

```bash
# Send text
tailchat send "Build finished and verified."

# Pipe multi-line text or Markdown from stdin
cat release-notes.md | tailchat send -

# Send one or more local files (relative paths are resolved automatically)
tailchat send -f ./dist/app.apk
tailchat send -f ./report.pdf -f ./screenshot.png

# Structured JSON output
tailchat send --json "Hello from AI"
```

## Option 3: Local Loopback HTTP API (macOS / Linux / Windows)

Read `url` and `token` dynamically from `ai-api.json` (never hardcode the bearer token in scripts or skills):

```bash
# Example on macOS (adjust ai-api.json path on Linux/Windows)
DISC="$HOME/Library/Application Support/tailchat/ai-api.json"
API_URL=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["url"])' "$DISC")
API_TOKEN=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["token"])' "$DISC")

# Send text
curl -sS -X POST "$API_URL/api/v1/send/text" \
  -H "Authorization: Bearer $API_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"text":"Hello from AI"}'

# Send an existing regular file (absolute path required)
curl -sS -X POST "$API_URL/api/v1/send/file" \
  -H "Authorization: Bearer $API_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"path":"/absolute/path/to/file.pdf"}'
```

## Troubleshooting

- **`ai-api.json` missing or connection refused:** Ask the user to launch TailChat desktop and enable **Settings → AI → Enable local AI service**.
- **HTTP 401:** Re-read `ai-api.json` (the user may have regenerated the token).
- **HTTP 400 on `send/file`:** Ensure `path` is an absolute path to an existing regular file (directories and special files are rejected).
