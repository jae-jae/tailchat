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

// Sender is the minimal write-only and channel-metadata slice of model.AppAPI
// used by the AI integration server.
type Sender interface {
	Identity() model.LocalIdentity
	ListChannels() ([]model.Channel, error)
	SendTextInChannel(ctx context.Context, channelID, text string) (*model.Message, error)
	SendFileInChannel(ctx context.Context, channelID, filePath string) (*model.Message, error)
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
	CLIPath   string `json:"cli_path,omitempty"`
	UpdatedAt int64  `json:"updated_at"`
}

// ChannelInfo describes a joined TailChat channel exposed via read-only metadata endpoints.
type ChannelInfo struct {
	ChannelID   string `json:"channel_id"`
	Name        string `json:"name"`
	IsDefault   bool   `json:"is_default"`
	MemberCount int    `json:"member_count"`
}

// ChannelsResponse is returned by GET /api/v1/channels.
type ChannelsResponse struct {
	OK       bool          `json:"ok"`
	Channels []ChannelInfo `json:"channels"`
}

// SendTextRequest is the JSON request body for POST /api/v1/send/text.
type SendTextRequest struct {
	Text    string `json:"text"`
	Channel string `json:"channel,omitempty"`
}

// SendFileRequest is the JSON request body for POST /api/v1/send/file.
type SendFileRequest struct {
	Path    string `json:"path"`
	Channel string `json:"channel,omitempty"`
}

// SendResult is returned on successful text or file delivery.
type SendResult struct {
	OK          bool   `json:"ok"`
	MsgID       string `json:"msg_id"`
	ChannelID   string `json:"channel_id,omitempty"`
	ChannelName string `json:"channel_name,omitempty"`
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

const (
	// DefaultSkillRepo is the GitHub repository hosting the official tailchat-send skill.
	DefaultSkillRepo = "jae-jae/tailchat"
	// DefaultSkillName is the official Agent Skill directory name.
	DefaultSkillName = "tailchat-send"
	// DefaultSkillRepoURL is the public GitHub repository URL.
	DefaultSkillRepoURL = "https://github.com/jae-jae/tailchat"
	// DefaultSkillRawURL is the raw GitHub URL of skills/tailchat-send/SKILL.md.
	DefaultSkillRawURL = "https://raw.githubusercontent.com/jae-jae/tailchat/main/skills/tailchat-send/SKILL.md"
)

// InstallSkillPrompt builds a one-line copy-and-paste prompt that instructs any AI
// assistant to install the official tailchat-send skill directly from GitHub.
func InstallSkillPrompt(lang string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh") {
		return "请帮我安装这个 Skill：" + DefaultSkillRawURL
	}
	return "Please install this skill: " + DefaultSkillRawURL
}
