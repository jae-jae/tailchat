package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tailchat/internal/aiapi"
	"tailchat/internal/model"
)

type cliFakeSender struct {
	texts []string
	files []string
}

func (f *cliFakeSender) SendText(_ context.Context, text string) (*model.Message, error) {
	f.texts = append(f.texts, text)
	return &model.Message{MsgID: "cli-txt-1", Kind: model.MessageKindText, AuthorName: "Mac", TextBody: text, CreatedAt: 1797000000000}, nil
}

func (f *cliFakeSender) SendFile(_ context.Context, path string) (*model.Message, error) {
	f.files = append(f.files, path)
	info, _ := os.Stat(path)
	var sz int64
	if info != nil {
		sz = info.Size()
	}
	return &model.Message{
		MsgID: "cli-file-1", Kind: model.MessageKindFile, AuthorName: "Mac", BlobHash: "b3-abc", CreatedAt: 1797000000001,
		File: &model.FileBlob{BlobHash: "b3-abc", FileName: filepath.Base(path), FileSize: sz, MimeType: "text/plain"},
	}, nil
}

func (f *cliFakeSender) PeerStatuses() []model.PeerConnStatus {
	return []model.PeerConnStatus{{DeviceID: "p1", Connected: true}}
}

func TestCLIDispatchIgnoresGUIFlags(t *testing.T) {
	var out, errBuf bytes.Buffer
	if _, handled := maybeRunCLI([]string{"-data-dir", "/tmp/x"}, strings.NewReader(""), &out, &errBuf, t.TempDir()); handled {
		t.Fatal("GUI flags should not be handled by CLI dispatcher")
	}
	if _, handled := maybeRunCLI([]string{"-psn_0_12345"}, strings.NewReader(""), &out, &errBuf, t.TempDir()); handled {
		t.Fatal("macOS -psn launch arg should not be handled by CLI dispatcher")
	}
	if _, handled := maybeRunCLI(nil, strings.NewReader(""), &out, &errBuf, t.TempDir()); handled {
		t.Fatal("empty args should not be handled by CLI dispatcher")
	}
}

func TestCLISendTextStdinFileAndOffline(t *testing.T) {
	dataDir := t.TempDir()
	var out, errBuf bytes.Buffer

	// Offline error should return non-zero exit code with helpful message.
	code, handled := maybeRunCLI([]string{"send", "hello"}, strings.NewReader(""), &out, &errBuf, dataDir)
	if !handled || code == 0 || !strings.Contains(errBuf.String(), "not running") {
		t.Fatalf("offline send = (code=%d, handled=%v, err=%q)", code, handled, errBuf.String())
	}

	// Start local AI server.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	sender := &cliFakeSender{}
	srv := aiapi.NewServer(sender, aiapi.Options{DataDir: dataDir, Version: "1.8.0"})
	t.Cleanup(func() { _ = srv.Close() })
	tok, _ := aiapi.GenerateToken()
	if err := srv.ApplyConfig(model.AppConfig{AIEnabled: true, AIPort: port, AIToken: tok}); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}

	// 1. Send text with --json
	out.Reset()
	errBuf.Reset()
	code, handled = maybeRunCLI([]string{"send", "--json", "hello", "tailchat"}, strings.NewReader(""), &out, &errBuf, dataDir)
	if !handled || code != 0 {
		t.Fatalf("send --json failed: code=%d err=%s", code, errBuf.String())
	}
	var res aiapi.SendResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil || !res.OK || res.MsgID != "cli-txt-1" {
		t.Fatalf("unexpected json output: %q err=%v", out.String(), err)
	}
	if len(sender.texts) != 1 || sender.texts[0] != "hello tailchat" {
		t.Fatalf("unexpected sent texts: %v", sender.texts)
	}

	// 2. Send text from stdin ("-")
	out.Reset()
	errBuf.Reset()
	code, handled = maybeRunCLI([]string{"send", "-"}, strings.NewReader("line1\nline2"), &out, &errBuf, dataDir)
	if !handled || code != 0 || len(sender.texts) != 2 || sender.texts[1] != "line1\nline2" {
		t.Fatalf("send stdin failed: code=%d err=%s texts=%v", code, errBuf.String(), sender.texts)
	}

	// 3. Send file with relative path (-f)
	tmpFile := filepath.Join(t.TempDir(), "build.log")
	_ = os.WriteFile(tmpFile, []byte("ok"), 0o644)
	origWD, _ := os.Getwd()
	_ = os.Chdir(filepath.Dir(tmpFile))
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	out.Reset()
	errBuf.Reset()
	code, handled = maybeRunCLI([]string{"send", "-f", "build.log"}, strings.NewReader(""), &out, &errBuf, dataDir)
	if !handled || code != 0 {
		t.Fatalf("send -f failed: code=%d err=%s", code, errBuf.String())
	}
	if len(sender.files) != 1 || filepath.Base(sender.files[0]) != "build.log" || !filepath.IsAbs(sender.files[0]) {
		t.Fatalf("expected absolute file path sent, got %v", sender.files)
	}
}
