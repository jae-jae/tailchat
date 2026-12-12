package aiapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const (
	mcpLatestProtocolVersion = "2025-03-26"
	mcpLegacyProtocolVersion = "2024-11-05"
)

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type mcpTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpCallToolResult struct {
	Content           []mcpTextContent `json:"content"`
	StructuredContent any              `json:"structuredContent,omitempty"`
	IsError           bool             `json:"isError,omitempty"`
}

// MCPTools returns the send-only + channel-metadata MCP tool definitions exposed by TailChat Desktop.
func MCPTools() []mcpToolSpec {
	return []mcpToolSpec{
		{
			Name:        "list_channels",
			Description: "List the TailChat channels this device belongs to (read-only channel metadata; does not expose message history).",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{},
				"additionalProperties": false,
			},
		},
		{
			Name:        "send_text",
			Description: "Send a text message into TailChat and sync it immediately to the channel's paired devices (e.g. iPhone, Android, other desktops).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"text": map[string]any{
						"type":        "string",
						"description": "Non-empty UTF-8 text content to send to TailChat.",
					},
					"channel": map[string]any{
						"type":        "string",
						"description": "Optional target channel ID or name (defaults to the default channel).",
					},
				},
				"required":             []string{"text"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "send_file",
			Description: "Send an existing local file on this machine into TailChat and sync it immediately to the channel's paired devices.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Absolute local file path on this machine to send to TailChat.",
					},
					"channel": map[string]any{
						"type":        "string",
						"description": "Optional target channel ID or name (defaults to the default channel).",
					},
				},
				"required":             []string{"path"},
				"additionalProperties": false,
			},
		},
	}
}

func negotiateMCPVersion(rawParams json.RawMessage) string {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if len(rawParams) > 0 && json.Unmarshal(rawParams, &p) == nil {
		switch strings.TrimSpace(p.ProtocolVersion) {
		case mcpLatestProtocolVersion, mcpLegacyProtocolVersion:
			return strings.TrimSpace(p.ProtocolVersion)
		}
	}
	return mcpLatestProtocolVersion
}

func buildMCPInitializeResult(rawParams json.RawMessage, version string) map[string]any {
	if strings.TrimSpace(version) == "" {
		version = "dev"
	}
	return map[string]any{
		"protocolVersion": negotiateMCPVersion(rawParams),
		"capabilities": map[string]any{
			"tools": map[string]any{},
		},
		"serverInfo": map[string]any{
			"name":    "tailchat",
			"version": version,
		},
		"instructions": "TailChat desktop send-only integration. Use list_channels to inspect joined channels, and send_text or send_file to push text or local files to a channel and sync to the user's paired devices.",
	}
}

func isJSONRPCNotification(req jsonRPCRequest) bool {
	trimmed := strings.TrimSpace(string(req.ID))
	return trimmed == "" || trimmed == "null"
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "MCP endpoint requires POST")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, MaxRequestBodyBytes)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("request body exceeds %d bytes limit", MaxRequestBodyBytes))
			return
		}
		writeJSON(w, http.StatusOK, jsonRPCResponse{
			JSONRPC: "2.0",
			Error:   &jsonRPCError{Code: -32700, Message: "failed to read request body"},
		})
		return
	}

	var req jsonRPCRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeJSON(w, http.StatusOK, jsonRPCResponse{
			JSONRPC: "2.0",
			Error:   &jsonRPCError{Code: -32700, Message: "parse error: " + err.Error()},
		})
		return
	}

	if req.JSONRPC != "" && req.JSONRPC != "2.0" {
		writeJSON(w, http.StatusOK, jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonRPCError{Code: -32600, Message: "unsupported jsonrpc version"},
		})
		return
	}

	// JSON-RPC notifications (no id, e.g. notifications/initialized) return 202 Accepted with no body.
	if isJSONRPCNotification(req) {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	resp := s.dispatchMCPRequest(r.Context(), req)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) dispatchMCPRequest(ctx context.Context, req jsonRPCRequest) jsonRPCResponse {
	switch req.Method {
	case "initialize":
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  buildMCPInitializeResult(req.Params, s.version),
		}
	case "ping":
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}
	case "tools/list":
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": MCPTools(),
			},
		}
	case "tools/call":
		return s.handleMCPToolCall(ctx, req)
	default:
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonRPCError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
		}
	}
}

