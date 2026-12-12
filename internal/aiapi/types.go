package aiapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"tailchat/internal/model"
)

const (
	// DefaultPort is the default loopback TCP port for local AI integration.
	DefaultPort = model.DefaultAIAPIPort

	// MaxRequestBodyBytes bounds HTTP JSON payloads accepted by the local AI server.
	MaxRequestBodyBytes = 2 << 20 // 2 MiB

	// MaxTextBytes caps a single text message sent through AI integration.
	MaxTextBytes = 1 << 20 // 1 MiB

	// DiscoveryFileName stores runtime endpoint and token metadata under TailChat's dataDir.
	DiscoveryFileName = "ai-api.json"

	// EnvAPIURL and EnvAPIToken optionally override discovery for CLI and stdio MCP callers.
	EnvAPIURL   = "TAILCHAT_API_URL"
	EnvAPIToken = "TAILCHAT_API_TOKEN"
)

// Sender is the minimal write-only slice of model.AppAPI used by the AI integration server.
type Sender interface {
	SendText(ctx context.Context, text string) (*model.Message, error)
	SendFile(ctx context.Context, filePath string) (*model.Message, error)
	PeerStatuses() []model.PeerConnStatus
}

// Options configures a local AI integration server instance.
type Options struct {
	DataDir  string
	Version  string
	OnChange func(Status)
}

// Status describes the live state of the desktop AI integration server.
type Status struct {
	Enabled   bool   `json:"enabled"`
	Running   bool   `json:"running"`
	Port      int    `json:"port"`
	URL       string `json:"url,omitempty"`
	MCPURL    string `json:"mcp_url,omitempty"`
	Token     string `json:"token,omitempty"`
	LastError string `json:"last_error,omitempty"`
}

// DiscoveryInfo is written to <dataDir>/ai-api.json (0600) while the local AI server runs.
type DiscoveryInfo struct {
	URL       string `json:"url"`
	MCPURL    string `json:"mcp_url"`
	Token     string `json:"token"`
	Port      int    `json:"port"`
	PID       int    `json:"pid"`
	UpdatedAt int64  `json:"updated_at"`
}

// SendTextRequest is the JSON request body for POST /api/v1/send/text.
type SendTextRequest struct {
	Text string `json:"text"`
}

// SendFileRequest is the JSON request body for POST /api/v1/send/file.
type SendFileRequest struct {
	Path string `json:"path"`
}

// SendResult is returned on successful text or file delivery.
type SendResult struct {
	OK          bool   `json:"ok"`
	MsgID       string `json:"msg_id"`
	Kind        string `json:"kind"`
	FileName    string `json:"file_name,omitempty"`
	FileSize    int64  `json:"file_size,omitempty"`
	MimeType    string `json:"mime_type,omitempty"`
	BlobHash    string `json:"blob_hash,omitempty"`
	AuthorName  string `json:"author_name,omitempty"`
	CreatedAt   int64  `json:"created_at"`
	OnlinePeers int    `json:"online_peers"`
}

// ErrorResponse is the standard JSON error payload for REST endpoints.
type ErrorResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

// GenerateToken returns a cryptographically random 256-bit bearer token prefixed with "tc_".
func GenerateToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate AI token: %w", err)
	}
	return "tc_" + hex.EncodeToString(raw[:]), nil
}

// MaskToken obscures the middle of a bearer token for safe UI display.
func MaskToken(token string) string {
	tok := strings.TrimSpace(token)
	if tok == "" {
		return ""
	}
	if len(tok) <= 12 {
		return "••••••••"
	}
	return tok[:7] + "••••••••" + tok[len(tok)-4:]
}

// MCPConfigJSON formats a ready-to-paste Streamable HTTP MCP client config block.
func MCPConfigJSON(mcpURL, token string) string {
	cfg := map[string]any{
		"mcpServers": map[string]any{
			"tailchat": map[string]any{
				"url": mcpURL,
				"headers": map[string]string{
					"Authorization": "Bearer " + token,
				},
			},
		},
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return ""
	}
	return string(raw)
}

// CLISendExample returns a shell-ready CLI snippet for sending text or files.
func CLISendExample(execPath string) string {
	bin := strings.TrimSpace(execPath)
	if bin == "" {
		bin = "tailchat"
	} else if strings.ContainsAny(bin, " \t") {
		bin = fmt.Sprintf("%q", bin)
	}
	return fmt.Sprintf("%s send \"Hello from AI\"", bin)
}

// CurlSendExample returns a shell-ready curl snippet for POST /api/v1/send/text.
func CurlSendExample(baseURL, token string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = fmt.Sprintf("http://127.0.0.1:%d", DefaultPort)
	}
	return fmt.Sprintf(
		"curl -sS -X POST %s/api/v1/send/text \\\n  -H \"Authorization: Bearer %s\" \\\n  -H \"Content-Type: application/json\" \\\n  -d '{\"text\":\"Hello from AI\"}'",
		base,
		strings.TrimSpace(token),
	)
}

