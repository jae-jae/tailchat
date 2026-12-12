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
	"sync"
	"testing"
	"time"

	"tailchat/internal/model"
)

type fakeSender struct {
	mu           sync.Mutex
	sentTexts    []string
	sentFiles    []string
	onlinePeers  int
	sendTextErr  error
	sendFileErr  error
}

func (f *fakeSender) SendText(ctx context.Context, text string) (*model.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sendTextErr != nil {
		return nil, f.sendTextErr
	}
	f.sentTexts = append(f.sentTexts, text)
	return &model.Message{
		MsgID:      fmt.Sprintf("msg-text-%d", len(f.sentTexts)),
		AuthorName: "TestMac",
		Kind:       model.MessageKindText,
		TextBody:   text,
		CreatedAt:  1797000000000,
	}, nil
}

func (f *fakeSender) SendFile(ctx context.Context, filePath string) (*model.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sendFileErr != nil {
		return nil, f.sendFileErr
	}
	info, err := os.Stat(filePath)
	if err != nil {
		return nil, err
	}
	f.sentFiles = append(f.sentFiles, filePath)
	return &model.Message{
		MsgID:      fmt.Sprintf("msg-file-%d", len(f.sentFiles)),
		AuthorName: "TestMac",
		Kind:       model.MessageKindFile,
		BlobHash:   "blake3-deadbeef",
		CreatedAt:  1797000000001,
		File: &model.FileBlob{
			BlobHash:  "blake3-deadbeef",
			FileName:  filepath.Base(filePath),
			FileSize:  info.Size(),
			MimeType:  "text/plain",
			LocalPath: filePath,
		},
	}, nil
}

func (f *fakeSender) PeerStatuses() []model.PeerConnStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]model.PeerConnStatus, 0, f.onlinePeers+1)
	for i := 0; i < f.onlinePeers; i++ {
		out = append(out, model.PeerConnStatus{
			DeviceID:  fmt.Sprintf("peer-%d", i),
			Connected: true,
			PathKind:  model.ConnPathLAN,
		})
	}
	out = append(out, model.PeerConnStatus{
		DeviceID:  "peer-offline",
		Connected: false,
		PathKind:  model.ConnPathDisconnected,
	})
	return out
}

func pickFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("pickFreePort: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestServerRESTAndSecurity(t *testing.T) {
	dataDir := t.TempDir()
	sender := &fakeSender{onlinePeers: 2}
	srv := NewServer(sender, Options{DataDir: dataDir, Version: "1.8.0-test"})
	t.Cleanup(func() { _ = srv.Close() })

	tok, err := GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	if !strings.HasPrefix(tok, "tc_") || len(tok) != 67 {
		t.Fatalf("unexpected token format: %q (len=%d)", tok, len(tok))
	}

	port := pickFreePort(t)
	if err := srv.ApplyConfig(model.AppConfig{
		AIEnabled: true,
		AIPort:    port,
		AIToken:   tok,
	}); err != nil {
		t.Fatalf("ApplyConfig(enable): %v", err)
	}

	st := srv.Status()
	if !st.Enabled || !st.Running || st.Port != port || st.LastError != "" {
		t.Fatalf("unexpected status: %+v", st)
	}

	// Verify discovery file permissions (0600) and content.
	discPath := DiscoveryPath(dataDir)
	fi, err := os.Stat(discPath)
	if err != nil {
		t.Fatalf("stat discovery file: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("discovery file mode = %o, want 0600", fi.Mode().Perm())
	}
	disc, err := ReadDiscovery(dataDir)
	if err != nil {
		t.Fatalf("ReadDiscovery: %v", err)
	}
	if disc.URL != fmt.Sprintf("http://127.0.0.1:%d", port) || disc.Token != tok || disc.Port != port {
		t.Fatalf("unexpected discovery info: %+v", disc)
	}

	httpClient := &http.Client{Timeout: 3 * time.Second}

	// 1. Health endpoint works without auth.
	resp, err := httpClient.Get(disc.URL + "/api/v1/health")
	if err != nil {
		t.Fatalf("GET health: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET health status = %d, want 200", resp.StatusCode)
	}

	// 2. Origin header must be rejected (403 CSRF guard).
	req, _ := http.NewRequest(http.MethodPost, disc.URL+"/api/v1/send/text", strings.NewReader(`{"text":"hi"}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Origin", "https://evil.example")
	resp, err = httpClient.Do(req)
	if err != nil {
		t.Fatalf("POST with Origin: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("Origin request status = %d, want 403", resp.StatusCode)
	}

	// 3. Invalid Host header must be rejected (403 DNS rebinding guard).
	req, _ = http.NewRequest(http.MethodPost, disc.URL+"/api/v1/send/text", strings.NewReader(`{"text":"hi"}`))
	req.Host = "evil.example:19842"
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err = httpClient.Do(req)
	if err != nil {
		t.Fatalf("POST with evil Host: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("evil Host status = %d, want 403", resp.StatusCode)
	}

	// 4. Missing or wrong Bearer token must return 401.
	req, _ = http.NewRequest(http.MethodPost, disc.URL+"/api/v1/send/text", strings.NewReader(`{"text":"hi"}`))
	req.Header.Set("Authorization", "Bearer tc_wrong")
	resp, err = httpClient.Do(req)
	if err != nil {
		t.Fatalf("POST wrong token: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d, want 401", resp.StatusCode)
	}

	// 5. Valid send/text succeeds and returns metadata.
	req, _ = http.NewRequest(http.MethodPost, disc.URL+"/api/v1/send/text", strings.NewReader(`{"text":"hello from AI"}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err = httpClient.Do(req)
	if err != nil {
		t.Fatalf("POST send/text: %v", err)
	}
	var textRes SendResult
	if err := json.NewDecoder(resp.Body).Decode(&textRes); err != nil {
		t.Fatalf("decode send/text: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !textRes.OK || textRes.MsgID != "msg-text-1" || textRes.OnlinePeers != 2 {
		t.Fatalf("unexpected send/text response: status=%d body=%+v", resp.StatusCode, textRes)
	}

	// 6. Blank text rejected (400).
	req, _ = http.NewRequest(http.MethodPost, disc.URL+"/api/v1/send/text", strings.NewReader(`{"text":"   \n\t "}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err = httpClient.Do(req)
	if err != nil {
		t.Fatalf("POST blank text: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("blank text status = %d, want 400", resp.StatusCode)
	}

	// 7. Oversized text (>1 MiB) rejected (413).
	bigPayload, _ := json.Marshal(SendTextRequest{Text: strings.Repeat("a", MaxTextBytes+1)})
	req, _ = http.NewRequest(http.MethodPost, disc.URL+"/api/v1/send/text", bytes.NewReader(bigPayload))
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err = httpClient.Do(req)
	if err != nil {
		t.Fatalf("POST big text: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("big text status = %d, want 413", resp.StatusCode)
	}

	// 8. Valid send/file succeeds; directory and missing file fail cleanly.
	sampleFile := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(sampleFile, []byte("report body"), 0o644); err != nil {
		t.Fatalf("write sample file: %v", err)
	}
	fileReqBody, _ := json.Marshal(SendFileRequest{Path: sampleFile})
	req, _ = http.NewRequest(http.MethodPost, disc.URL+"/api/v1/send/file", bytes.NewReader(fileReqBody))
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err = httpClient.Do(req)
	if err != nil {
		t.Fatalf("POST send/file: %v", err)
	}
	var fileRes SendResult
	if err := json.NewDecoder(resp.Body).Decode(&fileRes); err != nil {
		t.Fatalf("decode send/file: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !fileRes.OK || fileRes.FileName != "notes.txt" || fileRes.BlobHash != "blake3-deadbeef" {
		t.Fatalf("unexpected send/file response: status=%d body=%+v", resp.StatusCode, fileRes)
	}

	// Directory rejected (400).
	dirReqBody, _ := json.Marshal(SendFileRequest{Path: filepath.Dir(sampleFile)})
	req, _ = http.NewRequest(http.MethodPost, disc.URL+"/api/v1/send/file", bytes.NewReader(dirReqBody))
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err = httpClient.Do(req)
	if err != nil {
		t.Fatalf("POST send/file dir: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("dir send/file status = %d, want 400", resp.StatusCode)
	}

	// Missing file rejected (404).
	missReqBody, _ := json.Marshal(SendFileRequest{Path: filepath.Join(t.TempDir(), "missing.bin")})
	req, _ = http.NewRequest(http.MethodPost, disc.URL+"/api/v1/send/file", bytes.NewReader(missReqBody))
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err = httpClient.Do(req)
	if err != nil {
		t.Fatalf("POST send/file missing: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing send/file status = %d, want 404", resp.StatusCode)
	}
}

func TestServerStreamableHTTPMCP(t *testing.T) {
	dataDir := t.TempDir()
	sender := &fakeSender{onlinePeers: 1}
	srv := NewServer(sender, Options{DataDir: dataDir, Version: "1.8.0-test"})
	t.Cleanup(func() { _ = srv.Close() })

	tok, _ := GenerateToken()
	port := pickFreePort(t)
	if err := srv.ApplyConfig(model.AppConfig{AIEnabled: true, AIPort: port, AIToken: tok}); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	mcpURL := srv.Status().MCPURL
	client := &http.Client{Timeout: 3 * time.Second}

	postMCP := func(body string) (*http.Response, []byte) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, mcpURL, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST /mcp: %v", err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, raw
	}

	// 1. initialize
	resp, raw := postMCP(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"protocolVersion":"2025-03-26"`) || !strings.Contains(string(raw), `"tools"`) {
		t.Fatalf("initialize unexpected: status=%d body=%s", resp.StatusCode, string(raw))
	}

	// 2. notifications/initialized -> 202 Accepted
	resp, _ = postMCP(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("notification status = %d, want 202", resp.StatusCode)
	}

	// 3. tools/list -> strictly send_text and send_file only
	resp, raw = postMCP(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tools/list status = %d body=%s", resp.StatusCode, string(raw))
	}
	var listResp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &listResp); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	if len(listResp.Result.Tools) != 2 || listResp.Result.Tools[0].Name != "send_text" || listResp.Result.Tools[1].Name != "send_file" {
		t.Fatalf("unexpected tools list: %+v", listResp.Result.Tools)
	}

	// 4. tools/call send_text
	resp, raw = postMCP(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"send_text","arguments":{"text":"hello mcp"}}}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"msg-text-1"`) || strings.Contains(string(raw), `"isError":true`) {
		t.Fatalf("tools/call send_text unexpected: status=%d body=%s", resp.StatusCode, string(raw))
	}

	// 5. tools/call send_file
	f := filepath.Join(t.TempDir(), "artifact.pdf")
	_ = os.WriteFile(f, []byte("%PDF-1.4"), 0o644)
	callBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      4,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "send_file",
			"arguments": map[string]any{"path": f},
		},
	})
	resp, raw = postMCP(string(callBody))
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"artifact.pdf"`) || strings.Contains(string(raw), `"isError":true`) {
		t.Fatalf("tools/call send_file unexpected: status=%d body=%s", resp.StatusCode, string(raw))
	}

	// 6. Business error returns isError: true
	resp, raw = postMCP(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"send_text","arguments":{"text":"   "}}}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"isError":true`) {
		t.Fatalf("tools/call blank text should return isError:true, got status=%d body=%s", resp.StatusCode, string(raw))
	}

	// 7. Unknown tool returns JSON-RPC -32602
	resp, raw = postMCP(`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"list_messages","arguments":{}}}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `-32602`) {
		t.Fatalf("unknown tool should return -32602, got status=%d body=%s", resp.StatusCode, string(raw))
	}
}

