package internal_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tailchat/internal/aiapi"
	"tailchat/internal/model"
	"tailchat/internal/store"
	"tailchat/internal/syncproto"
	"tailchat/internal/transport"
)

type testNode struct {
	name    string
	dataDir string
	st      *store.SQLiteStore
	cas     *store.FileCAS
	tr      *transport.MemTransport
	svc     *syncproto.Service
}

func startNode(t *testing.T, net *transport.MemNetwork, name, platform, dataDir string, autoDownloadBytes int64) *testNode {
	t.Helper()
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dataDir, err)
	}
	st, err := store.Open(filepath.Join(dataDir, "tailchat.db"))
	if err != nil {
		t.Fatalf("store.Open(%s): %v", name, err)
	}
	cas, err := store.NewCAS(filepath.Join(dataDir, "cas"))
	if err != nil {
		t.Fatalf("store.NewCAS(%s): %v", name, err)
	}
	tr := net.NewTransport()
	svc, err := syncproto.NewService(st, cas, tr, syncproto.Options{
		Platform:          platform,
		DefaultDeviceName: name,
		DownloadDir:       filepath.Join(dataDir, "downloads"),
		IdentityGenerator: transport.GenerateLocalIdentity,
	})
	if err != nil {
		t.Fatalf("NewService(%s): %v", name, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := svc.Start(ctx); err != nil {
		t.Fatalf("Start(%s): %v", name, err)
	}
	cfg := svc.Config()
	cfg.AutoDownloadMaxBytes = autoDownloadBytes
	if err := svc.UpdateConfig(ctx, cfg); err != nil {
		t.Fatalf("UpdateConfig(%s): %v", name, err)
	}
	return &testNode{
		name:    name,
		dataDir: dataDir,
		st:      st,
		cas:     cas,
		tr:      tr,
		svc:     svc,
	}
}

func (n *testNode) stop(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := n.svc.Close(ctx); err != nil {
		t.Fatalf("Close(%s): %v", n.name, err)
	}
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", desc)
}

func TestFullStackThreeNodeEndToEnd(t *testing.T) {
	net := transport.NewMemNetwork()
	tmp := t.TempDir()

	// Node A (Mac desktop), Node B (Linux headless cache), Node C (iOS mobile, manual download)
	nodeA := startNode(t, net, "MacBook", "macos", filepath.Join(tmp, "nodeA"), model.DefaultAutoDownloadDesktopBytes)
	nodeB := startNode(t, net, "HomeNAS", "headless", filepath.Join(tmp, "nodeB"), 100*1024*1024)
	nodeC := startNode(t, net, "iPhone", "ios", filepath.Join(tmp, "nodeC"), 0)

	defer func() {
		if nodeA != nil {
			nodeA.stop(t)
		}
		if nodeB != nil {
			nodeB.stop(t)
		}
		if nodeC != nil {
			nodeC.stop(t)
		}
	}()

	ctx := context.Background()

	// 1. Pair B to A, then pair C to B -> A must auto-discover and admit C via signed MemberEvent gossip.
	codeAB, _, err := nodeA.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("A CreatePairingCode: %v", err)
	}
	if err := nodeB.svc.JoinWithPairingCode(ctx, codeAB); err != nil {
		t.Fatalf("B JoinWithPairingCode: %v", err)
	}
	waitUntil(t, 5*time.Second, "A sees B", func() bool {
		devs, _ := nodeA.svc.ListDevices(false)
		return len(devs) == 2
	})

	codeBC, _, err := nodeB.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("B CreatePairingCode: %v", err)
	}
	if err := nodeC.svc.JoinWithPairingCode(ctx, codeBC); err != nil {
		t.Fatalf("C JoinWithPairingCode: %v", err)
	}

	for _, n := range []*testNode{nodeA, nodeB, nodeC} {
		waitUntil(t, 5*time.Second, n.name+" sees all 3 devices", func() bool {
			devs, _ := n.svc.ListDevices(false)
			return len(devs) == 3
		})
	}

	// 2. Node A sends text + 2.3 MiB file (3 chunks).
	if _, err := nodeA.svc.SendText(ctx, "hello tailchat integration test"); err != nil {
		t.Fatalf("A SendText: %v", err)
	}

	payload := make([]byte, 2*1024*1024+300*1024)
	if _, err := rand.Read(payload); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	srcFile := filepath.Join(tmp, "release-notes.bin")
	if err := os.WriteFile(srcFile, payload, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	fileMsg, err := nodeA.svc.SendFile(ctx, srcFile)
	if err != nil {
		t.Fatalf("A SendFile: %v", err)
	}
	if fileMsg.File == nil || fileMsg.File.ChunkCount != 3 {
		t.Fatalf("expected 3-chunk file blob, got %+v", fileMsg.File)
	}

	// Node B (headless auto-download 100 MB) should automatically pull and assemble the file.
	waitUntil(t, 8*time.Second, "B auto-downloads file and syncs text", func() bool {
		msgs, _ := nodeB.svc.ListMessages(20, "")
		if len(msgs) < 2 {
			return false
		}
		task, _ := nodeB.svc.GetTransfer(fileMsg.BlobHash)
		return task != nil && task.State == model.TransferDone
	})

	// Verify FTS5 search works on Node B across SQLite.
	found, err := nodeB.svc.SearchMessages("tailchat", 10)
	if err != nil || len(found) != 1 {
		t.Fatalf("B SearchMessages expected 1 result, got %d (err=%v)", len(found), err)
	}

	// 3. Node A goes completely offline! Node C (mobile) must still be able to download the 2.3 MiB file from Node B (headless seeder).
	nodeA.stop(t)
	nodeA = nil

	waitUntil(t, 5*time.Second, "C sees file message metadata", func() bool {
		msgs, _ := nodeC.svc.ListMessages(20, "")
		return len(msgs) >= 2
	})

	if err := nodeC.svc.DownloadFile(ctx, fileMsg.BlobHash); err != nil {
		t.Fatalf("C DownloadFile from B seeder: %v", err)
	}
	waitUntil(t, 8*time.Second, "C completes download from B after A went offline", func() bool {
		task, _ := nodeC.svc.GetTransfer(fileMsg.BlobHash)
		return task != nil && task.State == model.TransferDone
	})

	// Verify downloaded file bytes on C match original payload bit-for-bit.
	cMsgs, err := nodeC.svc.ListMessages(20, "")
	if err != nil {
		t.Fatalf("C ListMessages: %v", err)
	}
	var cLocalPath string
	for _, m := range cMsgs {
		if m.BlobHash == fileMsg.BlobHash && m.File != nil {
			cLocalPath = m.File.LocalPath
		}
	}
	if cLocalPath == "" {
		t.Fatal("expected C file message to have populated LocalPath")
	}
	gotBytes, err := os.ReadFile(cLocalPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", cLocalPath, err)
	}
	if !bytes.Equal(gotBytes, payload) {
		t.Fatal("downloaded payload on C does not match original file bytes")
	}

	// 4. Restart Node A from persisted SQLite + CAS, verify it reloads identity & history and catches up with B/C.
	nodeA = startNode(t, net, "MacBook", "macos", filepath.Join(tmp, "nodeA"), model.DefaultAutoDownloadDesktopBytes)
	if _, err := nodeC.svc.SendText(ctx, "sent while MacBook was restarting"); err != nil {
		t.Fatalf("C SendText: %v", err)
	}
	waitUntil(t, 5*time.Second, "restarted A catches up message from C", func() bool {
		res, _ := nodeA.svc.SearchMessages("restarting", 10)
		return len(res) == 1
	})

	// 5. Hot-switch DERP on Node A -> RouteEpoch increments and propagates to B without losing membership.
	customDERP := model.DERPConfig{
		Mode:             model.DERPModeCustomRegion,
		RegionID:         901,
		CustomHost:       "derp.selfhosted.example",
		CustomDERPPort:   443,
		CustomSTUNPort:   3478,
		CustomRegionName: "HomeDERP",
	}
	if err := nodeA.svc.UpdateDERP(ctx, customDERP); err != nil {
		t.Fatalf("A UpdateDERP: %v", err)
	}
	aID := nodeA.svc.Identity().DeviceID
	waitUntil(t, 5*time.Second, "B receives updated DERP route epoch for A", func() bool {
		devs, _ := nodeB.svc.ListDevices(false)
		for _, d := range devs {
			if d.DeviceID == aID && d.Route.DERP.CustomHost == "derp.selfhosted.example" && d.RouteEpoch >= 2 {
				return true
			}
		}
		return false
	})

	// 6. Revoke C from A -> B marks C revoked.
	cID := nodeC.svc.Identity().DeviceID
	if err := nodeA.svc.RevokeDevice(ctx, cID); err != nil {
		t.Fatalf("A RevokeDevice(C): %v", err)
	}
	waitUntil(t, 5*time.Second, "B marks C revoked", func() bool {
		devs, _ := nodeB.svc.ListDevices(true)
		for _, d := range devs {
			if d.DeviceID == cID && d.Revoked {
				return true
			}
		}
		return false
	})
}

