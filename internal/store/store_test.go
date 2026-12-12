package store

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"tailchat/internal/model"
)

func openTestStore(t *testing.T) (*SQLiteStore, string) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "nested", "tailchat.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open(%q) failed: %v", dbPath, err)
	}
	t.Cleanup(func() {
		_ = st.Close()
	})
	return st, dbPath
}

func TestIdentityAndConfigPersistence(t *testing.T) {
	st, dbPath := openTestStore(t)

	// Unset state returns (nil, nil).
	id, err := st.LoadIdentity()
	if err != nil || id != nil {
		t.Fatalf("expected (nil, nil) identity, got (%+v, %v)", id, err)
	}
	cfg, err := st.LoadConfig()
	if err != nil || cfg != nil {
		t.Fatalf("expected (nil, nil) config, got (%+v, %v)", cfg, err)
	}

	wantID := model.LocalIdentity{
		DeviceID:        "nodekey:dev-1",
		NodePrivateKey:  "privkey:secret",
		PresharedKey:    "psk:123",
		SignPublicKey:   bytes.Repeat([]byte{0x01}, 32),
		SignPrivateKey:  bytes.Repeat([]byte{0x02}, 64),
		GroupID:         "grp-001",
		GroupPublicKey:  bytes.Repeat([]byte{0x03}, 32),
		GroupPrivateKey: bytes.Repeat([]byte{0x04}, 64),
		DeviceName:      "MacBook Pro",
		Platform:        "macos",
		RouteEpoch:      7,
	}
	if err := st.SaveIdentity(wantID); err != nil {
		t.Fatalf("SaveIdentity: %v", err)
	}

	wantCfg := model.AppConfig{
		DeviceName:           "MacBook Pro",
		DERP:                 model.DefaultDERPConfig(),
		AutoDownloadMaxBytes: model.DefaultAutoDownloadDesktopBytes,
		MaxDownloadBytesPerS: 1024 * 1024,
		DownloadDir:          "/tmp/downloads",
		MinimizeToTray:       true,
		GlobalHotkey:         "Cmd+Shift+T",
	}
	if err := st.SaveConfig(wantCfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	// Reopen database to verify true disk persistence.
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	st2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st2.Close()

	gotID, err := st2.LoadIdentity()
	if err != nil || gotID == nil {
		t.Fatalf("LoadIdentity after reopen: (%+v, %v)", gotID, err)
	}
	if gotID.DeviceID != wantID.DeviceID || gotID.RouteEpoch != wantID.RouteEpoch || !bytes.Equal(gotID.SignPublicKey, wantID.SignPublicKey) {
		t.Fatalf("identity mismatch: got %+v, want %+v", gotID, wantID)
	}

	gotCfg, err := st2.LoadConfig()
	if err != nil || gotCfg == nil {
		t.Fatalf("LoadConfig after reopen: (%+v, %v)", gotCfg, err)
	}
	if gotCfg.DeviceName != wantCfg.DeviceName || gotCfg.DERP.RegionID != wantCfg.DERP.RegionID || !gotCfg.MinimizeToTray {
		t.Fatalf("config mismatch: got %+v, want %+v", gotCfg, wantCfg)
	}
}

func TestDevicesAndMemberEvents(t *testing.T) {
	st, _ := openTestStore(t)

	if dev, err := st.GetDevice("missing"); err != nil || dev != nil {
		t.Fatalf("expected (nil, nil) for missing device, got (%+v, %v)", dev, err)
	}

	devSelf := model.Device{
		DeviceID:      "dev-self",
		Name:          "Self Mac",
		Platform:      "macos",
		SignPublicKey: bytes.Repeat([]byte{0xAA}, 32),
		Route: model.RouteRecord{
			DeviceID:    "dev-self",
			TailcatAddr: "tc-self",
			DERP:        model.DefaultDERPConfig(),
			RouteEpoch:  1,
		},
		RouteEpoch: 1,
		AddedAt:    1000,
		LastSeenAt: 2000,
		IsSelf:     true,
	}
	devPeer := model.Device{
		DeviceID:   "dev-peer",
		Name:       "iPhone",
		Platform:   "ios",
		RouteEpoch: 2,
		AddedAt:    1500,
	}
	devRevoked := model.Device{
		DeviceID:   "dev-old",
		Name:       "Old Laptop",
		Platform:   "linux",
		Revoked:    true,
		RouteEpoch: 3,
		AddedAt:    1200,
	}

	for _, d := range []model.Device{devSelf, devPeer, devRevoked} {
		if err := st.UpsertDevice(d); err != nil {
			t.Fatalf("UpsertDevice(%s): %v", d.DeviceID, err)
		}
	}

	// Update peer name and route.
	devPeer.Name = "iPhone 16"
	devPeer.Route.TailcatAddr = "tc-iphone-new"
	devPeer.RouteEpoch = 5
	if err := st.UpsertDevice(devPeer); err != nil {
		t.Fatalf("UpsertDevice update: %v", err)
	}

	gotPeer, err := st.GetDevice("dev-peer")
	if err != nil || gotPeer == nil {
		t.Fatalf("GetDevice: (%+v, %v)", gotPeer, err)
	}
	if gotPeer.Name != "iPhone 16" || gotPeer.Route.TailcatAddr != "tc-iphone-new" || gotPeer.RouteEpoch != 5 {
		t.Fatalf("updated device mismatch: %+v", gotPeer)
	}

	active, err := st.ListDevices(false)
	if err != nil {
		t.Fatalf("ListDevices(false): %v", err)
	}
	if len(active) != 2 || !active[0].IsSelf || active[1].DeviceID != "dev-peer" {
		t.Fatalf("unexpected active devices: %+v", active)
	}

	all, err := st.ListDevices(true)
	if err != nil {
		t.Fatalf("ListDevices(true): %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("expected 3 devices including revoked, got %d", len(all))
	}

	// Member events dedupe and ordering.
	ev1 := model.MemberEvent{
		EventID:        "01EV0001",
		GroupID:        "grp-1",
		Kind:           model.MemberEventAdd,
		TargetDeviceID: "dev-peer",
		DeviceName:     "iPhone",
		Epoch:          1,
		CreatedAt:      100,
	}
	ev2 := model.MemberEvent{
		EventID:        "01EV0002",
		GroupID:        "grp-1",
		Kind:           model.MemberEventRevoke,
		TargetDeviceID: "dev-old",
		Epoch:          2,
		CreatedAt:      200,
	}

	inserted, err := st.SaveMemberEvent(ev1)
	if err != nil || !inserted {
		t.Fatalf("first SaveMemberEvent(ev1): inserted=%v err=%v", inserted, err)
	}
	inserted, err = st.SaveMemberEvent(ev1)
	if err != nil || inserted {
		t.Fatalf("duplicate SaveMemberEvent(ev1): inserted=%v err=%v", inserted, err)
	}
	if inserted, err := st.SaveMemberEvent(ev2); err != nil || !inserted {
		t.Fatalf("SaveMemberEvent(ev2): inserted=%v err=%v", inserted, err)
	}

	evs, err := st.ListMemberEvents()
	if err != nil {
		t.Fatalf("ListMemberEvents: %v", err)
	}
	if len(evs) != 2 || evs[0].EventID != "01EV0001" || evs[1].EventID != "01EV0002" {
		t.Fatalf("unexpected member events: %+v", evs)
	}
}

func TestMessagesPaginationTombstonesAndVectorClock(t *testing.T) {
	st, _ := openTestStore(t)

	// Concurrent NextAuthorSeq must produce unique monotonic values.
	const nConcurrent = 10
	var wg sync.WaitGroup
	seqs := make(chan uint64, nConcurrent)
	for i := 0; i < nConcurrent; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := st.NextAuthorSeq("dev-concurrent")
			if err != nil {
				t.Errorf("NextAuthorSeq: %v", err)
				return
			}
			seqs <- s
		}()
	}
	wg.Wait()
	close(seqs)

	seenSeq := make(map[uint64]bool)
	for s := range seqs {
		if seenSeq[s] {
			t.Fatalf("duplicate seq %d generated concurrently", s)
		}
		seenSeq[s] = true
	}
	if len(seenSeq) != nConcurrent {
		t.Fatalf("expected %d unique seqs, got %d", nConcurrent, len(seenSeq))
	}

	// Empty vector clock should be non-nil empty map.
	vc, err := st.VectorClock(model.DefaultChannelID)
	if err != nil || vc == nil || len(vc) != 0 {
		t.Fatalf("expected empty non-nil vector clock, got (%+v, %v)", vc, err)
	}

	blobHash := model.Blake3Hex([]byte("report content"))
	fileBlob := &model.FileBlob{
		BlobHash:    blobHash,
		FileName:    "quarterly_report.pdf",
		FileSize:    14,
		MimeType:    "application/pdf",
		ChunkSize:   model.DefaultChunkSize,
		ChunkCount:  1,
		ChunkHashes: []string{blobHash},
		Seeders:     []string{"dev-A"},
	}

	msgs := []model.Message{
		{MsgID: "01MSG0001", AuthorDeviceID: "dev-A", AuthorName: "Mac", AuthorSeq: 1, Kind: model.MessageKindText, TextBody: "first message", CreatedAt: 1001},
		{MsgID: "01MSG0002", AuthorDeviceID: "dev-A", AuthorName: "Mac", AuthorSeq: 2, Kind: model.MessageKindText, TextBody: "secret to delete", CreatedAt: 1002},
		{MsgID: "01MSG0003", AuthorDeviceID: "dev-B", AuthorName: "Phone", AuthorSeq: 1, Kind: model.MessageKindFile, TextBody: "check pdf", BlobHash: blobHash, File: fileBlob, CreatedAt: 1003},
		{MsgID: "01MSG0004", AuthorDeviceID: "dev-B", AuthorName: "Phone", AuthorSeq: 2, Kind: model.MessageKindText, TextBody: "fourth message", CreatedAt: 1004},
		{MsgID: "01MSG0005", AuthorDeviceID: "dev-A", AuthorName: "Mac", AuthorSeq: 3, Kind: model.MessageKindText, TextBody: "fifth message", CreatedAt: 1005},
		{MsgID: "01MSG0006", AuthorDeviceID: "dev-A", AuthorName: "Mac", AuthorSeq: 4, Kind: model.MessageKindTombstone, TargetMsgID: "01MSG0002", CreatedAt: 1006},
	}

	for _, m := range msgs {
		ins, err := st.SaveMessage(m)
		if err != nil || !ins {
			t.Fatalf("SaveMessage(%s): inserted=%v err=%v", m.MsgID, ins, err)
		}
	}
	// Duplicate insert must return inserted=false.
	if ins, err := st.SaveMessage(msgs[0]); err != nil || ins {
		t.Fatalf("duplicate SaveMessage: inserted=%v err=%v", ins, err)
	}

	// GetMessage hydrates FileBlob and normalizes ChannelID to DefaultChannelID.
	gotFileMsg, err := st.GetMessage("01MSG0003")
	if err != nil || gotFileMsg == nil || gotFileMsg.File == nil {
		t.Fatalf("GetMessage(01MSG0003) failed to hydrate file: (%+v, %v)", gotFileMsg, err)
	}
	if gotFileMsg.ChannelID != model.DefaultChannelID {
		t.Fatalf("expected ChannelID %q, got %q", model.DefaultChannelID, gotFileMsg.ChannelID)
	}
	if gotFileMsg.File.FileName != "quarterly_report.pdf" || len(gotFileMsg.File.Seeders) != 1 {
		t.Fatalf("hydrated file mismatch: %+v", gotFileMsg.File)
	}

	// ListMessages excludes both the tombstoned message (01MSG0002) and the tombstone (01MSG0006),
	// returning newest-capped messages in ascending chronological order.
	page1, err := st.ListMessages("", 2, "")
	if err != nil {
		t.Fatalf("ListMessages page1: %v", err)
	}
	if len(page1) != 2 || page1[0].MsgID != "01MSG0004" || page1[1].MsgID != "01MSG0005" {
		t.Fatalf("unexpected page1: %+v", page1)
	}

	// Paginate older messages using beforeMsgID.
	page2, err := st.ListMessages(model.DefaultChannelID, 2, page1[0].MsgID)
	if err != nil {
		t.Fatalf("ListMessages page2: %v", err)
	}
	if len(page2) != 2 || page2[0].MsgID != "01MSG0001" || page2[1].MsgID != "01MSG0003" {
		t.Fatalf("unexpected page2 (should skip tombstoned 01MSG0002): %+v", page2)
	}
	if page2[1].File == nil || page2[1].File.FileName != "quarterly_report.pdf" {
		t.Fatalf("ListMessages did not hydrate File: %+v", page2[1])
	}

	// VectorClock reflects highest seq per author including tombstones.
	vc, err = st.VectorClock(model.DefaultChannelID)
	if err != nil {
		t.Fatalf("VectorClock: %v", err)
	}
	if vc["dev-A"] != 4 || vc["dev-B"] != 2 {
		t.Fatalf("unexpected VectorClock: %+v", vc)
	}

	// MessagesAfterClock MUST include tombstones so deletes propagate across devices!
	delta, err := st.MessagesAfterClock(model.DefaultChannelID, model.VectorClock{"dev-A": 2, "dev-B": 2}, 10)
	if err != nil {
		t.Fatalf("MessagesAfterClock: %v", err)
	}
	if len(delta) != 2 || delta[0].MsgID != "01MSG0005" || delta[1].MsgID != "01MSG0006" || delta[1].Kind != model.MessageKindTombstone {
		t.Fatalf("unexpected MessagesAfterClock delta: %+v", delta)
	}

	// Partial vector clock missing dev-B should return all of dev-B's messages + newer dev-A messages.
	partialDelta, err := st.MessagesAfterClock("", model.VectorClock{"dev-A": 3}, 10)
	if err != nil {
		t.Fatalf("MessagesAfterClock partial: %v", err)
	}
	if len(partialDelta) != 3 || partialDelta[0].MsgID != "01MSG0003" || partialDelta[1].MsgID != "01MSG0004" || partialDelta[2].MsgID != "01MSG0006" {
		t.Fatalf("unexpected partial delta: %+v", partialDelta)
	}
	if partialDelta[0].File == nil || partialDelta[0].File.BlobHash != blobHash {
		t.Fatalf("MessagesAfterClock did not hydrate File: %+v", partialDelta[0])
	}
}