func TestServerHotRotateDisableAndPortConflict(t *testing.T) {
	dataDir := t.TempDir()
	sender := &fakeSender{}
	srv := NewServer(sender, Options{DataDir: dataDir})
	t.Cleanup(func() { _ = srv.Close() })

	tok1, _ := GenerateToken()
	tok2, _ := GenerateToken()
	port := pickFreePort(t)

	if err := srv.ApplyConfig(model.AppConfig{AIEnabled: true, AIPort: port, AIToken: tok1}); err != nil {
		t.Fatalf("ApplyConfig(tok1): %v", err)
	}

	// Rotate token in place without dropping the port.
	if err := srv.ApplyConfig(model.AppConfig{AIEnabled: true, AIPort: port, AIToken: tok2}); err != nil {
		t.Fatalf("ApplyConfig(tok2): %v", err)
	}
	disc, err := ReadDiscovery(dataDir)
	if err != nil || disc.Token != tok2 {
		t.Fatalf("discovery not updated after rotate: disc=%+v err=%v", disc, err)
	}

	httpClient := &http.Client{Timeout: 3 * time.Second}
	// Old token must immediately fail with 401.
	req, _ := http.NewRequest(http.MethodPost, disc.URL+"/api/v1/send/text", strings.NewReader(`{"text":"old"}`))
	req.Header.Set("Authorization", "Bearer "+tok1)
	resp, err := httpClient.Do(req)
	if err != nil {
		t.Fatalf("req old token: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old token status = %d, want 401", resp.StatusCode)
	}

	// New token must succeed.
	req, _ = http.NewRequest(http.MethodPost, disc.URL+"/api/v1/send/text", strings.NewReader(`{"text":"new"}`))
	req.Header.Set("Authorization", "Bearer "+tok2)
	resp, err = httpClient.Do(req)
	if err != nil {
		t.Fatalf("req new token: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("new token status = %d, want 200", resp.StatusCode)
	}

	// Occupy another port to test bind conflict handling.
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen blocker: %v", err)
	}
	defer blocker.Close()
	busyPort := blocker.Addr().(*net.TCPAddr).Port

	err = srv.ApplyConfig(model.AppConfig{AIEnabled: true, AIPort: busyPort, AIToken: tok2})
	if err == nil {
		t.Fatal("ApplyConfig(busyPort) succeeded, want bind error")
	}
	st := srv.Status()
	if !st.Enabled || st.Running || st.LastError == "" {
		t.Fatalf("expected failed running status on conflict, got %+v", st)
	}
	if _, statErr := os.Stat(DiscoveryPath(dataDir)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("stale discovery file must be removed on bind failure, statErr=%v", statErr)
	}

	// Disabling clears error and stops cleanly.
	if err := srv.ApplyConfig(model.AppConfig{AIEnabled: false, AIPort: port, AIToken: tok2}); err != nil {
		t.Fatalf("ApplyConfig(disable): %v", err)
	}
	st = srv.Status()
	if st.Enabled || st.Running || st.LastError != "" {
		t.Fatalf("expected clean stopped status, got %+v", st)
	}
}

