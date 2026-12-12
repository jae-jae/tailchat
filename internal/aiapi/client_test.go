package aiapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tailchat/internal/model"
)

func TestClientDiscoveryEnvAndSend(t *testing.T) {
	dataDir := t.TempDir()
	sender := &fakeSender{
		onlinePeers: 3,
		channels: []model.Channel{
			{ChannelID: model.DefaultChannelID, Name: "", IsDefault: true, Members: []string{"self", "p1"}},
			{ChannelID: "ch-work", Name: "Work", Members: []string{"self", "p1", "p2"}},
		},
	}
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

	channels, err := client.ListChannels(context.Background())
	if err != nil {
		t.Fatalf("Client.ListChannels: %v", err)
	}
	if len(channels) != 2 || channels[1].ChannelID != "ch-work" || channels[1].Name != "Work" {
		t.Fatalf("unexpected ListChannels result: %+v", channels)
	}

	res, err := client.SendText(context.Background(), "ping from client")
	if err != nil {
		t.Fatalf("Client.SendText: %v", err)
	}
	if !res.OK || res.MsgID != "msg-text-1" || res.ChannelID != "default" || res.OnlinePeers != 3 {
		t.Fatalf("unexpected SendText result: %+v", res)
	}

	resCh, err := client.SendTextInChannel(context.Background(), "Work", "ping work channel")
	if err != nil {
		t.Fatalf("Client.SendTextInChannel: %v", err)
	}
	if !resCh.OK || resCh.ChannelID != "ch-work" || resCh.ChannelName != "Work" {
		t.Fatalf("unexpected SendTextInChannel result: %+v", resCh)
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

	fRes, err := client.SendFileInChannel(context.Background(), "ch-work", relName)
	if err != nil {
		t.Fatalf("Client.SendFileInChannel(relative): %v", err)
	}
	if !fRes.OK || fRes.FileName != relName || fRes.ChannelID != "ch-work" {
		t.Fatalf("unexpected SendFileInChannel result: %+v", fRes)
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
	if !strings.Contains(lines[1], `"list_channels"`) || !strings.Contains(lines[1], `"send_text"`) || !strings.Contains(lines[1], `"send_file"`) {
		t.Fatalf("unexpected tools/list response: %s", lines[1])
	}
	if !strings.Contains(lines[2], `"isError":true`) || !strings.Contains(lines[2], "not running") {
		t.Fatalf("expected offline isError response, got: %s", lines[2])
	}

	// 2. Online mode: tools/call dynamically discovers running server and succeeds for list_channels + send_text.
	sender := &fakeSender{
		onlinePeers: 1,
		channels: []model.Channel{
			{ChannelID: model.DefaultChannelID, Name: "", IsDefault: true, Members: []string{"self"}},
			{ChannelID: "ch-eng", Name: "Engineering", Members: []string{"self"}},
		},
	}
	srv := NewServer(sender, Options{DataDir: dataDir, Version: "1.8.0"})
	t.Cleanup(func() { _ = srv.Close() })
	tok, _ := GenerateToken()
	port := pickFreePort(t)
	if err := srv.ApplyConfig(model.AppConfig{AIEnabled: true, AIPort: port, AIToken: tok}); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}

	out.Reset()
	callLines := strings.Join([]string{
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"list_channels","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"send_text","arguments":{"text":"online via stdio","channel":"Engineering"}}}`,
	}, "\n") + "\n"
	if err := ServeStdioMCP(context.Background(), strings.NewReader(callLines), &out, StdioOptions{
		DataDir: dataDir,
		Version: "1.8.0",
	}); err != nil {
		t.Fatalf("ServeStdioMCP(online): %v", err)
	}
	onlineLines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(onlineLines) != 2 {
		t.Fatalf("expected 2 online stdio responses, got %d: %s", len(onlineLines), out.String())
	}
	if !strings.Contains(onlineLines[0], `"ch-eng"`) || strings.Contains(onlineLines[0], `"isError":true`) {
		t.Fatalf("unexpected stdio list_channels response: %s", onlineLines[0])
	}
	var resp struct {
		ID     int `json:"id"`
		Result struct {
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(onlineLines[1]), &resp); err != nil {
		t.Fatalf("unmarshal stdio response: %v (raw=%s)", err, onlineLines[1])
	}
	if resp.ID != 10 || resp.Result.IsError || len(sender.sentTextLog) != 1 || sender.sentTextLog[0].ChannelID != "ch-eng" || sender.sentTextLog[0].Text != "online via stdio" {
		t.Fatalf("unexpected online stdio result: resp=%+v sentTextLog=%+v", resp, sender.sentTextLog)
	}
}

func TestClientTimeoutDoesNotReportOffline(t *testing.T) {
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(500 * time.Millisecond):
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	defer slowSrv.Close()

	client := NewClient(DiscoveryInfo{URL: slowSrv.URL, MCPURL: slowSrv.URL + "/mcp", Token: "tc_test"})
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()

	_, err := client.SendText(ctx, "slow request")
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if errors.Is(err, ErrOffline) {
		t.Fatalf("timeout error was falsely wrapped as ErrOffline: %v", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got: %v", err)
	}
}

func TestStdioMCPExitsPromptlyOnContextCancel(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	defer pr.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		var out bytes.Buffer
		done <- ServeStdioMCP(ctx, pr, &out, StdioOptions{DataDir: t.TempDir(), Version: "1.8.0"})
	}()

	time.Sleep(20 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ServeStdioMCP returned error on cancel: %v", err)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("ServeStdioMCP hung on open stdin after context cancellation")
	}
}