func TestSearchMessagesFTSAndSpecialChars(t *testing.T) {
	st, _ := openTestStore(t)

	hash1 := model.Blake3Hex([]byte("design spec"))
	hash2 := model.Blake3Hex([]byte("late blob"))

	entries := []model.Message{
		{MsgID: "01S0001", AuthorDeviceID: "d1", AuthorName: "A", AuthorSeq: 1, Kind: model.MessageKindText, TextBody: "Deploy tailchat gateway to Tokyo DERP", CreatedAt: 1},
		{MsgID: "01S0002", AuthorDeviceID: "d1", AuthorName: "A", AuthorSeq: 2, Kind: model.MessageKindText, TextBody: "Use C++20 with foo-bar and 100%_exact match", CreatedAt: 2},
		{MsgID: "01S0003", AuthorDeviceID: "d1", AuthorName: "A", AuthorSeq: 3, Kind: model.MessageKindFile, TextBody: "attached mockup", BlobHash: hash1, File: &model.FileBlob{
			BlobHash: hash1, FileName: "architecture_v2.png", FileSize: 11, MimeType: "image/png",
		}, CreatedAt: 3},
		{MsgID: "01S0004", AuthorDeviceID: "d1", AuthorName: "A", AuthorSeq: 4, Kind: model.MessageKindText, TextBody: "deleted secret Tokyo note", CreatedAt: 4},
		{MsgID: "01S0005", AuthorDeviceID: "d1", AuthorName: "A", AuthorSeq: 5, Kind: model.MessageKindTombstone, TargetMsgID: "01S0004", CreatedAt: 5},
		{MsgID: "01S0006", AuthorDeviceID: "d1", AuthorName: "A", AuthorSeq: 6, Kind: model.MessageKindFile, TextBody: "late metadata file", BlobHash: hash2, CreatedAt: 6},
	}
	for _, m := range entries {
		if _, err := st.SaveMessage(m); err != nil {
			t.Fatalf("SaveMessage(%s): %v", m.MsgID, err)
		}
	}

	// Upsert file blob AFTER message save -> FTS index must sync file_name.
	if err := st.UpsertFileBlob(model.FileBlob{
		BlobHash: hash2,
		FileName: "invoice_2026_final.pdf",
		FileSize: 9,
		MimeType: "application/pdf",
	}); err != nil {
		t.Fatalf("UpsertFileBlob: %v", err)
	}

	// Standard FTS5 query matches non-tombstoned message only.
	res, err := st.SearchMessages("", "Tokyo", 10)
	if err != nil {
		t.Fatalf("SearchMessages(Tokyo): %v", err)
	}
	if len(res) != 1 || res[0].MsgID != "01S0001" {
		t.Fatalf("expected only 01S0001 (01S0004 is tombstoned), got %+v", res)
	}

	// Search by file_name works via FTS5 and hydrates File.
	res, err = st.SearchMessages(model.DefaultChannelID, "architecture_v2", 10)
	if err != nil {
		t.Fatalf("SearchMessages(architecture_v2): %v", err)
	}
	if len(res) != 1 || res[0].MsgID != "01S0003" || res[0].File == nil {
		t.Fatalf("expected hydrated 01S0003, got %+v", res)
	}

	// Search by late-upserted file_name works.
	res, err = st.SearchMessages(model.DefaultChannelID, "invoice_2026_final", 10)
	if err != nil {
		t.Fatalf("SearchMessages(invoice_2026_final): %v", err)
	}
	if len(res) != 1 || res[0].MsgID != "01S0006" {
		t.Fatalf("expected 01S0006 after UpsertFileBlob FTS sync, got %+v", res)
	}

	// Queries with FTS5 syntax chars must NOT error and must match via graceful LIKE fallback.
	specialQueries := []struct {
		query  string
		wantID string
	}{
		{"C++20", "01S0002"},
		{"foo-bar", "01S0002"},
		{"100%_exact", "01S0002"},
		{"architecture_v2.png", "01S0003"},
		{`"unbalanced quote`, ""},
		{`(a:b) OR *`, ""},
	}
	for _, tc := range specialQueries {
		got, err := st.SearchMessages(model.DefaultChannelID, tc.query, 10)
		if err != nil {
			t.Fatalf("SearchMessages(%q) errored: %v", tc.query, err)
		}
		if tc.wantID == "" {
			if len(got) != 0 {
				t.Fatalf("SearchMessages(%q) expected 0 hits, got %+v", tc.query, got)
			}
		} else if len(got) != 1 || got[0].MsgID != tc.wantID {
			t.Fatalf("SearchMessages(%q) expected %s, got %+v", tc.query, tc.wantID, got)
		}
	}
}