func (s *Server) handleMCPToolCall(ctx context.Context, req jsonRPCRequest) jsonRPCResponse {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonRPCError{Code: -32602, Message: "invalid tools/call params: " + err.Error()},
		}
	}

	switch params.Name {
	case "list_channels":
		if trimmed := strings.TrimSpace(string(params.Arguments)); trimmed != "" && trimmed != "null" {
			var args map[string]any
			if err := json.Unmarshal(params.Arguments, &args); err != nil {
				return jsonRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result: mcpCallToolResult{
						Content: []mcpTextContent{{Type: "text", Text: "invalid arguments for list_channels: " + err.Error()}},
						IsError: true,
					},
				}
			}
		}
		res, _, err := s.doListChannels()
		if err != nil {
			return jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: mcpCallToolResult{
					Content: []mcpTextContent{{Type: "text", Text: err.Error()}},
					IsError: true,
				},
			}
		}
		var summary string
		if len(res.Channels) == 0 {
			summary = "No joined channels found."
		} else {
			parts := make([]string, 0, len(res.Channels))
			for _, ch := range res.Channels {
				defTag := ""
				if ch.IsDefault {
					defTag = ", default"
				}
				parts = append(parts, fmt.Sprintf("%s (id=%s%s, %d member(s))", ch.Name, ch.ChannelID, defTag, ch.MemberCount))
			}
			summary = fmt.Sprintf("Joined channels (%d): %s", len(res.Channels), strings.Join(parts, "; "))
		}
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: mcpCallToolResult{
				Content:           []mcpTextContent{{Type: "text", Text: summary}},
				StructuredContent: res,
			},
		}

	case "send_text":
		var args SendTextRequest
		if len(params.Arguments) > 0 {
			if err := json.Unmarshal(params.Arguments, &args); err != nil {
				return jsonRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result: mcpCallToolResult{
						Content: []mcpTextContent{{Type: "text", Text: "invalid arguments for send_text: " + err.Error()}},
						IsError: true,
					},
				}
			}
		}
		res, _, err := s.doSendText(ctx, args.Text, args.Channel)
		if err != nil {
			return jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: mcpCallToolResult{
					Content: []mcpTextContent{{Type: "text", Text: err.Error()}},
					IsError: true,
				},
			}
		}
		summary := fmt.Sprintf("Sent text message %s to TailChat channel %q (%s) (%d online peer(s)).", res.MsgID, res.ChannelName, res.ChannelID, res.OnlinePeers)
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: mcpCallToolResult{
				Content:           []mcpTextContent{{Type: "text", Text: summary}},
				StructuredContent: res,
			},
		}

	case "send_file":
		var args SendFileRequest
		if len(params.Arguments) > 0 {
			if err := json.Unmarshal(params.Arguments, &args); err != nil {
				return jsonRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result: mcpCallToolResult{
						Content: []mcpTextContent{{Type: "text", Text: "invalid arguments for send_file: " + err.Error()}},
						IsError: true,
					},
				}
			}
		}
		res, _, err := s.doSendFile(ctx, args.Path, args.Channel)
		if err != nil {
			return jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: mcpCallToolResult{
					Content: []mcpTextContent{{Type: "text", Text: err.Error()}},
					IsError: true,
				},
			}
		}
		summary := fmt.Sprintf("Sent file %q (%d bytes, msg_id=%s) to TailChat channel %q (%s) (%d online peer(s)).", res.FileName, res.FileSize, res.MsgID, res.ChannelName, res.ChannelID, res.OnlinePeers)
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: mcpCallToolResult{
				Content:           []mcpTextContent{{Type: "text", Text: summary}},
				StructuredContent: res,
			},
		}

	default:
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonRPCError{Code: -32602, Message: fmt.Sprintf("unknown tool: %s", params.Name)},
		}
	}
}
