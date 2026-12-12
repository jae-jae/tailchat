package aiapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// StdioOptions configures the stdio MCP proxy (`tailchat mcp`).
type StdioOptions struct {
	DataDir  string
	Version  string
	Resolver func() (DiscoveryInfo, error)
}

// ServeStdioMCP runs a newline-delimited JSON-RPC 2.0 MCP server over r/w.
// Handshake and schema methods (initialize, ping, tools/list) are served locally so
// MCP clients never fail startup when TailChat desktop is closed; tools/call dynamically
// discovers the running TailChat desktop app and forwards to POST /mcp.
func ServeStdioMCP(ctx context.Context, r io.Reader, w io.Writer, opts StdioOptions) error {
	resolve := opts.Resolver
	if resolve == nil {
		dataDir := opts.DataDir
		resolve = func() (DiscoveryInfo, error) {
			return ResolveEndpoint(dataDir)
		}
	}
	ver := strings.TrimSpace(opts.Version)
	if ver == "" {
		ver = "dev"
	}

	type readResult struct {
		line []byte
		err  error
	}
	lineCh := make(chan readResult, 1)
	go func() {
		defer close(lineCh)
		br := bufio.NewReaderSize(r, 64*1024)
		for {
			line, err := br.ReadBytes('\n')
			select {
			case lineCh <- readResult{line: line, err: err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return nil
		case res, ok := <-lineCh:
			if !ok {
				return nil
			}
			if len(res.line) > 0 {
				trimmed := bytes.TrimSpace(res.line)
				if len(trimmed) > 0 {
					if writeErr := handleStdioLine(ctx, trimmed, w, ver, resolve); writeErr != nil {
						return writeErr
					}
				}
			}
			if res.err != nil {
				if errors.Is(res.err, io.EOF) {
					return nil
				}
				return res.err
			}
		}
	}
}

func handleStdioLine(ctx context.Context, raw []byte, w io.Writer, version string, resolve func() (DiscoveryInfo, error)) error {
	var req jsonRPCRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return writeStdioResponse(w, jsonRPCResponse{
			JSONRPC: "2.0",
			Error:   &jsonRPCError{Code: -32700, Message: "parse error: " + err.Error()},
		})
	}
	if isJSONRPCNotification(req) {
		return nil
	}

	switch req.Method {
	case "initialize":
		return writeStdioResponse(w, jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  buildMCPInitializeResult(req.Params, version),
		})
	case "ping":
		return writeStdioResponse(w, jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		})
	case "tools/list":
		return writeStdioResponse(w, jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": MCPTools(),
			},
		})
	case "tools/call":
		info, err := resolve()
		if err != nil {
			return writeStdioResponse(w, jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: mcpCallToolResult{
					Content: []mcpTextContent{{Type: "text", Text: err.Error()}},
					IsError: true,
				},
			})
		}
		client := NewClient(info)
		respBytes, status, err := client.ForwardMCP(ctx, raw)
		if err != nil {
			return writeStdioResponse(w, jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: mcpCallToolResult{
					Content: []mcpTextContent{{Type: "text", Text: err.Error()}},
					IsError: true,
				},
			})
		}
		if status != http.StatusOK {
			msg := strings.TrimSpace(string(respBytes))
			var errResp ErrorResponse
			if json.Unmarshal(respBytes, &errResp) == nil && errResp.Error != "" {
				msg = errResp.Error
			}
			return writeStdioResponse(w, jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: mcpCallToolResult{
					Content: []mcpTextContent{{Type: "text", Text: fmt.Sprintf("TailChat desktop returned HTTP %d: %s", status, msg)}},
					IsError: true,
				},
			})
		}
		var compacted bytes.Buffer
		if err := json.Compact(&compacted, respBytes); err == nil {
			compacted.WriteByte('\n')
			_, err = w.Write(compacted.Bytes())
			return err
		}
		_, err = fmt.Fprintf(w, "%s\n", strings.TrimSpace(string(respBytes)))
		return err
	default:
		return writeStdioResponse(w, jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonRPCError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
		})
	}
}

func writeStdioResponse(w io.Writer, resp jsonRPCResponse) error {
	raw, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	_, err = w.Write(raw)
	return err
}