func TestBlobSeedersAndTransferTasks(t *testing.T) {
	st, _ := openTestStore(t)

	h := model.Blake3Hex([]byte("blob-data"))
	if err := st.UpsertFileBlob(model.FileBlob{
		BlobHash:   h,
		FileName:   "video.mp4",
		FileSize:   1024,
		MimeType:   "video/mp4",
		ChunkSize:  model.DefaultChunkSize,
		ChunkCount: 1,
		LocalPath:  "/cas/blobs/xx/yy",
		Seeders:    []string{"dev-1"},
	}); err != nil {
		t.Fatalf("UpsertFileBlob: %v", err)
	}

	// Upserting remote metadata without LocalPath must preserve LocalPath and merge seeders.
	if err := st.UpsertFileBlob(model.FileBlob{
		BlobHash:   h,
		FileName:   "video.mp4",
		FileSize:   1024,
		ChunkCount: 1,
		Seeders:    []string{"dev-2"},
	}); err != nil {
		t.Fatalf("UpsertFileBlob merge: %v", err)
	}

	if err := st.AddBlobSeeder(h, "dev-1"); err != nil {
		t.Fatalf("AddBlobSeeder dup: %v", err)
	}
	if err := st.AddBlobSeeder(h, "dev-3"); err != nil {
		t.Fatalf("AddBlobSeeder new: %v", err)
	}

	blob, err := st.GetFileBlob(h)
	if err != nil || blob == nil {
		t.Fatalf("GetFileBlob: (%+v, %v)", blob, err)
	}
	if blob.LocalPath != "/cas/blobs/xx/yy" {
		t.Fatalf("LocalPath was overwritten: %q", blob.LocalPath)
	}
	if len(blob.Seeders) != 3 {
		t.Fatalf("expected 3 deduplicated seeders, got %v", blob.Seeders)
	}

	// Transfer tasks round-trip.
	bm := model.NewChunkBitmap(5)
	bm = model.SetChunk(bm, 0)
	bm = model.SetChunk(bm, 3)

	task := model.TransferTask{
		BlobHash:    h,
		Direction:   model.TransferDownload,
		State:       model.TransferRunning,
		ChunkCount:  5,
		ChunkBitmap: bm,
		BytesDone:   2048,
		BytesTotal:  5120,
		UpdatedAt:   time.Now().UnixMilli(),
	}
	if err := st.UpsertTransferTask(task); err != nil {
		t.Fatalf("UpsertTransferTask: %v", err)
	}
	gotTask, err := st.GetTransferTask(h)
	if err != nil || gotTask == nil {
		t.Fatalf("GetTransferTask: (%+v, %v)", gotTask, err)
	}
	if !model.HasChunk(gotTask.ChunkBitmap, 0) || model.HasChunk(gotTask.ChunkBitmap, 1) || !model.HasChunk(gotTask.ChunkBitmap, 3) {
		t.Fatalf("chunk bitmap did not round-trip: %x", gotTask.ChunkBitmap)
	}

	tasks, err := st.ListTransferTasks()
	if err != nil || len(tasks) != 1 {
		t.Fatalf("ListTransferTasks: (%+v, %v)", tasks, err)
	}
}

