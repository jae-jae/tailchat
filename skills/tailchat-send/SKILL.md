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
   - When enabled, TailChat writes an owner-only (`0600`) runtime discovery file `ai-api.json` at the OS standard config directory (auto-updated whenever the port or token changes):
     - **macOS:** `~/Library/Application Support/tailchat/ai-api.json`
     - **Linux:** `~/.config/tailchat/ai-api.json` (or `$XDG_CONFIG_HOME/tailchat/ai-api.json`)
     - **Windows:** `%APPDATA%\tailchat\ai-api.json`
   - Contents include `url`, `mcp_url`, `token`, `port`, `pid`, and `cli_path`.

## Option 1: MCP Tools (if `tailchat` MCP server is already connected)

- **Send text:** call `send_text` with `{"text": "..."}`
- **Send local file:** call `send_file` with `{"path": "/absolute/path/to/file"}`

## Option 2: Local Loopback HTTP API via `ai-api.json` (Preferred Universal Method — macOS / Linux / Windows)

No CLI path or `$PATH` lookup required. Read `url` and `token` dynamically from `ai-api.json` at runtime (never hardcode the bearer token):

### macOS / Linux (`curl` + `python3`)

```bash
# Locate ai-api.json (macOS or Linux)
if [ -f "$HOME/Library/Application Support/tailchat/ai-api.json" ]; then
  DISC="$HOME/Library/Application Support/tailchat/ai-api.json"
else
  DISC="${XDG_CONFIG_HOME:-$HOME/.config}/tailchat/ai-api.json"
fi

# Send text (safely JSON-encoded via python3)
python3 - "$DISC" "Hello from AI" <<'PY'
import json, sys, urllib.request
cfg = json.load(open(sys.argv[1]))
body = json.dumps({"text": sys.argv[2]}).encode("utf-8")
req = urllib.request.Request(
    cfg["url"] + "/api/v1/send/text",
    data=body,
    headers={"Authorization": "Bearer " + cfg["token"], "Content-Type": "application/json"},
)
with urllib.request.urlopen(req) as resp:
    print(resp.read().decode("utf-8"))
PY

# Send an existing regular file (resolves to absolute path automatically)
python3 - "$DISC" "./report.pdf" <<'PY'
import json, os, sys, urllib.request
cfg = json.load(open(sys.argv[1]))
body = json.dumps({"path": os.path.abspath(sys.argv[2])}).encode("utf-8")
req = urllib.request.Request(
    cfg["url"] + "/api/v1/send/file",
    data=body,
    headers={"Authorization": "Bearer " + cfg["token"], "Content-Type": "application/json"},
)
with urllib.request.urlopen(req) as resp:
    print(resp.read().decode("utf-8"))
PY
```

### Windows (PowerShell)

```powershell
$cfg = Get-Content "$env:APPDATA\tailchat\ai-api.json" -Raw | ConvertFrom-Json
$headers = @{ Authorization = "Bearer $($cfg.token)" }

# Send text
Invoke-RestMethod -Method Post -Uri "$($cfg.url)/api/v1/send/text" `
  -Headers $headers -ContentType "application/json; charset=utf-8" `
  -Body (@{ text = "Hello from AI" } | ConvertTo-Json -Compress)

# Send local file (absolute path required)
$absPath = (Resolve-Path ".\report.pdf").Path
Invoke-RestMethod -Method Post -Uri "$($cfg.url)/api/v1/send/file" `
  -Headers $headers -ContentType "application/json; charset=utf-8" `
  -Body (@{ path = $absPath } | ConvertTo-Json -Compress)
```

## Option 3: CLI via `cli_path` from `ai-api.json` (macOS / Linux)

The running desktop app records its own executable path in `ai-api.json` under `cli_path`, so you never have to guess where TailChat is installed:

```bash
CLI=$(python3 -c 'import json,os,sys; p=os.path.expanduser("~/Library/Application Support/tailchat/ai-api.json"); p=p if os.path.exists(p) else os.path.expanduser("~/.config/tailchat/ai-api.json"); print(json.load(open(p)).get("cli_path","tailchat"))')

"$CLI" send "Build finished and verified."
cat release-notes.md | "$CLI" send -
"$CLI" send -f ./dist/app.apk
```

## Troubleshooting

- **`ai-api.json` missing or connection refused:** Ask the user to launch TailChat desktop and enable **Settings → AI → Enable local AI service**.
- **HTTP 401:** Re-read `ai-api.json` (the user may have regenerated the token).
- **HTTP 400 on `send/file`:** Ensure `path` is an absolute path to an existing regular file (directories and special files are rejected).