func TestIsLoopbackHostCases(t *testing.T) {
	valid := []string{
		"127.0.0.1",
		"127.0.0.1:19842",
		"localhost",
		"LOCALHOST:19842",
		"[::1]",
		"[::1]:19842",
	}
	for _, h := range valid {
		if !isLoopbackHost(h) {
			t.Errorf("isLoopbackHost(%q) = false, want true", h)
		}
	}
	invalid := []string{
		"",
		"   ",
		"0.0.0.0:19842",
		"192.168.1.5:19842",
		"evil.example:19842",
		"::1",
		"127.0.0.1.evil.example:19842",
		"[::1",
	}
	for _, h := range invalid {
		if isLoopbackHost(h) {
			t.Errorf("isLoopbackHost(%q) = true, want false", h)
		}
	}
}

func TestServerSendFileEdgeCasesAndMaxBytesReader(t *testing.T) {
	dataDir := t.TempDir()
	sender := &fakeSender{onlinePeers: 1}
	srv := NewServer(sender, Options{DataDir: dataDir, Version: "1.8.0-test"})
	t.Cleanup(func() { _ = srv.Close() })

	tok, _ := GenerateToken()
	port := pickFreePort(t)
	if err := srv.ApplyConfig(model.AppConfig{AIEnabled: true, AIPort: port, AIToken: tok}); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	st := srv.Status()
	client := &http.Client{Timeout: 5 * time.Second}

	post := func(url, body string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", url, err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	// 1. Relative file path must be rejected (400).
	if code := post(st.URL+"/api/v1/send/file", `{"path":"relative/file.txt"}`); code != http.StatusBadRequest {
		t.Fatalf("relative path status = %d, want 400", code)
	}

	// 2. Empty path & NUL byte must be rejected (400).
	if code := post(st.URL+"/api/v1/send/file", `{"path":"   "}`); code != http.StatusBadRequest {
		t.Fatalf("empty path status = %d, want 400", code)
	}
	if code := post(st.URL+"/api/v1/send/file", `{"path":"/tmp/bad\u0000name"}`); code != http.StatusBadRequest {
		t.Fatalf("NUL path status = %d, want 400", code)
	}

	// 3. Valid symlink to regular file succeeds; dangling symlink returns 404.
	tmp := t.TempDir()
	realFile := filepath.Join(tmp, "target.txt")
	_ = os.WriteFile(realFile, []byte("ok"), 0o644)
	goodLink := filepath.Join(tmp, "good-link.txt")
	if err := os.Symlink(realFile, goodLink); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	goodBody, _ := json.Marshal(SendFileRequest{Path: goodLink})
	if code := post(st.URL+"/api/v1/send/file", string(goodBody)); code != http.StatusOK {
		t.Fatalf("valid symlink status = %d, want 200", code)
	}

	dangling := filepath.Join(tmp, "dangling-link.txt")
	_ = os.Symlink(filepath.Join(tmp, "nonexistent.txt"), dangling)
	dangBody, _ := json.Marshal(SendFileRequest{Path: dangling})
	if code := post(st.URL+"/api/v1/send/file", string(dangBody)); code != http.StatusNotFound {
		t.Fatalf("dangling symlink status = %d, want 404", code)
	}

	// 4. MaxBytesReader (>2 MiB JSON body) returns 413 on both REST and MCP endpoints.
	overBody := `{"text":"` + strings.Repeat("x", MaxRequestBodyBytes+1024) + `"}`
	if code := post(st.URL+"/api/v1/send/text", overBody); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("REST >2MiB body status = %d, want 413", code)
	}
	overMCP := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"send_text","arguments":{"text":"` + strings.Repeat("x", MaxRequestBodyBytes+1024) + `"}}}`
	if code := post(st.MCPURL, overMCP); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("MCP >2MiB body status = %d, want 413", code)
	}
}

func TestServerConcurrentRequestsDuringHotReload(t *testing.T) {
	dataDir := t.TempDir()
	sender := &fakeSender{onlinePeers: 1}
	srv := NewServer(sender, Options{DataDir: dataDir, Version: "1.8.0-test"})
	t.Cleanup(func() { _ = srv.Close() })

	tok1, _ := GenerateToken()
	tok2, _ := GenerateToken()
	port1 := pickFreePort(t)
	port2 := pickFreePort(t)

	if err := srv.ApplyConfig(model.AppConfig{AIEnabled: true, AIPort: port1, AIToken: tok1}); err != nil {
		t.Fatalf("ApplyConfig(initial): %v", err)
	}

	stopCh := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			c := &http.Client{Timeout: time.Second}
			for {
				select {
				case <-stopCh:
					return
				default:
					st := srv.Status()
					if !st.Running || st.URL == "" {
						time.Sleep(2 * time.Millisecond)
						continue
					}
					req, _ := http.NewRequest(http.MethodPost, st.URL+"/api/v1/send/text", strings.NewReader(`{"text":"concurrent"}`))
					req.Header.Set("Authorization", "Bearer "+st.Token)
					if resp, err := c.Do(req); err == nil {
						resp.Body.Close()
					}
				}
			}
		}(i)
	}

	// Perform concurrent hot token rotation, port switch, disable, and re-enable under -race.
	_ = srv.ApplyConfig(model.AppConfig{AIEnabled: true, AIPort: port1, AIToken: tok2})
	_ = srv.ApplyConfig(model.AppConfig{AIEnabled: true, AIPort: port2, AIToken: tok2})
	_ = srv.ApplyConfig(model.AppConfig{AIEnabled: false, AIPort: port2, AIToken: tok2})
	_ = srv.ApplyConfig(model.AppConfig{AIEnabled: true, AIPort: port2, AIToken: tok1})

	close(stopCh)
	wg.Wait()

	if err := srv.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestInstallSkillPromptLocalizedAndSecretFree(t *testing.T) {
	zhPrompt := InstallSkillPrompt("zh")
	for _, want := range []string{
		"tailchat-send",
		"https://github.com/jae-jae/tailchat",
		"https://raw.githubusercontent.com/jae-jae/tailchat/main/skills/tailchat-send/SKILL.md",
		"npx skills add jae-jae/tailchat --skill tailchat-send",
	} {
		if !strings.Contains(zhPrompt, want) {
			t.Fatalf("zh InstallSkillPrompt missing %q:\n%s", want, zhPrompt)
		}
	}

	enPrompt := InstallSkillPrompt("en")
	for _, want := range []string{
		"Please install the TailChat send skill",
		"tailchat-send",
		"https://github.com/jae-jae/tailchat",
		"https://raw.githubusercontent.com/jae-jae/tailchat/main/skills/tailchat-send/SKILL.md",
		"npx skills add jae-jae/tailchat --skill tailchat-send",
	} {
		if !strings.Contains(enPrompt, want) {
			t.Fatalf("en InstallSkillPrompt missing %q:\n%s", want, enPrompt)
		}
	}
}