func TestCASIngestMultiChunkAndDeleteSource(t *testing.T) {
	casDir := filepath.Join(t.TempDir(), "cas")
	cas, err := NewCAS(casDir)
	if err != nil {
		t.Fatalf("NewCAS: %v", err)
	}

	// Create a >2.5 MiB random payload (3 chunks: 1 MiB, 1 MiB, 512 KiB + 123 bytes).
	size := 2*model.DefaultChunkSize + 512*1024 + 123
	payload := make([]byte, size)
	if _, err := rand.Read(payload); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}

	srcPath := filepath.Join(t.TempDir(), "archive.bin")
	if err := os.WriteFile(srcPath, payload, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	blob, err := cas.IngestFile(srcPath)
	if err != nil {
		t.Fatalf("IngestFile: %v", err)
	}
	if blob.FileSize != int64(size) {
		t.Fatalf("FileSize = %d, want %d", blob.FileSize, size)
	}
	if blob.ChunkCount != 3 || len(blob.ChunkHashes) != 3 {
		t.Fatalf("ChunkCount = %d (hashes=%d), want 3", blob.ChunkCount, len(blob.ChunkHashes))
	}
	if wantHash := model.Blake3Hex(payload); blob.BlobHash != wantHash {
		t.Fatalf("BlobHash = %s, want %s", blob.BlobHash, wantHash)
	}
	if p, ok := cas.HasCompleteBlob(blob.BlobHash); !ok || p == "" {
		t.Fatalf("HasCompleteBlob returned (%q, %v)", p, ok)
	}

	// Delete the original source file and confirm ReadChunk still returns every chunk accurately.
	if err := os.Remove(srcPath); err != nil {
		t.Fatalf("Remove source: %v", err)
	}

	var reassembled []byte
	for i := 0; i < blob.ChunkCount; i++ {
		chunk, err := cas.ReadChunk(blob.BlobHash, i)
		if err != nil {
			t.Fatalf("ReadChunk(%d): %v", i, err)
		}
		if model.Blake3Hex(chunk) != blob.ChunkHashes[i] {
			t.Fatalf("chunk %d hash mismatch", i)
		}
		reassembled = append(reassembled, chunk...)
	}
	if !bytes.Equal(reassembled, payload) {
		t.Fatalf("reassembled chunks differ from original payload")
	}
}