// InstallSkillPrompt builds a self-contained copy-and-paste prompt that users can send
// to any AI assistant (Claude Code, Codex, Cursor, Antigravity, etc.) to automatically
// install the tailchat-send skill. It deliberately avoids embedding the raw bearer token,
// relying instead on dynamic discovery from <dataDir>/ai-api.json so token rotations never
// break the installed skill.
func InstallSkillPrompt(lang, execPath, dataDir string, port int) string {
	if port < 1024 || port > 65535 {
		port = DefaultPort
	}
	cliCmd := strings.TrimSpace(execPath)
	if cliCmd == "" {
		cliCmd = "tailchat"
	} else if strings.ContainsAny(cliCmd, " \t") {
		cliCmd = fmt.Sprintf("%q", cliCmd)
	}
	discPath := DiscoveryPath(dataDir)
	if strings.TrimSpace(dataDir) == "" {
		discPath = "<TailChat dataDir>/ai-api.json"
	}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)

	skillContent := fmt.Sprintf(`---
name: tailchat-send
description: Send text messages, summaries, links, code snippets, or local files from an AI assistant to the user's running TailChat desktop app so they sync P2P to their phone and paired devices. Use whenever the user asks to send text or files to TailChat or to their phone via TailChat.
---

# TailChat Send (Write-Only)

Push text or local files into the user's running TailChat desktop app (send-only; history reading and deletion are disabled).

## Runtime Endpoint

- Discovery file (0600, auto-updated when TailChat AI service is enabled): %s
- Default loopback base URL: %s
- Local CLI executable: %s

## Preferred: CLI (macOS / Linux)

The CLI automatically reads the live URL and Bearer token from ai-api.json:

`+"```bash"+`
# Send text
%s send "Your message text"

# Send multi-line text / Markdown from stdin
cat summary.md | %s send -

# Send one or more local files (relative paths are resolved automatically)
%s send -f /path/to/file.pdf
`+"```"+`

## Fallback: Local Loopback HTTP API (macOS / Linux / Windows)

Read `+"`url`"+` and `+"`token`"+` dynamically from `+"`%s`"+` (never hardcode the token):

- Send text: `+"`POST <url>/api/v1/send/text`"+` with `+"`Authorization: Bearer <token>`"+` and JSON `+"`{\"text\":\"...\"}`"+`
- Send file: `+"`POST <url>/api/v1/send/file`"+` with `+"`Authorization: Bearer <token>`"+` and JSON `+"`{\"path\":\"/absolute/path/to/file\"}`"+` (must be an existing regular file with an absolute path)

## Error Handling

- If ai-api.json is missing or connection is refused, ask the user to open TailChat desktop and enable Settings -> AI -> Enable local AI service.`,
		discPath, baseURL, cliCmd, cliCmd, cliCmd, cliCmd, discPath)

	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh") {
		return fmt.Sprintf(
			"请帮我安装 TailChat 的发送 Skill（名称：`tailchat-send`），以后当我说「发到 TailChat」或「发到手机」时，使用这个 Skill 把文本或本地文件发送到我本机运行的 TailChat 桌面端。\n\n"+
				"请按以下步骤自动完成安装：\n"+
				"1. 在你当前使用的 AI 客户端标准 Skills 目录下创建 `tailchat-send/SKILL.md`（例如 `~/.claude/skills/tailchat-send/SKILL.md`、`~/.agents/skills/tailchat-send/SKILL.md`、`~/.codex/skills/tailchat-send/SKILL.md` 或 `~/.gemini/skills/tailchat-send/SKILL.md`，优先安装到当前工具会自动加载的目录）。\n"+
				"2. 将下方完整内容写入 `tailchat-send/SKILL.md`（不要硬编码 Token，运行时动态读取 `%s`）：\n\n"+
				"````markdown\n%s\n````\n\n"+
				"3. 安装完成后告诉我写入的文件路径即可。",
			discPath,
			skillContent,
		)
	}

	return fmt.Sprintf(
		"Install the TailChat send skill (`tailchat-send`) so that whenever I ask to send text or files to TailChat or my phone, you use it to push them to my running TailChat desktop app.\n\n"+
			"Please complete the installation automatically:\n"+
			"1. Create `tailchat-send/SKILL.md` in your standard skills directory (e.g. `~/.claude/skills/tailchat-send/SKILL.md`, `~/.agents/skills/tailchat-send/SKILL.md`, `~/.codex/skills/tailchat-send/SKILL.md`, or `~/.gemini/skills/tailchat-send/SKILL.md` — pick the directory your harness loads automatically).\n"+
			"2. Write the exact content below into `tailchat-send/SKILL.md` (do not hardcode any bearer token; read `%s` dynamically at runtime):\n\n"+
			"````markdown\n%s\n````\n\n"+
			"3. Reply with the installed file path when done.",
		discPath,
		skillContent,
	)
}
