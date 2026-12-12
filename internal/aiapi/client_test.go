package aiapi

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tailchat/internal/model"
)

func TestClientDiscoveryEnvAndSend(t *testing.T) {
	dataDir := t.TempDir()
	sender := &fakeSender{onlinePeers: 3}
	srv := NewServer(sender, Options{DataDir: dataDir, Version: "1.8.0"})
	t.Cleanup(func() { _ = srv.Close() })

	// Before enabling, ResolveEndpoint must return an actionable offline error.
	if _, err := ResolveEndpoint(dataDir); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("ResolveEndpoint(offline) = %v, want offline error", err)
	}

	tok, _ := GenerateToken()
	port := pickFreePort(t)
	if err := srv.ApplyConfig(model.AppConfig{AIEnabled: true, AIPort: port, AIToken: tok}); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}

	info, err := ResolveEndpoint(dataDir)
	if err != nil {
		t.Fatalf("ResolveEndpoint(online): %v", err)
	}
	client := NewClient(info)

	res, err := client.SendText(context.Background(), "ping from client")
	if err != nil {
		t.Fatalf("Client.SendText: %v", err)
	}
	if !res.OK || res.MsgID != "msg-text-1" || res.OnlinePeers != 3 {
		t.Fatalf("unexpected SendText result: %+v", res)
	}

	// Relative file path should be resolved to absolute before hitting server.
	tmpDir := t.TempDir()
	relName := "rel-doc.txt"
	absPath := filepath.Join(tmpDir, relName)
	if err := os.WriteFile(absPath, []byte("hello file"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	origWD, _ := os.Getwd()
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	fRes, err := client.SendFile(context.Background(), relName)
	if err != nil {
		t.Fatalf("Client.SendFile(relative): %v", err)
	}
	if !fRes.OK || fRes.FileName != relName {
		t.Fatalf("unexpected SendFile result: %+v", fRes)
	}

	// Env override should work even when pointing at an empty dataDir without ai-api.json.
	t.Setenv(EnvAPIURL, info.URL)
	t.Setenv(EnvAPIToken, tok)
	envInfo, err := ResolveEndpoint(t.TempDir())
	if err != nil || envInfo.URL != info.URL || envInfo.Token != tok {
		t.Fatalf("ResolveEndpoint(env) = %+v, err=%v", envInfo, err)
	}
}

func TestStdioMCPOnlineAndOffline(t *testing.T) {
	dataDir := t.TempDir()

	// 1. Offline mode: initialize and tools/list still succeed locally, while tools/call returns isError:true.
	inLines := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"claude","version":"1.0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"send_text","arguments":{"text":"offline msg"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := ServeStdioMCP(context.Background(), strings.NewReader(inLines), &out, StdioOptions{
		DataDir: dataDir,
		Version: "1.8.0",
	}); err != nil {
		t.Fatalf("ServeStdioMCP(offline): %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 JSON-RPC response lines (notification produces none), got %d:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], `"protocolVersion":"2025-03-26"`) {
		t.Fatalf("unexpected initialize response: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"send_text"`) || !strings.Contains(lines[1], `"send_file"`) {
		t.Fatalf("unexpected tools/list response: %s", lines[1])
	}
	if !strings.Contains(lines[2], `"isError":true`) || !strings.Contains(lines[2], "not running") {
		t.Fatalf("expected offline isError response, got: %s", lines[2])
	}

	// 2. Online mode: tools/call dynamically discovers running server and succeeds.
	sender := &fakeSender{onlinePeers: 1}
	srv := NewServer(sender, Options{DataDir: dataDir, Version: "1.8.0"})
	t.Cleanup(func() { _ = srv.Close() })
	tok, _ := GenerateToken()
	port := pickFreePort(t)
	if err := srv.ApplyConfig(model.AppConfig{AIEnabled: true, AIPort: port, AIToken: tok}); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}

	out.Reset()
	callLine := `{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"send_text","arguments":{"text":"online via stdio"}}}` + "\n"
	if err := ServeStdioMCP(context.Background(), strings.NewReader(callLine), &out, StdioOptions{
		DataDir: dataDir,
		Version: "1.8.0",
	}); err != nil {
		t.Fatalf("ServeStdioMCP(online): %v", err)
	}
	var resp struct {
		ID     int `json:"id"`
		Result struct {
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &resp); err != nil {
		t.Fatalf("unmarshal stdio response: %v (raw=%s)", err, out.String())
	}
	if resp.ID != 10 || resp.Result.IsError || len(sender.sentTexts) != 1 || sender.sentTexts[0] != "online via stdio" {
		t.Fatalf("unexpected online stdio result: resp=%+v sentTexts=%v", resp, sender.sentTexts)
	}
}