func TestCASZeroByteFile(t *testing.T) {
	cas, err := NewCAS(filepath.Join(t.TempDir(), "cas"))
	if err != nil {
		t.Fatalf("NewCAS: %v", err)
	}

	emptyFile := filepath.Join(t.TempDir(), "empty.txt")
	if err := os.WriteFile(emptyFile, nil, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	blob, err := cas.IngestFile(emptyFile)
	if err != nil {
		t.Fatalf("IngestFile(empty): %v", err)
	}
	emptyHash := model.Blake3Hex(nil)
	if blob.BlobHash != emptyHash || blob.FileSize != 0 || blob.ChunkCount != 0 || len(blob.ChunkHashes) != 0 {
		t.Fatalf("unexpected empty FileBlob: %+v", blob)
	}
	if _, ok := cas.HasCompleteBlob(emptyHash); !ok {
		t.Fatalf("HasCompleteBlob(empty) should be true")
	}

	// Also verify IngestBytes + AssembleFile on 0-byte blob on a fresh receiver CAS.
	recvCAS, err := NewCAS(filepath.Join(t.TempDir(), "recv-cas"))
	if err != nil {
		t.Fatalf("NewCAS recv: %v", err)
	}
	outDir := filepath.Join(t.TempDir(), "downloads")
	outPath, err := recvCAS.AssembleFile(*blob, outDir)
	if err != nil {
		t.Fatalf("AssembleFile(empty): %v", err)
	}
	gotBytes, err := os.ReadFile(outPath)
	if err != nil || len(gotBytes) != 0 {
		t.Fatalf("assembled empty file read: len=%d err=%v", len(gotBytes), err)
	}

	blob2, err := recvCAS.IngestBytes("zero.dat", "", nil)
	if err != nil || blob2.BlobHash != emptyHash || blob2.ChunkCount != 0 {
		t.Fatalf("IngestBytes(empty): (%+v, %v)", blob2, err)
	}
}

func TestCASThumbnailGeneration(t *testing.T) {
	cas, err := NewCAS(filepath.Join(t.TempDir(), "cas"))
	if err != nil {
		t.Fatalf("NewCAS: %v", err)
	}

	// Generate a 600x400 noisy PNG (high entropy forces scaling down to stay <= 32KB).
	img := image.NewNRGBA(image.Rect(0, 0, 600, 400))
	noise := make([]byte, 600*400*3)
	_, _ = rand.Read(noise)
	for y := 0; y < 400; y++ {
		for x := 0; x < 600; x++ {
			off := (y*600 + x) * 3
			img.SetNRGBA(x, y, color.NRGBA{R: noise[off], G: noise[off+1], B: noise[off+2], A: 255})
		}
	}

	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	pngPath := filepath.Join(t.TempDir(), "noisy.png")
	if err := os.WriteFile(pngPath, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("WriteFile png: %v", err)
	}

	blob, err := cas.IngestFile(pngPath)
	if err != nil {
		t.Fatalf("IngestFile(png): %v", err)
	}
	if len(blob.ThumbnailWebP) == 0 {
		t.Fatalf("expected non-empty PNG thumbnail")
	}
	if len(blob.ThumbnailWebP) > model.MaxThumbnailBytes {
		t.Fatalf("thumbnail size %d exceeds MaxThumbnailBytes %d", len(blob.ThumbnailWebP), model.MaxThumbnailBytes)
	}
	thumbImg, err := png.Decode(bytes.NewReader(blob.ThumbnailWebP))
	if err != nil {
		t.Fatalf("thumbnail is not valid PNG: %v", err)
	}
	if thumbImg.Bounds().Dx() > 256 || thumbImg.Bounds().Dy() > 256 {
		t.Fatalf("thumbnail dimensions too large: %v", thumbImg.Bounds())
	}

	// Also verify JPEG via IngestBytes.
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	jpgBlob, err := cas.IngestBytes("photo.jpg", "image/jpeg", jpgBuf.Bytes())
	if err != nil {
		t.Fatalf("IngestBytes(jpg): %v", err)
	}
	if len(jpgBlob.ThumbnailWebP) == 0 || len(jpgBlob.ThumbnailWebP) > model.MaxThumbnailBytes {
		t.Fatalf("unexpected jpg thumbnail len: %d", len(jpgBlob.ThumbnailWebP))
	}
}

func TestCASOutOfOrderWriteChunkVerificationAndSanitization(t *testing.T) {
	senderCAS, err := NewCAS(filepath.Join(t.TempDir(), "sender"))
	if err != nil {
		t.Fatalf("NewCAS sender: %v", err)
	}
	recvCAS, err := NewCAS(filepath.Join(t.TempDir(), "recv"))
	if err != nil {
		t.Fatalf("NewCAS recv: %v", err)
	}

	// Prepare a 2.3 MiB payload (3 chunks).
	payload := make([]byte, 2*model.DefaultChunkSize+300*1024)
	_, _ = rand.Read(payload)

	blob, err := senderCAS.IngestBytes("photo.png", "application/octet-stream", payload)
	if err != nil {
		t.Fatalf("IngestBytes: %v", err)
	}

	// Chunk hash mismatch must be rejected without creating the chunk file.
	chunk0, err := senderCAS.ReadChunk(blob.BlobHash, 0)
	if err != nil {
		t.Fatalf("ReadChunk(0): %v", err)
	}
	corrupted := append([]byte(nil), chunk0...)
	corrupted[0] ^= 0xFF
	if err := recvCAS.WriteChunk(blob.BlobHash, 0, blob.ChunkHashes[0], corrupted); err == nil {
		t.Fatalf("expected WriteChunk to reject corrupted data")
	}
	if _, err := recvCAS.ReadChunk(blob.BlobHash, 0); err == nil {
		t.Fatalf("corrupted chunk must not be persisted on disk")
	}

	// Write chunks out-of-order: 2, 0, 1.
	for _, idx := range []int{2, 0, 1} {
		data, err := senderCAS.ReadChunk(blob.BlobHash, idx)
		if err != nil {
			t.Fatalf("ReadChunk(%d): %v", idx, err)
		}
		if err := recvCAS.WriteChunk(blob.BlobHash, idx, blob.ChunkHashes[idx], data); err != nil {
			t.Fatalf("WriteChunk(%d): %v", idx, err)
		}
	}

	// Assemble with path-traversal malicious filename -> must stay strictly inside outputDir.
	outDir := filepath.Join(t.TempDir(), "downloads")
	traversalBlob := *blob
	traversalBlob.FileName = "../../etc/passwd"
	outPath1, err := recvCAS.AssembleFile(traversalBlob, outDir)
	if err != nil {
		t.Fatalf("AssembleFile(traversal): %v", err)
	}
	if filepath.Dir(outPath1) != filepath.Clean(outDir) || filepath.Base(outPath1) != "passwd" {
		t.Fatalf("path traversal not sanitized: got %q (outDir=%q)", outPath1, outDir)
	}
	got1, err := os.ReadFile(outPath1)
	if err != nil || !bytes.Equal(got1, payload) {
		t.Fatalf("assembled file content mismatch")
	}
	if _, ok := recvCAS.HasCompleteBlob(blob.BlobHash); !ok {
		t.Fatalf("HasCompleteBlob should be true after AssembleFile")
	}

	// Windows-style traversal & NUL/control chars.
	winBlob := *blob
	winBlob.FileName = `..\..\evil\..\photo` + "\x00" + `.png`
	outPathWin, err := recvCAS.AssembleFile(winBlob, outDir)
	if err != nil {
		t.Fatalf("AssembleFile(win): %v", err)
	}
	if filepath.Dir(outPathWin) != filepath.Clean(outDir) || filepath.Base(outPathWin) != "photo.png" {
		t.Fatalf("unexpected windows sanitized path: %q", outPathWin)
	}

	// Collision deduplication: photo.png -> photo (1).png -> photo (2).png.
	dedupBlob := *blob
	dedupBlob.FileName = "photo.png"
	outPathDup1, err := recvCAS.AssembleFile(dedupBlob, outDir)
	if err != nil {
		t.Fatalf("AssembleFile(dup1): %v", err)
	}
	if filepath.Base(outPathDup1) != "photo (1).png" {
		t.Fatalf("expected 'photo (1).png', got %q", filepath.Base(outPathDup1))
	}
	outPathDup2, err := recvCAS.AssembleFile(dedupBlob, outDir)
	if err != nil {
		t.Fatalf("AssembleFile(dup2): %v", err)
	}
	if filepath.Base(outPathDup2) != "photo (2).png" {
		t.Fatalf("expected 'photo (2).png', got %q", filepath.Base(outPathDup2))
	}

	// Degenerate ".." filename falls back safely.
	dotBlob := *blob
	dotBlob.FileName = "../.."
	outPathDot, err := recvCAS.AssembleFile(dotBlob, outDir)
	if err != nil {
		t.Fatalf("AssembleFile(..): %v", err)
	}
	if filepath.Dir(outPathDot) != filepath.Clean(outDir) || !strings.HasPrefix(filepath.Base(outPathDot), "file-") {
		t.Fatalf("unexpected fallback path for '..': %q", outPathDot)
	}

	// AssembleFile with all valid chunks written under a mismatched root hash must fail
	// whole-file BLAKE3 verification and leave no complete blob behind.
	fakeRootHash := strings.Repeat("a", 64)
	for idx := 0; idx < blob.ChunkCount; idx++ {
		data, err := senderCAS.ReadChunk(blob.BlobHash, idx)
		if err != nil {
			t.Fatalf("ReadChunk(%d): %v", idx, err)
		}
		if err := recvCAS.WriteChunk(fakeRootHash, idx, blob.ChunkHashes[idx], data); err != nil {
			t.Fatalf("WriteChunk(fakeRoot, %d): %v", idx, err)
		}
	}
	badRootBlob := *blob
	badRootBlob.BlobHash = fakeRootHash
	if _, err := recvCAS.AssembleFile(badRootBlob, outDir); err == nil || !strings.Contains(err.Error(), "root hash mismatch") {
		t.Fatalf("expected root hash mismatch error, got: %v", err)
	}
	if _, ok := recvCAS.HasCompleteBlob(fakeRootHash); ok {
		t.Fatalf("HasCompleteBlob must remain false after failed AssembleFile")
	}
}

func TestLegacySchemaAutoMigrationAndDefaultChannelSeed(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")

	// Manually construct a pre-channel legacy SQLite database without channel_id, channels, or channel_events.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open legacy raw sqlite: %v", err)
	}
	legacyDDL := []string{
		`CREATE TABLE kv_meta (key TEXT PRIMARY KEY, value BLOB);`,
		`CREATE TABLE devices (
			device_id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			platform TEXT NOT NULL,
			sign_public_key BLOB,
			route_json BLOB,
			route_epoch INTEGER NOT NULL DEFAULT 0,
			revoked INTEGER NOT NULL DEFAULT 0,
			added_at INTEGER NOT NULL DEFAULT 0,
			last_seen_at INTEGER NOT NULL DEFAULT 0,
			is_self INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE TABLE member_events (
			event_id TEXT PRIMARY KEY,
			group_id TEXT NOT NULL,
			kind TEXT NOT NULL,
			target_device_id TEXT NOT NULL,
			epoch INTEGER NOT NULL DEFAULT 0,
			payload_json BLOB NOT NULL,
			created_at INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE TABLE messages (
			msg_id TEXT PRIMARY KEY,
			author_device_id TEXT NOT NULL,
			author_name TEXT NOT NULL,
			author_seq INTEGER NOT NULL,
			kind TEXT NOT NULL,
			text_body TEXT NOT NULL DEFAULT '',
			blob_hash TEXT NOT NULL DEFAULT '',
			target_msg_id TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE VIRTUAL TABLE messages_fts USING fts5(msg_id UNINDEXED, text_body, file_name);`,
		`CREATE TABLE file_blobs (
			blob_hash TEXT PRIMARY KEY,
			file_name TEXT NOT NULL DEFAULT '',
			file_size INTEGER NOT NULL DEFAULT 0,
			mime_type TEXT NOT NULL DEFAULT '',
			chunk_size INTEGER NOT NULL DEFAULT 0,
			chunk_count INTEGER NOT NULL DEFAULT 0,
			chunk_hashes_json BLOB,
			thumbnail_webp BLOB,
			local_path TEXT NOT NULL DEFAULT '',
			seeders_json BLOB
		);`,
		`CREATE TABLE transfer_tasks (
			blob_hash TEXT PRIMARY KEY,
			direction TEXT NOT NULL,
			state TEXT NOT NULL,
			chunk_count INTEGER NOT NULL DEFAULT 0,
			chunk_bitmap BLOB,
			bytes_done INTEGER NOT NULL DEFAULT 0,
			bytes_total INTEGER NOT NULL DEFAULT 0,
			last_error TEXT NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL DEFAULT 0
		);`,
		`INSERT INTO devices(device_id, name, platform, revoked, is_self) VALUES ('dev-z', 'Phone', 'ios', 0, 0);`,
		`INSERT INTO devices(device_id, name, platform, revoked, is_self) VALUES ('dev-a', 'Mac', 'macos', 0, 1);`,
		`INSERT INTO devices(device_id, name, platform, revoked, is_self) VALUES ('dev-revoked', 'Old', 'linux', 1, 0);`,
		`INSERT INTO messages(msg_id, author_device_id, author_name, author_seq, kind, text_body, created_at)
		 VALUES ('01LEGACY01', 'dev-a', 'Mac', 1, 'text', 'legacy hello world', 1000);`,
		`INSERT INTO messages_fts(msg_id, text_body, file_name) VALUES ('01LEGACY01', 'legacy hello world', '');`,
	}
	for _, stmt := range legacyDDL {
		if _, err := rawDB.Exec(stmt); err != nil {
			_ = rawDB.Close()
			t.Fatalf("exec legacy stmt %q: %v", stmt, err)
		}
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close legacy raw db: %v", err)
	}

	// Open with store.Open() -> should auto-migrate messages.channel_id and seed default channel.
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open(legacy): %v", err)
	}

	gotMsg, err := st.GetMessage("01LEGACY01")
	if err != nil || gotMsg == nil {
		t.Fatalf("GetMessage(01LEGACY01): (%+v, %v)", gotMsg, err)
	}
	if gotMsg.ChannelID != model.DefaultChannelID {
		t.Fatalf("legacy message ChannelID = %q, want %q", gotMsg.ChannelID, model.DefaultChannelID)
	}

	listed, err := st.ListMessages(model.DefaultChannelID, 10, "")
	if err != nil || len(listed) != 1 || listed[0].MsgID != "01LEGACY01" {
		t.Fatalf("ListMessages after migration: (%+v, %v)", listed, err)
	}

	defCh, err := st.GetChannel(model.DefaultChannelID)
	if err != nil || defCh == nil {
		t.Fatalf("GetChannel(default): (%+v, %v)", defCh, err)
	}
	if !defCh.IsDefault || defCh.Name != "" || defCh.Deleted {
		t.Fatalf("unexpected default channel metadata: %+v", defCh)
	}
	wantMembers := []string{"dev-a", "dev-z"}
	if !reflect.DeepEqual(defCh.Members, wantMembers) {
		t.Fatalf("seeded default members = %v, want %v", defCh.Members, wantMembers)
	}

	// Update default channel members and reopen: migration must NOT overwrite existing default row.
	defCh.Members = []string{"dev-a"}
	defCh.UpdatedAt = 5555
	if err := st.UpsertChannel(*defCh); err != nil {
		t.Fatalf("UpsertChannel(default): %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	st2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen migrated db: %v", err)
	}
	defer st2.Close()

	defCh2, err := st2.GetChannel("")
	if err != nil || defCh2 == nil {
		t.Fatalf("GetChannel after reopen: (%+v, %v)", defCh2, err)
	}
	if !reflect.DeepEqual(defCh2.Members, []string{"dev-a"}) || defCh2.UpdatedAt != 5555 {
		t.Fatalf("reopen overwrote default channel: %+v", defCh2)
	}
}

