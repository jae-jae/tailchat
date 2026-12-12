package aiapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrOffline is returned when the running desktop AI integration endpoint cannot be located or reached.
var ErrOffline = errors.New("TailChat desktop is not running or AI integration is disabled (enable it in TailChat Settings -> AI)")

// ResolveEndpoint locates the active local AI integration endpoint using environment
// overrides (TAILCHAT_API_URL / TAILCHAT_API_TOKEN) or <dataDir>/ai-api.json.
func ResolveEndpoint(dataDir string) (DiscoveryInfo, error) {
	envURL := strings.TrimRight(strings.TrimSpace(os.Getenv(EnvAPIURL)), "/")
	envTok := strings.TrimSpace(os.Getenv(EnvAPIToken))

	if envURL != "" && envTok != "" {
		return DiscoveryInfo{
			URL:    envURL,
			MCPURL: envURL + "/mcp",
			Token:  envTok,
		}, nil
	}

	disc, err := ReadDiscovery(dataDir)
	if err != nil {
		if envURL != "" || envTok != "" {
			return DiscoveryInfo{}, fmt.Errorf("%w (partial environment override set, missing %s)", ErrOffline, missingEnvName(envURL, envTok))
		}
		return DiscoveryInfo{}, ErrOffline
	}
	if envURL != "" {
		disc.URL = envURL
		disc.MCPURL = envURL + "/mcp"
	}
	if envTok != "" {
		disc.Token = envTok
	}
	return disc, nil
}

func missingEnvName(url, tok string) string {
	if url == "" {
		return EnvAPIURL
	}
	return EnvAPIToken
}

// Client calls a running TailChat desktop AI integration server over loopback HTTP.
type Client struct {
	BaseURL    string
	MCPURL     string
	Token      string
	HTTPClient *http.Client
}

// NewClient creates a loopback HTTP client targeting info.
func NewClient(info DiscoveryInfo) *Client {
	base := strings.TrimRight(strings.TrimSpace(info.URL), "/")
	mcpURL := strings.TrimSpace(info.MCPURL)
	if mcpURL == "" && base != "" {
		mcpURL = base + "/mcp"
	}
	return &Client{
		BaseURL: base,
		MCPURL:  mcpURL,
		Token:   strings.TrimSpace(info.Token),
		HTTPClient: &http.Client{
			Transport: &http.Transport{
				DialContext: (&net.Dialer{
					Timeout: 5 * time.Second,
				}).DialContext,
				ResponseHeaderTimeout: 0, // Allow large-file BLAKE3 ingest to complete under caller ctx.
			},
		},
	}
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{
		Transport: &http.Transport{
			DialContext: (&net.Dialer{
				Timeout: 5 * time.Second,
			}).DialContext,
		},
	}
}

func wrapTransportErr(ctx context.Context, err error) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("request timed out: %w", err)
	}
	return fmt.Errorf("%w: %v", ErrOffline, err)
}

// ListChannels returns the joined channels reported by the running TailChat desktop app.
func (c *Client) ListChannels(ctx context.Context) ([]ChannelInfo, error) {
	var res ChannelsResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/channels", nil, &res); err != nil {
		return nil, err
	}
	return res.Channels, nil
}

// SendText sends a text message to the default channel of the running TailChat desktop app.
func (c *Client) SendText(ctx context.Context, text string) (*SendResult, error) {
	return c.SendTextInChannel(ctx, "", text)
}

// SendTextInChannel sends a text message to the specified channel (ID or name; empty = default).
func (c *Client) SendTextInChannel(ctx context.Context, channel, text string) (*SendResult, error) {
	var res SendResult
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/send/text", SendTextRequest{
		Text:    text,
		Channel: strings.TrimSpace(channel),
	}, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// SendFile resolves filePath to an absolute path and sends it to the default channel.
func (c *Client) SendFile(ctx context.Context, filePath string) (*SendResult, error) {
	return c.SendFileInChannel(ctx, "", filePath)
}

// SendFileInChannel resolves filePath to an absolute path and sends it to the specified channel (ID or name; empty = default).
func (c *Client) SendFileInChannel(ctx context.Context, channel, filePath string) (*SendResult, error) {
	p := strings.TrimSpace(filePath)
	if p == "" {
		return nil, errors.New("file path is empty")
	}
	if !filepath.IsAbs(p) {
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, fmt.Errorf("resolve absolute path %q: %w", p, err)
		}
		p = abs
	}
	var res SendResult
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/send/file", SendFileRequest{
		Path:    p,
		Channel: strings.TrimSpace(channel),
	}, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *Client) doJSON(ctx context.Context, method, endpoint string, payload, dst any) error {
	var bodyReader io.Reader
	if payload != nil {
		rawBody, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(rawBody)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+endpoint, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return wrapTransportErr(ctx, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxRequestBodyBytes))
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		var errResp ErrorResponse
		if json.Unmarshal(body, &errResp) == nil && strings.TrimSpace(errResp.Error) != "" {
			return fmt.Errorf("tailchat api (%d): %s", resp.StatusCode, errResp.Error)
		}
		return fmt.Errorf("tailchat api returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// ForwardMCP forwards a raw JSON-RPC request to the desktop Streamable HTTP MCP endpoint.
func (c *Client) ForwardMCP(ctx context.Context, rawReq []byte) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.MCPURL, bytes.NewReader(rawReq))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, 0, wrapTransportErr(ctx, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxRequestBodyBytes))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("read MCP response: %w", err)
	}
	return body, resp.StatusCode, nil
}