func TestFullStackDesktopAIIntegrationSyncsToPairedPhone(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// Build the real cmd/tailchat binary once for CLI + stdio MCP end-to-end execution.
	binPath := filepath.Join(tmp, "tailchat")
	if out, err := exec.Command("go", "build", "-o", binPath, "../cmd/tailchat").CombinedOutput(); err != nil {
		t.Fatalf("build cmd/tailchat: %v\n%s", err, string(out))
	}

	memNet := transport.NewMemNetwork()
	desktop := startNode(t, memNet, "MacStudio", "macos", filepath.Join(tmp, "desktop"), model.DefaultAutoDownloadDesktopBytes)
	defer desktop.stop(t)
	phone := startNode(t, memNet, "iPhone 17 Pro", "ios", filepath.Join(tmp, "phone"), model.DefaultAutoDownloadDesktopBytes)
	defer phone.stop(t)

	// Pair phone with desktop.
	pairCode, _, err := desktop.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("CreatePairingCode: %v", err)
	}
	if err := phone.svc.JoinWithPairingCode(ctx, pairCode); err != nil {
		t.Fatalf("JoinWithPairingCode: %v", err)
	}
	waitUntil(t, 5*time.Second, "desktop sees phone online", func() bool {
		for _, st := range desktop.svc.PeerStatuses() {
			if st.Connected {
				return true
			}
		}
		return false
	})

	// Start real aiapi.Manager on desktop.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("pick port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	mgr := aiapi.NewManager(desktop.svc, aiapi.Options{DataDir: desktop.dataDir, Version: "1.8.0-e2e"})
	defer mgr.Close()
	if err := mgr.SetPort(ctx, port); err != nil {
		t.Fatalf("SetPort: %v", err)
	}
	if err := mgr.SetEnabled(ctx, true); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	st := mgr.Status()
	if !st.Running || st.Token == "" {
		t.Fatalf("AI manager not running: %+v", st)
	}

	// 1. Real CLI `tailchat send` text.
	if out, err := exec.Command(binPath, "send", "--data-dir", desktop.dataDir, "--json", "Hello phone from AI CLI").CombinedOutput(); err != nil {
		t.Fatalf("CLI send text failed: %v\n%s", err, string(out))
	}

	// 2. Real CLI `tailchat send -f` file.
	sampleFile := filepath.Join(tmp, "ai-report.txt")
	sampleBytes := []byte("AI-generated report synced via TailChat P2P")
	if err := os.WriteFile(sampleFile, sampleBytes, 0o644); err != nil {
		t.Fatalf("write sample file: %v", err)
	}
	if out, err := exec.Command(binPath, "send", "--data-dir", desktop.dataDir, "--json", "-f", sampleFile).CombinedOutput(); err != nil {
		t.Fatalf("CLI send file failed: %v\n%s", err, string(out))
	}

	// 3. Real CLI `tailchat mcp` stdio proxy.
	mcpIn := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"e2e","version":"1.0"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"send_text","arguments":{"text":"Hello phone from stdio MCP"}}}`,
	}, "\n") + "\n"
	mcpCmd := exec.Command(binPath, "mcp", "--data-dir", desktop.dataDir)
	mcpCmd.Stdin = strings.NewReader(mcpIn)
	var mcpOut, mcpErr bytes.Buffer
	mcpCmd.Stdout = &mcpOut
	mcpCmd.Stderr = &mcpErr
	if err := mcpCmd.Run(); err != nil {
		t.Fatalf("CLI mcp failed: %v\nstderr=%s", err, mcpErr.String())
	}
	if strings.Contains(mcpOut.String(), `"isError":true`) {
		t.Fatalf("stdio MCP returned error: %s", mcpOut.String())
	}

	// 4. Direct Streamable HTTP POST /mcp.
	req, _ := http.NewRequest(http.MethodPost, st.MCPURL, strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"send_text","arguments":{"text":"Hello phone from HTTP MCP"}}}`))
	req.Header.Set("Authorization", "Bearer "+st.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("HTTP /mcp failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("HTTP /mcp status = %d, want 200", resp.StatusCode)
	}
	var rpcResp struct {
		Result struct {
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil || rpcResp.Result.IsError {
		t.Fatalf("HTTP /mcp error: err=%v resp=%+v", err, rpcResp)
	}

	// 5. Verify paired phone received all 4 items AND downloaded the file intact!
	waitUntil(t, 8*time.Second, "phone receives all 4 AI-sent messages and file", func() bool {
		msgs, err := phone.svc.ListMessages(20, "")
		if err != nil || len(msgs) < 4 {
			return false
		}
		var sawCLI, sawStdio, sawHTTP, sawFile bool
		for _, m := range msgs {
			switch m.TextBody {
			case "Hello phone from AI CLI":
				sawCLI = true
			case "Hello phone from stdio MCP":
				sawStdio = true
			case "Hello phone from HTTP MCP":
				sawHTTP = true
			}
			if m.Kind == model.MessageKindFile && m.File != nil && m.File.FileName == "ai-report.txt" {
				if localPath, err := phone.svc.ResolveLocalFile(ctx, m.BlobHash); err == nil && localPath != "" {
					if data, err := os.ReadFile(localPath); err == nil && bytes.Equal(data, sampleBytes) {
						sawFile = true
					}
				}
			}
		}
		return sawCLI && sawStdio && sawHTTP && sawFile
	})
}

func TestFullStackChannelIsolationLateJoinAndTargetedPairing(t *testing.T) {
	ctx := context.Background()
	net := transport.NewMemNetwork()
	tmp := t.TempDir()

	nodeA := startNode(t, net, "MacBook", "macos", filepath.Join(tmp, "nodeA"), model.DefaultAutoDownloadDesktopBytes)
	defer nodeA.stop(t)
	nodeB := startNode(t, net, "HomeNAS", "headless", filepath.Join(tmp, "nodeB"), 100*1024*1024)
	defer nodeB.stop(t)
	nodeC := startNode(t, net, "iPhone", "ios", filepath.Join(tmp, "nodeC"), 10*1024*1024)
	defer nodeC.stop(t)

	// Form 3-node mesh: B pairs to A, C pairs to B.
	codeAB, _, err := nodeA.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("A.CreatePairingCode: %v", err)
	}
	if err := nodeB.svc.JoinWithPairingCode(ctx, codeAB); err != nil {
		t.Fatalf("B.JoinWithPairingCode: %v", err)
	}
	waitUntil(t, 5*time.Second, "A and B paired", func() bool {
		devs, _ := nodeA.svc.ListDevices(false)
		return len(devs) == 2
	})

	codeBC, _, err := nodeB.svc.CreatePairingCode(ctx, 120)
	if err != nil {
		t.Fatalf("B.CreatePairingCode: %v", err)
	}
	if err := nodeC.svc.JoinWithPairingCode(ctx, codeBC); err != nil {
		t.Fatalf("C.JoinWithPairingCode: %v", err)
	}
	for _, n := range []*testNode{nodeA, nodeB, nodeC} {
		waitUntil(t, 5*time.Second, n.name+" sees all 3 devices", func() bool {
			devs, _ := n.svc.ListDevices(false)
			return len(devs) == 3
		})
	}

	idA := nodeA.svc.Identity().DeviceID
	idB := nodeB.svc.Identity().DeviceID
	idC := nodeC.svc.Identity().DeviceID

	// 1. Create channel "work" with A and B only.
	workCh, err := nodeA.svc.CreateChannel(ctx, "Work", []string{idA, idB})
	if err != nil {
		t.Fatalf("A.CreateChannel(Work): %v", err)
	}
	waitUntil(t, 5*time.Second, "B and C learn Work channel", func() bool {
		chB, _ := nodeB.svc.GetChannel(workCh.ChannelID)
		chC, _ := nodeC.svc.GetChannel(workCh.ChannelID)
		return chB != nil && chB.HasMember(idB) && chC != nil && !chC.HasMember(idC)
	})

	// 2. Send text + file in Work; B auto-downloads, C receives nothing in Work.
	if _, err := nodeA.svc.SendTextInChannel(ctx, workCh.ChannelID, "work-only alpha"); err != nil {
		t.Fatalf("A.SendTextInChannel(work): %v", err)
	}
	workFileBytes := []byte("work-channel-binary-payload-for-integration-test")
	workFileMsg, err := nodeA.svc.SendBytesInChannel(ctx, workCh.ChannelID, "roadmap.txt", "text/plain", workFileBytes)
	if err != nil {
		t.Fatalf("A.SendBytesInChannel(work): %v", err)
	}
	waitUntil(t, 6*time.Second, "B receives work messages and downloads roadmap.txt", func() bool {
		msgs, _ := nodeB.svc.ListChannelMessages(workCh.ChannelID, 20, "")
		if len(msgs) != 2 {
			return false
		}
		task, _ := nodeB.svc.GetTransfer(workFileMsg.BlobHash)
		return task != nil && task.State == model.TransferDone
	})

	// Send newer messages in default from A so A's default AuthorSeq exceeds Work's AuthorSeq.
	if _, err := nodeA.svc.SendText(ctx, "default-general-hello"); err != nil {
		t.Fatalf("A.SendText(default): %v", err)
	}
	waitUntil(t, 5*time.Second, "C receives default message while Work remains isolated", func() bool {
		defMsgs, _ := nodeC.svc.ListMessages(20, "")
		workMsgs, _ := nodeC.svc.ListChannelMessages(workCh.ChannelID, 20, "")
		return len(defMsgs) == 1 && len(workMsgs) == 0
	})

	// C cannot fetch chunks of work-only blob from A.
	chunkStream, err := nodeC.tr.OpenStream(ctx, idA, model.StreamKindChunkData)
	if err != nil {
		t.Fatalf("C.OpenStream(ChunkData): %v", err)
	}
	if err := syncproto.WriteFrame(chunkStream, syncproto.ChunkRequest{
		BlobHash: workFileMsg.BlobHash,
		Index:    0,
	}); err != nil {
		t.Fatalf("WriteFrame(ChunkRequest): %v", err)
	}
	var chunkResp syncproto.ChunkResponse
	if err := syncproto.ReadFrame(chunkStream, &chunkResp); err != nil {
		t.Fatalf("ReadFrame(ChunkResponse): %v", err)
	}
	_ = chunkStream.Close()
	if chunkResp.Error != "access denied: peer not in blob channel" {
		t.Fatalf("expected chunk access denied error, got %q", chunkResp.Error)
	}

	// 3. Late-join C to Work -> C syncs full Work history & auto-downloads roadmap.txt.
	if err := nodeA.svc.AddChannelMember(ctx, workCh.ChannelID, idC); err != nil {
		t.Fatalf("A.AddChannelMember(Work, C): %v", err)
	}
	var cDownloadedPath string
	waitUntil(t, 8*time.Second, "C late-joins Work and syncs full history + file", func() bool {
		msgs, _ := nodeC.svc.ListChannelMessages(workCh.ChannelID, 20, "")
		if len(msgs) != 2 {
			return false
		}
		blob, _ := nodeC.st.GetFileBlob(workFileMsg.BlobHash)
		if blob == nil || blob.LocalPath == "" {
			return false
		}
		if _, err := os.Stat(blob.LocalPath); err != nil {
			return false
		}
		cDownloadedPath = blob.LocalPath
		return true
	})

	// 4. Remove C from Work -> C wipes Work DB messages & FTS while preserving downloaded file on disk.
	if err := nodeA.svc.RemoveChannelMember(ctx, workCh.ChannelID, idC); err != nil {
		t.Fatalf("A.RemoveChannelMember(Work, C): %v", err)
	}
	waitUntil(t, 5*time.Second, "C clears Work DB messages after removal", func() bool {
		ch, _ := nodeC.svc.GetChannel(workCh.ChannelID)
		if ch == nil || ch.HasMember(idC) {
			return false
		}
		msgs, _ := nodeC.svc.ListChannelMessages(workCh.ChannelID, 20, "")
		found, _ := nodeC.svc.SearchChannelMessages(workCh.ChannelID, "alpha", 10)
		return len(msgs) == 0 && len(found) == 0
	})
	if diskBytes, err := os.ReadFile(cDownloadedPath); err != nil || !bytes.Equal(diskBytes, workFileBytes) {
		t.Fatalf("C's downloaded file %q must be preserved on disk after channel removal: err=%v", cDownloadedPath, err)
	}

	// 5. Host A generates channel-targeted pairing code for Work -> Node D joins both default and Work.
	codeWorkD, tokD, err := nodeA.svc.CreateChannelPairingCode(ctx, workCh.ChannelID, 120)
	if err != nil {
		t.Fatalf("A.CreateChannelPairingCode: %v", err)
	}
	if tokD.ChannelID != workCh.ChannelID {
		t.Fatalf("PairingToken.ChannelID = %q, want %q", tokD.ChannelID, workCh.ChannelID)
	}
	nodeD := startNode(t, net, "iPad", "ios", filepath.Join(tmp, "nodeD"), 10*1024*1024)
	defer nodeD.stop(t)
	if err := nodeD.svc.JoinWithPairingCode(ctx, codeWorkD); err != nil {
		t.Fatalf("D.JoinWithPairingCode: %v", err)
	}
	idD := nodeD.svc.Identity().DeviceID
	waitUntil(t, 6*time.Second, "D joins default & Work and syncs both channels", func() bool {
		defCh, _ := nodeD.svc.GetChannel(model.DefaultChannelID)
		wCh, _ := nodeD.svc.GetChannel(workCh.ChannelID)
		if defCh == nil || !defCh.HasMember(idD) || wCh == nil || !wCh.HasMember(idD) {
			return false
		}
		defMsgs, _ := nodeD.svc.ListMessages(20, "")
		wMsgs, _ := nodeD.svc.ListChannelMessages(workCh.ChannelID, 20, "")
		return len(defMsgs) == 1 && len(wMsgs) == 2
	})

	// 6. Delete Work propagates cleanly, while DeleteChannel(default) is rejected.
	if err := nodeA.svc.DeleteChannel(ctx, model.DefaultChannelID); err == nil {
		t.Fatal("expected DeleteChannel(default) to be rejected")
	}
	if err := nodeA.svc.DeleteChannel(ctx, workCh.ChannelID); err != nil {
		t.Fatalf("A.DeleteChannel(Work): %v", err)
	}
	for _, n := range []*testNode{nodeA, nodeB, nodeD} {
		waitUntil(t, 5*time.Second, n.name+" removes deleted Work channel and cleans DB", func() bool {
			ch, _ := n.svc.GetChannel(workCh.ChannelID)
			msgs, _ := n.svc.ListChannelMessages(workCh.ChannelID, 20, "")
			return (ch == nil || ch.Deleted) && len(msgs) == 0
		})
	}
}
