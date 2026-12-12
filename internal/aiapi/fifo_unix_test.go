//go:build unix

package aiapi

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"tailchat/internal/model"
)

func TestServerSendFileRejectsFIFO(t *testing.T) {
	dataDir := t.TempDir()
	sender := &fakeSender{}
	srv := NewServer(sender, Options{DataDir: dataDir, Version: "1.8.0-test"})
	t.Cleanup(func() { _ = srv.Close() })

	tok, _ := GenerateToken()
	port := pickFreePort(t)
	if err := srv.ApplyConfig(model.AppConfig{AIEnabled: true, AIPort: port, AIToken: tok}); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	fifoPath := filepath.Join(t.TempDir(), "pipe.fifo")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	body, _ := json.Marshal(SendFileRequest{Path: fifoPath})
	req, _ := http.NewRequest(http.MethodPost, srv.Status().URL+"/api/v1/send/file", strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("POST send/file fifo: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("FIFO send/file status = %d, want 400", resp.StatusCode)
	}
}