func TestChannelAndChannelEventCRUD(t *testing.T) {
	st, _ := openTestStore(t)

	// Fresh store automatically seeds the default channel.
	chList, err := st.ListChannels(false)
	if err != nil {
		t.Fatalf("ListChannels initial: %v", err)
	}
	if len(chList) != 1 || chList[0].ChannelID != model.DefaultChannelID || !chList[0].IsDefault {
		t.Fatalf("expected seeded default channel, got %+v", chList)
	}
	if ch, err := st.GetChannel("nonexistent"); err != nil || ch != nil {
		t.Fatalf("expected (nil, nil) for missing channel, got (%+v, %v)", ch, err)
	}

	// Upsert channels with unsorted/duplicate members and varying timestamps/deleted state.
	chOps := model.Channel{
		ChannelID: "ch-b",
		Name:      "Ops",
		Members:   []string{"dev-3", "dev-1", "dev-3", "", "dev-2"},
		CreatedAt: 200,
		UpdatedAt: 200,
	}
	chEng := model.Channel{
		ChannelID: "ch-a",
		Name:      "Engineering",
		Members:   []string{"dev-2", "dev-1"},
		CreatedAt: 200,
		UpdatedAt: 200,
	}
	chEarly := model.Channel{
		ChannelID: "ch-early",
		Name:      "Announcements",
		Members:   nil,
		CreatedAt: 100,
		UpdatedAt: 100,
	}
	chDeleted := model.Channel{
		ChannelID: "ch-del",
		Name:      "Archived",
		Members:   []string{"dev-1"},
		Deleted:   true,
		CreatedAt: 50,
		UpdatedAt: 300,
	}
	for _, ch := range []model.Channel{chOps, chEng, chEarly, chDeleted} {
		if err := st.UpsertChannel(ch); err != nil {
			t.Fatalf("UpsertChannel(%s): %v", ch.ChannelID, err)
		}
	}

	gotOps, err := st.GetChannel("ch-b")
	if err != nil || gotOps == nil {
		t.Fatalf("GetChannel(ch-b): (%+v, %v)", gotOps, err)
	}
	if !reflect.DeepEqual(gotOps.Members, []string{"dev-1", "dev-2", "dev-3"}) {
		t.Fatalf("members not sorted/deduped: %v", gotOps.Members)
	}

	// ListChannels(false) excludes deleted and orders: is_default DESC, created_at ASC, channel_id ASC.
	active, err := st.ListChannels(false)
	if err != nil {
		t.Fatalf("ListChannels(false): %v", err)
	}
	wantActiveOrder := []string{model.DefaultChannelID, "ch-early", "ch-a", "ch-b"}
	if len(active) != len(wantActiveOrder) {
		t.Fatalf("active channel count = %d, want %d (%+v)", len(active), len(wantActiveOrder), active)
	}
	for i, wantID := range wantActiveOrder {
		if active[i].ChannelID != wantID {
			t.Fatalf("active[%d].ChannelID = %q, want %q", i, active[i].ChannelID, wantID)
		}
	}

	// ListChannels(true) includes deleted, still sorted properly.
	all, err := st.ListChannels(true)
	if err != nil {
		t.Fatalf("ListChannels(true): %v", err)
	}
	wantAllOrder := []string{model.DefaultChannelID, "ch-del", "ch-early", "ch-a", "ch-b"}
	if len(all) != len(wantAllOrder) {
		t.Fatalf("all channel count = %d, want %d", len(all), len(wantAllOrder))
	}
	for i, wantID := range wantAllOrder {
		if all[i].ChannelID != wantID {
			t.Fatalf("all[%d].ChannelID = %q, want %q", i, all[i].ChannelID, wantID)
		}
	}

	// SaveChannelEvent idempotency and ListChannelEvents ordering (created_at ASC, event_id ASC).
	ev2 := model.ChannelEvent{
		EventID:        "01CEV002",
		GroupID:        "grp-1",
		ChannelID:      "ch-a",
		Kind:           model.ChannelEventRename,
		Name:           "Eng Core",
		IssuerDeviceID: "dev-1",
		CreatedAt:      200,
	}
	ev1b := model.ChannelEvent{
		EventID:        "01CEV001B",
		GroupID:        "grp-1",
		ChannelID:      "ch-a",
		Kind:           model.ChannelEventMemberAdd,
		TargetDeviceID: "dev-2",
		IssuerDeviceID: "dev-1",
		CreatedAt:      100,
	}
	ev1a := model.ChannelEvent{
		EventID:        "01CEV001A",
		GroupID:        "grp-1",
		ChannelID:      "ch-a",
		Kind:           model.ChannelEventCreate,
		Name:           "Engineering",
		Members:        []string{"dev-1"},
		IssuerDeviceID: "dev-1",
		CreatedAt:      100,
	}

	for _, ev := range []model.ChannelEvent{ev2, ev1b, ev1a} {
		ins, err := st.SaveChannelEvent(ev)
		if err != nil || !ins {
			t.Fatalf("SaveChannelEvent(%s): inserted=%v err=%v", ev.EventID, ins, err)
		}
	}
	// Duplicate must return inserted=false.
	if ins, err := st.SaveChannelEvent(ev1a); err != nil || ins {
		t.Fatalf("duplicate SaveChannelEvent: inserted=%v err=%v", ins, err)
	}

	evs, err := st.ListChannelEvents()
	if err != nil {
		t.Fatalf("ListChannelEvents: %v", err)
	}
	wantEvIDs := []string{"01CEV001A", "01CEV001B", "01CEV002"}
	if len(evs) != len(wantEvIDs) {
		t.Fatalf("ListChannelEvents len = %d, want %d", len(evs), len(wantEvIDs))
	}
	for i, id := range wantEvIDs {
		if evs[i].EventID != id {
			t.Fatalf("evs[%d].EventID = %q, want %q", i, evs[i].EventID, id)
		}
	}
}

func TestChannelScopedIsolationAndVectorClocks(t *testing.T) {
	st, _ := openTestStore(t)

	// Insert messages with identical keywords and authors across default and ch-eng.
	msgs := []model.Message{
		// Default channel (explicit and empty)
		{MsgID: "01M001", ChannelID: "", AuthorDeviceID: "dev-A", AuthorName: "A", AuthorSeq: 1, Kind: model.MessageKindText, TextBody: "deploy gateway alpha-v1", CreatedAt: 10},
		{MsgID: "01M002", ChannelID: model.DefaultChannelID, AuthorDeviceID: "dev-B", AuthorName: "B", AuthorSeq: 1, Kind: model.MessageKindText, TextBody: "default note C++20", CreatedAt: 20},
		// ch-eng channel
		{MsgID: "01M003", ChannelID: "ch-eng", AuthorDeviceID: "dev-A", AuthorName: "A", AuthorSeq: 2, Kind: model.MessageKindText, TextBody: "deploy gateway eng-only", CreatedAt: 30},
		{MsgID: "01M004", ChannelID: "ch-eng", AuthorDeviceID: "dev-A", AuthorName: "A", AuthorSeq: 3, Kind: model.MessageKindText, TextBody: "eng C++20 secret", CreatedAt: 40},
		{MsgID: "01M005", ChannelID: "ch-eng", AuthorDeviceID: "dev-A", AuthorName: "A", AuthorSeq: 4, Kind: model.MessageKindTombstone, TargetMsgID: "01M004", CreatedAt: 50},
		// ch-ops channel
		{MsgID: "01M006", ChannelID: "ch-ops", AuthorDeviceID: "dev-C", AuthorName: "C", AuthorSeq: 1, Kind: model.MessageKindText, TextBody: "ops only", CreatedAt: 60},
	}
	for _, m := range msgs {
		if ins, err := st.SaveMessage(m); err != nil || !ins {
			t.Fatalf("SaveMessage(%s): ins=%v err=%v", m.MsgID, ins, err)
		}
	}

	// ListMessages isolation
	defMsgs, err := st.ListMessages(model.DefaultChannelID, 10, "")
	if err != nil || len(defMsgs) != 2 || defMsgs[0].MsgID != "01M001" || defMsgs[1].MsgID != "01M002" {
		t.Fatalf("default ListMessages: (%+v, %v)", defMsgs, err)
	}
	engMsgs, err := st.ListMessages("ch-eng", 10, "")
	if err != nil || len(engMsgs) != 1 || engMsgs[0].MsgID != "01M003" {
		t.Fatalf("ch-eng ListMessages: (%+v, %v)", engMsgs, err)
	}

	// SearchMessages FTS5 isolation
	ftsDef, err := st.SearchMessages("", "gateway", 10)
	if err != nil || len(ftsDef) != 1 || ftsDef[0].MsgID != "01M001" {
		t.Fatalf("FTS default SearchMessages: (%+v, %v)", ftsDef, err)
	}
	ftsEng, err := st.SearchMessages("ch-eng", "gateway", 10)
	if err != nil || len(ftsEng) != 1 || ftsEng[0].MsgID != "01M003" {
		t.Fatalf("FTS ch-eng SearchMessages: (%+v, %v)", ftsEng, err)
	}
	ftsOps, err := st.SearchMessages("ch-ops", "gateway", 10)
	if err != nil || len(ftsOps) != 0 {
		t.Fatalf("FTS ch-ops SearchMessages expected empty: (%+v, %v)", ftsOps, err)
	}

	// SearchMessages LIKE fallback isolation (special chars C++20)
	likeDef, err := st.SearchMessages(model.DefaultChannelID, "C++20", 10)
	if err != nil || len(likeDef) != 1 || likeDef[0].MsgID != "01M002" {
		t.Fatalf("LIKE default SearchMessages: (%+v, %v)", likeDef, err)
	}
	likeEng, err := st.SearchMessages("ch-eng", "C++20", 10)
	if err != nil || len(likeEng) != 0 {
		t.Fatalf("LIKE ch-eng SearchMessages (tombstoned 01M004): (%+v, %v)", likeEng, err)
	}

	// MessagesAfterClock isolation (includes tombstones in ch-eng, excludes other channels)
	deltaEng, err := st.MessagesAfterClock("ch-eng", model.VectorClock{"dev-A": 2}, 10)
	if err != nil || len(deltaEng) != 2 || deltaEng[0].MsgID != "01M004" || deltaEng[1].MsgID != "01M005" {
		t.Fatalf("ch-eng MessagesAfterClock: (%+v, %v)", deltaEng, err)
	}
	deltaDef, err := st.MessagesAfterClock("", model.VectorClock{"dev-A": 1}, 10)
	if err != nil || len(deltaDef) != 1 || deltaDef[0].MsgID != "01M002" {
		t.Fatalf("default MessagesAfterClock: (%+v, %v)", deltaDef, err)
	}

	// VectorClock per channel
	vcDef, err := st.VectorClock("")
	if err != nil || vcDef["dev-A"] != 1 || vcDef["dev-B"] != 1 || vcDef["dev-C"] != 0 {
		t.Fatalf("default VectorClock: (%+v, %v)", vcDef, err)
	}
	vcEng, err := st.VectorClock("ch-eng")
	if err != nil || vcEng["dev-A"] != 4 || len(vcEng) != 1 {
		t.Fatalf("ch-eng VectorClock: (%+v, %v)", vcEng, err)
	}

	// ChannelVectorClocks across all channels
	cvc, err := st.ChannelVectorClocks()
	if err != nil {
		t.Fatalf("ChannelVectorClocks: %v", err)
	}
	wantCVC := model.ChannelVectorClock{
		model.DefaultChannelID: {"dev-A": 1, "dev-B": 1},
		"ch-eng":               {"dev-A": 4},
		"ch-ops":               {"dev-C": 1},
	}
	if !reflect.DeepEqual(cvc, wantCVC) {
		t.Fatalf("ChannelVectorClocks = %+v, want %+v", cvc, wantCVC)
	}
}

func TestDeleteMessagesByChannelNextAuthorSeqMonotonicAndBlobChannels(t *testing.T) {
	st, dbPath := openTestStore(t)

	sharedHash := model.Blake3Hex([]byte("shared-attachment"))
	sharedBlob := &model.FileBlob{
		BlobHash:   sharedHash,
		FileName:   "shared_deck.pdf",
		FileSize:   17,
		MimeType:   "application/pdf",
		ChunkSize:  model.DefaultChunkSize,
		ChunkCount: 1,
		LocalPath:  "/cas/blobs/ab/shared",
		Seeders:    []string{"dev-A"},
	}

	// Advance NextAuthorSeq for dev-A: 1, 2, 3.
	for i := uint64(1); i <= 3; i++ {
		seq, err := st.NextAuthorSeq("dev-A")
		if err != nil || seq != i {
			t.Fatalf("NextAuthorSeq step %d = (%d, %v)", i, seq, err)
		}
	}

	// Save messages in ch-a, ch-b, and ch-c (tombstoned in ch-c), plus SaveMessage with higher AuthorSeq=7.
	entries := []model.Message{
		{MsgID: "01D001", ChannelID: "ch-a", AuthorDeviceID: "dev-A", AuthorName: "A", AuthorSeq: 1, Kind: model.MessageKindText, TextBody: "alpha room msg", CreatedAt: 10},
		{MsgID: "01D002", ChannelID: "ch-a", AuthorDeviceID: "dev-A", AuthorName: "A", AuthorSeq: 2, Kind: model.MessageKindFile, TextBody: "shared in a", BlobHash: sharedHash, File: sharedBlob, CreatedAt: 20},
		{MsgID: "01D003", ChannelID: "ch-b", AuthorDeviceID: "dev-A", AuthorName: "A", AuthorSeq: 3, Kind: model.MessageKindFile, TextBody: "shared in b", BlobHash: sharedHash, File: sharedBlob, CreatedAt: 30},
		{MsgID: "01D004", ChannelID: "ch-c", AuthorDeviceID: "dev-A", AuthorName: "A", AuthorSeq: 4, Kind: model.MessageKindFile, TextBody: "shared in c", BlobHash: sharedHash, File: sharedBlob, CreatedAt: 40},
		{MsgID: "01D005", ChannelID: "ch-c", AuthorDeviceID: "dev-A", AuthorName: "A", AuthorSeq: 7, Kind: model.MessageKindTombstone, TargetMsgID: "01D004", CreatedAt: 50},
	}
	for _, m := range entries {
		if ins, err := st.SaveMessage(m); err != nil || !ins {
			t.Fatalf("SaveMessage(%s): ins=%v err=%v", m.MsgID, ins, err)
		}
	}

	// BlobChannelIDs should return sorted ["ch-a", "ch-b"], excluding tombstoned ch-c.
	chIDs, err := st.BlobChannelIDs(sharedHash)
	if err != nil {
		t.Fatalf("BlobChannelIDs: %v", err)
	}
	if !reflect.DeepEqual(chIDs, []string{"ch-a", "ch-b"}) {
		t.Fatalf("BlobChannelIDs = %v, want [ch-a ch-b]", chIDs)
	}
	if emptyIDs, err := st.BlobChannelIDs(""); err != nil || len(emptyIDs) != 0 {
		t.Fatalf("BlobChannelIDs(\"\") = (%v, %v), want empty", emptyIDs, err)
	}

	// DeleteMessagesByChannel("ch-a") cleans messages & FTS in ch-a, leaves ch-b and file_blobs intact.
	if err := st.DeleteMessagesByChannel("ch-a"); err != nil {
		t.Fatalf("DeleteMessagesByChannel(ch-a): %v", err)
	}

	if msgsA, err := st.ListMessages("ch-a", 10, ""); err != nil || len(msgsA) != 0 {
		t.Fatalf("ch-a ListMessages after delete: (%+v, %v)", msgsA, err)
	}
	if ftsA, err := st.SearchMessages("ch-a", "alpha", 10); err != nil || len(ftsA) != 0 {
		t.Fatalf("ch-a SearchMessages after delete: (%+v, %v)", ftsA, err)
	}
	if ftsFileA, err := st.SearchMessages("ch-a", "shared_deck", 10); err != nil || len(ftsFileA) != 0 {
		t.Fatalf("ch-a SearchMessages(file) after delete: (%+v, %v)", ftsFileA, err)
	}

	// ch-b and file_blobs remain intact.
	if msgsB, err := st.ListMessages("ch-b", 10, ""); err != nil || len(msgsB) != 1 || msgsB[0].MsgID != "01D003" {
		t.Fatalf("ch-b ListMessages after ch-a delete: (%+v, %v)", msgsB, err)
	}
	if blob, err := st.GetFileBlob(sharedHash); err != nil || blob == nil || blob.LocalPath != "/cas/blobs/ab/shared" {
		t.Fatalf("file_blobs should remain intact after DeleteMessagesByChannel: (%+v, %v)", blob, err)
	}
	chIDsAfter, err := st.BlobChannelIDs(sharedHash)
	if err != nil || !reflect.DeepEqual(chIDsAfter, []string{"ch-b"}) {
		t.Fatalf("BlobChannelIDs after ch-a delete = (%v, %v), want [ch-b]", chIDsAfter, err)
	}

	// Also delete ch-b and ch-c so messages table has ZERO rows for dev-A, then close & reopen.
	if err := st.DeleteMessagesByChannel("ch-b"); err != nil {
		t.Fatalf("DeleteMessagesByChannel(ch-b): %v", err)
	}
	if err := st.DeleteMessagesByChannel("ch-c"); err != nil {
		t.Fatalf("DeleteMessagesByChannel(ch-c): %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	st2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st2.Close()

	// NextAuthorSeq must NOT regress even when messages table is completely empty after reopen!
	nextSeq, err := st2.NextAuthorSeq("dev-A")
	if err != nil {
		t.Fatalf("NextAuthorSeq after delete+reopen: %v", err)
	}
	if nextSeq != 8 {
		t.Fatalf("NextAuthorSeq regressed: got %d, want 8", nextSeq)
	}

	// Saving an older AuthorSeq (e.g. 2) after reopen must NOT pull the high-water mark backwards.
	if ins, err := st2.SaveMessage(model.Message{
		MsgID: "01D099", ChannelID: "ch-a", AuthorDeviceID: "dev-A", AuthorName: "A", AuthorSeq: 2, Kind: model.MessageKindText, TextBody: "late old seq", CreatedAt: 99,
	}); err != nil || !ins {
		t.Fatalf("SaveMessage old seq: ins=%v err=%v", ins, err)
	}
	nextSeq2, err := st2.NextAuthorSeq("dev-A")
	if err != nil {
		t.Fatalf("NextAuthorSeq after late old seq: %v", err)
	}
	if nextSeq2 != 9 {
		t.Fatalf("NextAuthorSeq regressed after old seq insert: got %d, want 9", nextSeq2)
	}
}
