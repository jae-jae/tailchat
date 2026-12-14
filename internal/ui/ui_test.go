package ui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/aiapi"
	"tailchat/internal/model"
)

type mockAppAPI struct {
	mu          sync.Mutex
	identity    model.LocalIdentity
	config      model.AppConfig
	channels    []model.Channel
	messages    []model.Message
	devices     []model.Device
	peers       []model.PeerConnStatus
	transfers   map[string]model.TransferTask
	subs        map[int]chan model.AppEvent
	nextSubID   int
	nextChNo    int
	nextMsgNo   int
	nextPairSeq int

	joinedCodes      []string
	joinedOpts       []model.JoinPairingOptions
	joinErrFn        func(code string, opts model.JoinPairingOptions) error
	revokedIDs       []string
	updatedDERPs     []model.DERPConfig
	downloadedHash   []string
	sentFiles        []string
	lastSearch       string
	cancelPairCnt    int
	clearedAllCount  int
	clearedChannels  []string
	resolvedHashes   []string
	resolvePaths     map[string]string
	localDirectAddrs []string
}

func newMockAppAPI() *mockAppAPI {
	now := time.Now().UnixMilli()
	m := &mockAppAPI{
		identity: model.LocalIdentity{
			DeviceID:   "dev-self-001",
			DeviceName: "MacBook Pro",
			Platform:   "macos",
			GroupID:    "grp-alpha",
			RouteEpoch: 3,
		},
		config: model.AppConfig{
			DeviceName:           "MacBook Pro",
			Language:             model.LanguageChinese,
			DERP:                 model.DefaultDERPConfig(),
			AutoDownloadMaxBytes: 20 * 1024 * 1024,
			MaxDownloadBytesPerS: 0,
			MinimizeToTray:       true,
			GlobalHotkey:         "CmdOrCtrl+Shift+T",
		},
		channels: []model.Channel{
			{
				ChannelID: model.DefaultChannelID,
				Name:      "",
				IsDefault: true,
				Members:   []string{"dev-self-001", "dev-peer-002"},
				CreatedAt: now - 120_000,
				UpdatedAt: now - 120_000,
			},
		},
		messages: []model.Message{
			{
				MsgID:          "msg-001",
				ChannelID:      model.DefaultChannelID,
				AuthorDeviceID: "dev-peer-002",
				AuthorName:     "iPhone 16",
				AuthorSeq:      1,
				Kind:           model.MessageKindText,
				TextBody:       "Hello from iPhone over Tailcat!",
				CreatedAt:      now - 60_000,
			},
			{
				MsgID:          "msg-002",
				ChannelID:      model.DefaultChannelID,
				AuthorDeviceID: "dev-peer-002",
				AuthorName:     "iPhone 16",
				AuthorSeq:      2,
				Kind:           model.MessageKindFile,
				BlobHash:       "blake3-abc123",
				CreatedAt:      now - 30_000,
				File: &model.FileBlob{
					BlobHash:   "blake3-abc123",
					FileName:   "design-spec.pdf",
					FileSize:   4 * 1024 * 1024,
					MimeType:   "application/pdf",
					ChunkSize:  model.DefaultChunkSize,
					ChunkCount: 4,
					Seeders:    []string{"dev-peer-002"},
				},
			},
		},
		devices: []model.Device{
			{
				DeviceID:   "dev-self-001",
				Name:       "MacBook Pro",
				Platform:   "macos",
				RouteEpoch: 3,
				IsSelf:     true,
			},
			{
				DeviceID:   "dev-peer-002",
				Name:       "iPhone 16",
				Platform:   "ios",
				RouteEpoch: 2,
			},
		},
		peers: []model.PeerConnStatus{
			{
				DeviceID:  "dev-peer-002",
				Connected: true,
				PathKind:  model.ConnPathDirect,
				Endpoint:  "192.168.1.42:41641",
				LatencyMs: 3.4,
				UpdatedAt: now,
			},
		},
		transfers: make(map[string]model.TransferTask),
		subs:      make(map[int]chan model.AppEvent),
		nextMsgNo: 10,
	}
	return m
}

func (m *mockAppAPI) emit(ev model.AppEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, ch := range m.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (m *mockAppAPI) Start(context.Context) error { return nil }
func (m *mockAppAPI) Close(context.Context) error { return nil }

func (m *mockAppAPI) Identity() model.LocalIdentity {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.identity
}

func (m *mockAppAPI) Config() model.AppConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.config.Clone()
}

func (m *mockAppAPI) LocalDirectAddrs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.config.DirectListenDisabled {
		return nil
	}
	return append([]string(nil), m.localDirectAddrs...)
}

func (m *mockAppAPI) UpdateConfig(_ context.Context, cfg model.AppConfig) error {
	m.mu.Lock()
	m.config = cfg
	m.mu.Unlock()
	m.emit(model.AppEvent{Type: model.EventConfigUpdated})
	return nil
}

func (m *mockAppAPI) UpdateDERP(_ context.Context, derp model.DERPConfig) error {
	m.mu.Lock()
	m.config.DERP = derp
	m.updatedDERPs = append(m.updatedDERPs, derp)
	m.mu.Unlock()
	m.emit(model.AppEvent{Type: model.EventConfigUpdated})
	return nil
}

func (m *mockAppAPI) ListChannels() ([]model.Channel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []model.Channel
	for _, ch := range m.channels {
		if ch.Deleted {
			continue
		}
		out = append(out, ch.Clone())
	}
	return out, nil
}

func (m *mockAppAPI) GetChannel(channelID string) (*model.Channel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := model.NormalizeChannelID(channelID)
	for _, ch := range m.channels {
		if ch.ChannelID == id && !ch.Deleted {
			c := ch.Clone()
			return &c, nil
		}
	}
	return nil, fmt.Errorf("channel %q not found", channelID)
}

func (m *mockAppAPI) CreateChannel(_ context.Context, name string, memberDeviceIDs []string) (*model.Channel, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil, fmt.Errorf("channel name cannot be empty")
	}
	seen := make(map[string]bool, len(memberDeviceIDs))
	var members []string
	for _, id := range memberDeviceIDs {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			members = append(members, id)
		}
	}
	if len(members) == 0 {
		return nil, fmt.Errorf("channel must have at least one member")
	}
	sort.Strings(members)

	m.mu.Lock()
	m.nextChNo++
	now := time.Now().UnixMilli()
	ch := model.Channel{
		ChannelID: fmt.Sprintf("ch-%03d", m.nextChNo),
		Name:      trimmed,
		Members:   members,
		CreatedAt: now,
		UpdatedAt: now,
	}
	m.channels = append(m.channels, ch.Clone())
	m.mu.Unlock()
	m.emit(model.AppEvent{Type: model.EventChannelsUpdated, ChannelID: ch.ChannelID})
	return &ch, nil
}

func (m *mockAppAPI) RenameChannel(_ context.Context, channelID, newName string) error {
	id := model.NormalizeChannelID(channelID)
	trimmed := strings.TrimSpace(newName)
	if id != model.DefaultChannelID && trimmed == "" {
		return fmt.Errorf("channel name cannot be empty")
	}
	m.mu.Lock()
	found := false
	for i := range m.channels {
		if m.channels[i].ChannelID == id && !m.channels[i].Deleted {
			m.channels[i].Name = trimmed
			m.channels[i].UpdatedAt = time.Now().UnixMilli()
			found = true
			break
		}
	}
	m.mu.Unlock()
	if !found {
		return fmt.Errorf("channel %q not found", channelID)
	}
	m.emit(model.AppEvent{Type: model.EventChannelsUpdated, ChannelID: id})
	return nil
}

func (m *mockAppAPI) DeleteChannel(_ context.Context, channelID string) error {
	id := model.NormalizeChannelID(channelID)
	if id == model.DefaultChannelID {
		return fmt.Errorf("cannot delete default channel")
	}
	m.mu.Lock()
	found := false
	for i := range m.channels {
		if m.channels[i].ChannelID == id && !m.channels[i].Deleted {
			m.channels[i].Deleted = true
			m.channels[i].UpdatedAt = time.Now().UnixMilli()
			found = true
			break
		}
	}
	m.mu.Unlock()
	if !found {
		return fmt.Errorf("channel %q not found", channelID)
	}
	m.emit(model.AppEvent{Type: model.EventChannelsUpdated, ChannelID: id})
	return nil
}

func (m *mockAppAPI) AddChannelMember(_ context.Context, channelID, deviceID string) error {
	id := model.NormalizeChannelID(channelID)
	devID := strings.TrimSpace(deviceID)
	if devID == "" {
		return fmt.Errorf("missing device id")
	}
	m.mu.Lock()
	found := false
	for i := range m.channels {
		if m.channels[i].ChannelID == id && !m.channels[i].Deleted {
			found = true
			if !m.channels[i].HasMember(devID) {
				m.channels[i].Members = append(m.channels[i].Members, devID)
				sort.Strings(m.channels[i].Members)
				m.channels[i].UpdatedAt = time.Now().UnixMilli()
			}
			break
		}
	}
	m.mu.Unlock()
	if !found {
		return fmt.Errorf("channel %q not found", channelID)
	}
	m.emit(model.AppEvent{Type: model.EventChannelsUpdated, ChannelID: id})
	return nil
}

func (m *mockAppAPI) RemoveChannelMember(_ context.Context, channelID, deviceID string) error {
	id := model.NormalizeChannelID(channelID)
	devID := strings.TrimSpace(deviceID)
	m.mu.Lock()
	found := false
	var err error
	for i := range m.channels {
		if m.channels[i].ChannelID == id && !m.channels[i].Deleted {
			found = true
			if len(m.channels[i].Members) <= 1 && m.channels[i].HasMember(devID) {
				err = fmt.Errorf("channel must have at least one member")
				break
			}
			out := m.channels[i].Members[:0]
			for _, mem := range m.channels[i].Members {
				if mem != devID {
					out = append(out, mem)
				}
			}
			m.channels[i].Members = out
			m.channels[i].UpdatedAt = time.Now().UnixMilli()
			break
		}
	}
	m.mu.Unlock()
	if !found {
		return fmt.Errorf("channel %q not found", channelID)
	}
	if err != nil {
		return err
	}
	m.emit(model.AppEvent{Type: model.EventChannelsUpdated, ChannelID: id})
	return nil
}

func (m *mockAppAPI) SendText(ctx context.Context, text string) (*model.Message, error) {
	return m.SendTextInChannel(ctx, model.DefaultChannelID, text)
}

func (m *mockAppAPI) SendTextInChannel(_ context.Context, channelID, text string) (*model.Message, error) {
	chID := model.NormalizeChannelID(channelID)
	m.mu.Lock()
	m.nextMsgNo++
	msg := model.Message{
		MsgID:          fmt.Sprintf("msg-%03d", m.nextMsgNo),
		ChannelID:      chID,
		AuthorDeviceID: m.identity.DeviceID,
		AuthorName:     m.identity.DeviceName,
		AuthorSeq:      uint64(m.nextMsgNo),
		Kind:           model.MessageKindText,
		TextBody:       text,
		CreatedAt:      time.Now().UnixMilli(),
	}
	m.messages = append(m.messages, msg)
	m.mu.Unlock()
	m.emit(model.AppEvent{Type: model.EventMessageAdded, ChannelID: chID, Message: &msg})
	return &msg, nil
}

func (m *mockAppAPI) SendFile(ctx context.Context, filePath string) (*model.Message, error) {
	return m.SendFileInChannel(ctx, model.DefaultChannelID, filePath)
}

func (m *mockAppAPI) SendFileInChannel(_ context.Context, channelID, filePath string) (*model.Message, error) {
	chID := model.NormalizeChannelID(channelID)
	m.mu.Lock()
	m.nextMsgNo++
	m.sentFiles = append(m.sentFiles, filePath)
	hash := fmt.Sprintf("blake3-file-%d", m.nextMsgNo)
	msg := model.Message{
		MsgID:          fmt.Sprintf("msg-%03d", m.nextMsgNo),
		ChannelID:      chID,
		AuthorDeviceID: m.identity.DeviceID,
		AuthorName:     m.identity.DeviceName,
		AuthorSeq:      uint64(m.nextMsgNo),
		Kind:           model.MessageKindFile,
		BlobHash:       hash,
		CreatedAt:      time.Now().UnixMilli(),
		File: &model.FileBlob{
			BlobHash:  hash,
			FileName:  filepath.Base(filePath),
			FileSize:  2048,
			LocalPath: filePath,
			Seeders:   []string{m.identity.DeviceID},
		},
	}
	m.messages = append(m.messages, msg)
	m.mu.Unlock()
	m.emit(model.AppEvent{Type: model.EventMessageAdded, ChannelID: chID, Message: &msg})
	return &msg, nil
}

func (m *mockAppAPI) SendBytes(ctx context.Context, fileName, mimeType string, data []byte) (*model.Message, error) {
	return m.SendBytesInChannel(ctx, model.DefaultChannelID, fileName, mimeType, data)
}

func (m *mockAppAPI) SendBytesInChannel(_ context.Context, channelID, fileName, mimeType string, data []byte) (*model.Message, error) {
	chID := model.NormalizeChannelID(channelID)
	m.mu.Lock()
	m.nextMsgNo++
	hash := fmt.Sprintf("blake3-bytes-%d", m.nextMsgNo)
	msg := model.Message{
		MsgID:          fmt.Sprintf("msg-%03d", m.nextMsgNo),
		ChannelID:      chID,
		AuthorDeviceID: m.identity.DeviceID,
		AuthorName:     m.identity.DeviceName,
		AuthorSeq:      uint64(m.nextMsgNo),
		Kind:           model.MessageKindFile,
		BlobHash:       hash,
		CreatedAt:      time.Now().UnixMilli(),
		File: &model.FileBlob{
			BlobHash:  hash,
			FileName:  fileName,
			FileSize:  int64(len(data)),
			MimeType:  mimeType,
			LocalPath: "/tmp/" + fileName,
			Seeders:   []string{m.identity.DeviceID},
		},
	}
	m.messages = append(m.messages, msg)
	m.mu.Unlock()
	m.emit(model.AppEvent{Type: model.EventMessageAdded, ChannelID: chID, Message: &msg})
	return &msg, nil
}

func (m *mockAppAPI) DeleteMessage(_ context.Context, msgID string) error {
	m.mu.Lock()
	out := m.messages[:0]
	for _, msg := range m.messages {
		if msg.MsgID != msgID {
			out = append(out, msg)
		}
	}
	m.messages = out
	m.mu.Unlock()
	m.emit(model.AppEvent{
		Type:    model.EventMessageDeleted,
		Message: &model.Message{TargetMsgID: msgID},
	})
	return nil
}

func (m *mockAppAPI) ClearAllMessages(_ context.Context) error {
	m.mu.Lock()
	m.clearedAllCount++
	removed := make([]string, 0, len(m.messages))
	for _, msg := range m.messages {
		removed = append(removed, msg.MsgID)
	}
	m.messages = nil
	m.mu.Unlock()
	for _, id := range removed {
		m.emit(model.AppEvent{
			Type:    model.EventMessageDeleted,
			Message: &model.Message{TargetMsgID: id},
		})
	}
	return nil
}

func (m *mockAppAPI) ClearChannelMessages(_ context.Context, channelID string) error {
	chID := model.NormalizeChannelID(channelID)
	m.mu.Lock()
	m.clearedAllCount++
	m.clearedChannels = append(m.clearedChannels, chID)
	var removed []string
	var kept []model.Message
	for _, msg := range m.messages {
		if model.NormalizeChannelID(msg.ChannelID) == chID {
			removed = append(removed, msg.MsgID)
		} else {
			kept = append(kept, msg)
		}
	}
	m.messages = kept
	m.mu.Unlock()
	for _, id := range removed {
		m.emit(model.AppEvent{
			Type:      model.EventMessageDeleted,
			ChannelID: chID,
			Message:   &model.Message{TargetMsgID: id, ChannelID: chID},
		})
	}
	return nil
}

func (m *mockAppAPI) ResolveLocalFile(_ context.Context, blobHash string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resolvedHashes = append(m.resolvedHashes, blobHash)
	if m.resolvePaths != nil {
		if p, ok := m.resolvePaths[blobHash]; ok && p != "" {
			return p, nil
		}
	}
	for _, msg := range m.messages {
		if msg.File != nil && msg.File.BlobHash == blobHash && msg.File.LocalPath != "" {
			return msg.File.LocalPath, nil
		}
	}
	return "", fmt.Errorf("local file not found for blob %s", blobHash)
}

func (m *mockAppAPI) ListMessages(limit int, beforeMsgID string) ([]model.Message, error) {
	return m.ListChannelMessages(model.DefaultChannelID, limit, beforeMsgID)
}

func (m *mockAppAPI) ListChannelMessages(channelID string, limit int, _ string) ([]model.Message, error) {
	chID := model.NormalizeChannelID(channelID)
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []model.Message
	for _, msg := range m.messages {
		if model.NormalizeChannelID(msg.ChannelID) == chID {
			out = append(out, msg)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

func (m *mockAppAPI) SearchMessages(query string, limit int) ([]model.Message, error) {
	return m.SearchChannelMessages(model.DefaultChannelID, query, limit)
}

func (m *mockAppAPI) SearchChannelMessages(channelID, query string, _ int) ([]model.Message, error) {
	chID := model.NormalizeChannelID(channelID)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastSearch = query
	q := strings.ToLower(query)
	var out []model.Message
	for _, msg := range m.messages {
		if model.NormalizeChannelID(msg.ChannelID) != chID {
			continue
		}
		if strings.Contains(strings.ToLower(msg.TextBody), q) ||
			(msg.File != nil && strings.Contains(strings.ToLower(msg.File.FileName), q)) {
			out = append(out, msg)
		}
	}
	return out, nil
}

func (m *mockAppAPI) DownloadFile(_ context.Context, blobHash string) error {
	m.mu.Lock()
	m.downloadedHash = append(m.downloadedHash, blobHash)
	task := model.TransferTask{
		BlobHash:   blobHash,
		Direction:  model.TransferDownload,
		State:      model.TransferRunning,
		BytesDone:  2 * 1024 * 1024,
		BytesTotal: 4 * 1024 * 1024,
	}
	m.transfers[blobHash] = task
	m.mu.Unlock()
	m.emit(model.AppEvent{Type: model.EventTransferUpdated, Transfer: &task})
	return nil
}

func (m *mockAppAPI) PauseTransfer(blobHash string) error {
	m.mu.Lock()
	task := m.transfers[blobHash]
	task.State = model.TransferPaused
	m.transfers[blobHash] = task
	m.mu.Unlock()
	m.emit(model.AppEvent{Type: model.EventTransferUpdated, Transfer: &task})
	return nil
}

func (m *mockAppAPI) CancelTransfer(blobHash string) error {
	m.mu.Lock()
	task := m.transfers[blobHash]
	task.State = model.TransferCancelled
	m.transfers[blobHash] = task
	m.mu.Unlock()
	m.emit(model.AppEvent{Type: model.EventTransferUpdated, Transfer: &task})
	return nil
}

func (m *mockAppAPI) GetTransfer(blobHash string) (*model.TransferTask, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.transfers[blobHash]; ok {
		return &t, nil
	}
	return nil, nil
}

func (m *mockAppAPI) ListTransfers() ([]model.TransferTask, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]model.TransferTask, 0, len(m.transfers))
	for _, t := range m.transfers {
		out = append(out, t)
	}
	return out, nil
}

func (m *mockAppAPI) HasActiveTransfers() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.transfers {
		if t.State == model.TransferRunning || t.State == model.TransferQueued {
			return true
		}
	}
	return false
}

func (m *mockAppAPI) ListDevices(includeRevoked bool) ([]model.Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []model.Device
	for _, d := range m.devices {
		if !includeRevoked && d.Revoked {
			continue
		}
		out = append(out, d)
	}
	return out, nil
}

func (m *mockAppAPI) PeerStatuses() []model.PeerConnStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]model.PeerConnStatus, len(m.peers))
	copy(out, m.peers)
	return out
}

func (m *mockAppAPI) CreatePairingCode(ctx context.Context, ttlSeconds int) (string, model.PairingToken, error) {
	return m.CreateChannelPairingCode(ctx, model.DefaultChannelID, ttlSeconds)
}

func (m *mockAppAPI) CreateChannelPairingCode(_ context.Context, channelID string, ttlSeconds int) (string, model.PairingToken, error) {
	m.mu.Lock()
	m.nextPairSeq++
	seq := m.nextPairSeq
	derp := m.config.DERP
	m.mu.Unlock()

	tok := model.PairingToken{
		Version:     1,
		GroupID:     "grp-alpha",
		ChannelID:   model.NormalizeChannelID(channelID),
		HostDevID:   "dev-self-001",
		HostName:    "MacBook Pro",
		TailcatAddr: "tc-test-addr-001",
		PairingPort: model.DefaultPairingPort,
		Secret:      fmt.Sprintf("one-time-secret-%03d", seq),
		DERP:        derp,
		ExpiresAt:   time.Now().Add(time.Duration(ttlSeconds) * time.Second).UnixMilli(),
	}
	code, err := tok.Encode()
	return code, tok, err
}

func (m *mockAppAPI) CancelPairing() error {
	m.mu.Lock()
	m.cancelPairCnt++
	m.mu.Unlock()
	return nil
}

func (m *mockAppAPI) JoinWithPairingCode(ctx context.Context, code string) error {
	return m.JoinWithPairingCodeWithOptions(ctx, code, model.JoinPairingOptions{})
}

func (m *mockAppAPI) JoinWithPairingCodeWithOptions(_ context.Context, code string, opts model.JoinPairingOptions) error {
	m.mu.Lock()
	m.joinedCodes = append(m.joinedCodes, code)
	m.joinedOpts = append(m.joinedOpts, opts)
	fn := m.joinErrFn
	m.mu.Unlock()
	if fn != nil {
		return fn(code, opts)
	}
	return nil
}

func (m *mockAppAPI) RevokeDevice(_ context.Context, deviceID string) error {
	m.mu.Lock()
	m.revokedIDs = append(m.revokedIDs, deviceID)
	for i := range m.devices {
		if m.devices[i].DeviceID == deviceID {
			m.devices[i].Revoked = true
		}
	}
	for i := range m.channels {
		out := m.channels[i].Members[:0]
		for _, mem := range m.channels[i].Members {
			if mem != deviceID {
				out = append(out, mem)
			}
		}
		m.channels[i].Members = out
	}
	m.mu.Unlock()
	m.emit(model.AppEvent{Type: model.EventDevicesUpdated})
	m.emit(model.AppEvent{Type: model.EventChannelsUpdated})
	return nil
}

func (m *mockAppAPI) Subscribe() (<-chan model.AppEvent, func()) {
	m.mu.Lock()
	id := m.nextSubID
	m.nextSubID++
	ch := make(chan model.AppEvent, 32)
	m.subs[id] = ch
	m.mu.Unlock()
	return ch, func() {
		m.mu.Lock()
		if c, ok := m.subs[id]; ok {
			delete(m.subs, id)
			close(c)
		}
		m.mu.Unlock()
	}
}

func newTestApp(t *testing.T) (*mockAppAPI, *State, *App, *mygoui.Tester) {
	t.Helper()
	mock := newMockAppAPI()
	state := NewState(mock)
	state.Start(context.Background())
	t.Cleanup(state.Stop)

	app := NewApp(state)
	app.runAsync = func(fn func()) { fn() }
	app.writeClipboardText = func(string, bool) error { return nil }
	app.readClipboardText = func() string { return "" }
	app.openLocalPath = func(string) error { return nil }
	app.showInFolder = func(string) error { return nil }
	app.openFileDialog = func() ([]string, error) { return nil, nil }
	app.chooseDirDialog = func(string) (string, error) { return "", nil }
	app.openExternalURL = func(string) error { return nil }

	tt := mygoui.NewTester(app.View, 540, 740)
	return mock, state, app, tt
}

func TestAllIconsSupported(t *testing.T) {
	if len(zenIcons) < 27 {
		t.Fatalf("expected at least 27 embedded SVG icons, got %d", len(zenIcons))
	}
	for _, required := range []string{"qrCode", "refreshCw", "link", "check", "folderOpen", "info", "globe", "github", "alertTriangle"} {
		if zenIcons[required] == nil {
			t.Fatalf("missing required icon %q in zenIcons", required)
		}
	}
	for name, svg := range zenIcons {
		if svg == nil {
			t.Fatalf("icon %q is nil", name)
		}
		if unsupported := svg.Unsupported(); len(unsupported) > 0 {
			t.Fatalf("icon %q contains unsupported SVG features: %v", name, unsupported)
		}
		w, h := svg.Size()
		if w <= 0 || h <= 0 {
			t.Fatalf("icon %q has invalid size: %.1fx%.1f", name, w, h)
		}
	}
}

func TestInitialRenderWithTextAndFileMessages(t *testing.T) {
	_, _, _, tt := newTestApp(t)

	for _, want := range []string{
		"TailChat",
		"1 台设备在线 · P2P 直连",
		"配对",
		"Hello from iPhone over Tailcat!",
		"design-spec.pdf",
		"PDF",
		"4.0 MB · 1 台设备有源",
		"立即下载",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected UI to render %q; rendered texts: %v", want, tt.Texts())
		}
	}
}

func TestSearchDrawerFiltersMessagesLive(t *testing.T) {
	mock, _, _, tt := newTestApp(t)

	if err := tt.Click("搜索消息"); err != nil {
		t.Fatalf("click 搜索消息 toggle: %v", err)
	}
	tt.Frame()

	// Search drawer focuses the search input automatically on open.
	tt.Type("design-spec")
	tt.Frame()

	if !tt.HasText("design-spec.pdf") {
		t.Fatalf("expected design-spec.pdf to match search; texts: %v", tt.Texts())
	}
	if tt.HasText("Hello from iPhone over Tailcat!") {
		t.Fatalf("expected non-matching text message to be filtered out; texts: %v", tt.Texts())
	}
	mock.mu.Lock()
	lastSearch := mock.lastSearch
	mock.mu.Unlock()
	if lastSearch != "design-spec" {
		t.Fatalf("expected SearchMessages called with 'design-spec', got %q", lastSearch)
	}
}

func TestSendTextMessageUpdatesTimeline(t *testing.T) {
	mock, _, _, tt := newTestApp(t)

	if err := tt.Click("输入消息"); err != nil {
		t.Fatalf("failed to focus message input: %v", err)
	}
	tt.Type("Syncing notes to iPhone")
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("failed to click 发送: %v", err)
	}
	tt.Frame()

	if !tt.HasText("Syncing notes to iPhone") {
		t.Fatalf("expected newly sent text in timeline; texts: %v", tt.Texts())
	}

	msgs, _ := mock.ListMessages(50, "")
	if len(msgs) != 3 || msgs[2].TextBody != "Syncing notes to iPhone" {
		t.Fatalf("unexpected mock messages: %+v", msgs)
	}
}

func TestLightweightDevicesPopoverAndSettingsDERPSwitch(t *testing.T) {
	mock, _, app, tt := newTestApp(t)

	// 1. Lightweight Devices-only popover: inspect peer, verify no pairing code/join form, revoke peer, jump to pairing modal.
	if err := tt.Click("已配对设备"); err != nil {
		t.Fatalf("click 已配对设备: %v", err)
	}
	tt.Frame()
	if !tt.HasText("已配对设备") || !tt.HasText("iPhone 16") || !tt.HasText("配对新设备") {
		t.Fatalf("expected lightweight Devices popover with iPhone 16 and 配对新设备; texts: %v", tt.Texts())
	}
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "tailchat-pair://") {
			t.Fatalf("devices popover must never render raw pairing code, found %q", txt)
		}
	}
	if tt.HasText("立即加入") || tt.HasText("一键复制配对码") {
		t.Fatalf("devices popover should not embed pairing flow controls; texts: %v", tt.Texts())
	}

	if err := tt.Click("移除"); err != nil {
		t.Fatalf("click 移除: %v", err)
	}
	tt.Frame()
	mock.mu.Lock()
	revoked := append([]string(nil), mock.revokedIDs...)
	mock.mu.Unlock()
	if len(revoked) != 1 || revoked[0] != "dev-peer-002" {
		t.Fatalf("expected dev-peer-002 revoked, got %v", revoked)
	}

	// Footer CTA jumps cleanly from Devices popover to Dedicated Pairing modal.
	if err := tt.Click("配对新设备"); err != nil {
		t.Fatalf("click 配对新设备: %v", err)
	}
	tt.Frame()
	if app.devicesPopoverOpen {
		t.Fatalf("expected devices popover closed after clicking 配对新设备")
	}
	if !app.pairOpen || app.pairTab != 0 || app.pairQRBitmap == nil {
		t.Fatalf("expected dedicated pairing modal open on QR tab with bitmap; open=%v tab=%d bmp=%v", app.pairOpen, app.pairTab, app.pairQRBitmap)
	}

	// Close pairing modal before opening settings.
	if err := tt.Click("关闭"); err != nil {
		t.Fatalf("close pairing modal: %v", err)
	}
	tt.Frame()

	// 2. Settings & DERP modal: switch to Network tab, then 自建 derper & hot-switch.
	if err := tt.Click("设置与 DERP"); err != nil {
		t.Fatalf("click 设置与 DERP: %v", err)
	}
	tt.Frame()
	if err := tt.Click("网络"); err != nil {
		t.Fatalf("switch to 网络 tab: %v", err)
	}
	tt.Frame()
	if !tt.HasText("DERP 中继服务器") {
		t.Fatalf("expected Network tab in Settings modal; texts: %v", tt.Texts())
	}
	if err := tt.Click("自建 derper"); err != nil {
		t.Fatalf("select 自建 derper: %v", err)
	}
	tt.Frame()
	if err := tt.Click("自建 DERP 域名"); err != nil {
		t.Fatalf("focus 自建 DERP 域名: %v", err)
	}
	tt.Type("derp.myhome.net")
	if err := tt.Click("应用并热切 DERP"); err != nil {
		t.Fatalf("click 应用并热切 DERP: %v", err)
	}
	tt.Frame()

	mock.mu.Lock()
	derps := append([]model.DERPConfig(nil), mock.updatedDERPs...)
	mock.mu.Unlock()
	if len(derps) != 1 {
		t.Fatalf("expected 1 UpdateDERP call, got %d", len(derps))
	}
	if derps[0].Mode != model.DERPModeCustomRegion || derps[0].CustomHost != "derp.myhome.net" {
		t.Fatalf("unexpected DERP config: %+v", derps[0])
	}
	if !tt.HasText("已切换 DERP 服务器") {
		t.Fatalf("expected toast pill '已切换 DERP 服务器'; texts: %v", tt.Texts())
	}
}

func TestDedicatedQRPairingFlow(t *testing.T) {
	mock, _, app, tt := newTestApp(t)

	var copiedText string
	var clipboardRead string
	app.writeClipboardText = func(text string, _ bool) error {
		copiedText = text
		return nil
	}
	app.readClipboardText = func() string {
		return clipboardRead
	}

	// 1. Click top-right Pair CTA button.
	if err := tt.Click("配对"); err != nil {
		t.Fatalf("click top-right 配对: %v", err)
	}
	tt.Frame()

	if !app.pairOpen || app.pairTab != 0 {
		t.Fatalf("expected pairing modal open on tab 0, got open=%v tab=%d", app.pairOpen, app.pairTab)
	}
	for _, want := range []string{"配对设备", "扫码配对", "输入配对码加入", "一键复制配对码", "一次配对，全群自动互通"} {
		if !tt.HasText(want) {
			t.Fatalf("expected pairing modal to render %q; texts: %v", want, tt.Texts())
		}
	}
	if !strings.HasPrefix(app.pairCode, "tailchat-pair://") {
		t.Fatalf("expected auto-generated tailchat-pair:// code, got %q", app.pairCode)
	}
	if app.pairQRBitmap == nil {
		t.Fatalf("expected non-nil cached QR bitmap")
	}

	// Raw plaintext pairing code MUST NEVER appear in rendered UI texts.
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "tailchat-pair://") {
			t.Fatalf("raw pairing code must never be displayed in QR tab; found %q", txt)
		}
	}

	// Subsequent frames reuse the cached QR bitmap without regenerating it.
	firstBmp := app.pairQRBitmap
	firstCode := app.pairCode
	tt.Frame()
	if app.pairQRBitmap != firstBmp {
		t.Fatalf("expected cached QR bitmap pointer to remain stable across frames")
	}

	// 2. Click "一键复制配对码" -> copies exact code & shows copied state.
	if err := tt.Click("一键复制配对码"); err != nil {
		t.Fatalf("click 一键复制配对码: %v", err)
	}
	tt.Frame()
	if copiedText != firstCode {
		t.Fatalf("expected clipboard to receive %q, got %q", firstCode, copiedText)
	}
	if !tt.HasText("已复制配对码") {
		t.Fatalf("expected green copied state '已复制配对码'; texts: %v", tt.Texts())
	}

	// 3. Click "刷新二维码" -> cancels old code, generates fresh code & bitmap.
	if err := tt.Click("刷新二维码"); err != nil {
		t.Fatalf("click 刷新二维码: %v", err)
	}
	tt.Frame()
	if app.pairCode == "" || app.pairCode == firstCode {
		t.Fatalf("expected refreshed pairing code to differ from %q, got %q", firstCode, app.pairCode)
	}
	if app.pairQRBitmap == nil || app.pairQRBitmap == firstBmp {
		t.Fatalf("expected refreshed QR bitmap to be rebuilt")
	}
	mock.mu.Lock()
	cancels := mock.cancelPairCnt
	mock.mu.Unlock()
	if cancels < 1 {
		t.Fatalf("expected CancelPairing called on refresh, got %d", cancels)
	}
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "tailchat-pair://") {
			t.Fatalf("raw pairing code must never be displayed after refresh; found %q", txt)
		}
	}

	// 4. Expired QR state & regenerate CTA.
	app.pairToken.ExpiresAt = time.Now().Add(-time.Second).UnixMilli()
	tt.Frame()
	if !tt.HasText("配对二维码已过期") || !tt.HasText("已过期") || !tt.HasText("重新生成") {
		t.Fatalf("expected expired QR state UI; texts: %v", tt.Texts())
	}
	expiredCode := app.pairCode
	if err := tt.Click("重新生成"); err != nil {
		t.Fatalf("click 重新生成: %v", err)
	}
	tt.Frame()
	if app.pairCode == expiredCode || app.pairQRBitmap == nil {
		t.Fatalf("expected 重新生成 to create a new valid pairing code and QR bitmap")
	}

	// 5. Switch to "输入配对码加入" tab, paste from clipboard, and join.
	if err := tt.Click("输入配对码加入"); err != nil {
		t.Fatalf("click 输入配对码加入 tab: %v", err)
	}
	tt.Frame()
	if app.pairTab != 1 || !tt.HasText("通过配对码连接") || !tt.HasText("从剪贴板粘贴") {
		t.Fatalf("expected Join tab rendered; tab=%d texts=%v", app.pairTab, tt.Texts())
	}

	clipboardRead = "  tailchat-pair://mock-peer-invite-token  "
	if err := tt.Click("从剪贴板粘贴"); err != nil {
		t.Fatalf("click 从剪贴板粘贴: %v", err)
	}
	tt.Frame()
	if app.joinCodeInput != "tailchat-pair://mock-peer-invite-token" {
		t.Fatalf("expected trimmed clipboard code in joinCodeInput, got %q", app.joinCodeInput)
	}

	if err := tt.Click("立即加入"); err != nil {
		t.Fatalf("click 立即加入: %v", err)
	}
	tt.Frame()
	if app.pairOpen {
		t.Fatalf("expected pairing modal closed after joining")
	}
	mock.mu.Lock()
	joined := append([]string(nil), mock.joinedCodes...)
	mock.mu.Unlock()
	if len(joined) != 1 || joined[0] != "tailchat-pair://mock-peer-invite-token" {
		t.Fatalf("expected JoinWithPairingCode called with pasted code, got %v", joined)
	}
}

func TestDownloadFlowAndDropFiles(t *testing.T) {
	mock, _, _, tt := newTestApp(t)

	// Trigger download for remote file.
	if err := tt.Click("立即下载"); err != nil {
		t.Fatalf("click 立即下载: %v", err)
	}
	tt.Frame()
	if !tt.HasText("暂停") {
		t.Fatalf("expected 暂停 button while downloading; texts: %v", tt.Texts())
	}
	if err := tt.Click("暂停"); err != nil {
		t.Fatalf("click 暂停: %v", err)
	}
	tt.Frame()
	if !tt.HasText("继续") {
		t.Fatalf("expected 继续 button when paused; texts: %v", tt.Texts())
	}

	// Drop a file onto the compact 540x740 chat window.
	if !tt.DropFiles(270, 360, "/tmp/photo.png") {
		t.Fatalf("expected chat window to accept dropped file")
	}
	tt.Frame()
	mock.mu.Lock()
	sent := append([]string(nil), mock.sentFiles...)
	mock.mu.Unlock()
	if len(sent) != 1 || sent[0] != "/tmp/photo.png" {
		t.Fatalf("expected /tmp/photo.png sent via SendFile, got %v", sent)
	}
}

func assertValid2xRender(t *testing.T, img *image.RGBA, outDir, filename string) {
	t.Helper()
	if img == nil {
		t.Fatalf("%s: mygoui.Render returned nil image", filename)
	}
	b := img.Bounds()
	if b.Dx() != 1080 || b.Dy() != 1480 {
		t.Fatalf("%s: expected 1080x1480 rendered image at 2x scale, got %dx%d", filename, b.Dx(), b.Dy())
	}
	first := img.RGBAAt(0, 0)
	diffPixels := 0
	for y := 0; y < b.Dy(); y += 4 {
		for x := 0; x < b.Dx(); x += 4 {
			if img.RGBAAt(x, y) != first {
				diffPixels++
			}
		}
	}
	if diffPixels < 100 {
		t.Fatalf("%s: rendered image appears blank (only %d sampled pixels differ)", filename, diffPixels)
	}
	if outDir != "" {
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", outDir, err)
		}
		path := filepath.Join(outDir, filename)
		f, err := os.Create(path)
		if err != nil {
			t.Fatalf("create %s: %v", path, err)
		}
		if err := png.Encode(f, img); err != nil {
			_ = f.Close()
			t.Fatalf("encode %s: %v", path, err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("close %s: %v", path, err)
		}
	}
}

func TestRenderZenSnapshot2x(t *testing.T) {
	outDir := os.Getenv("TAILCHAT_SNAPSHOT_DIR")

	// 1. Main window with top-right "配对" button.
	_, _, appMain, _ := newTestApp(t)
	assertValid2xRender(t, mygoui.Render(appMain.View, 540, 740, 2), outDir, "01_main_pair_entry.png")

	// 2. Dedicated "配对设备" modal showing real pure-Go QR code (Tab 0).
	_, _, appQR, _ := newTestApp(t)
	appQR.openPairingFlow(0)
	assertValid2xRender(t, mygoui.Render(appQR.View, 540, 740, 2), outDir, "02_pairing_modal_qr.png")

	// 3. Dedicated "配对设备" modal on "输入配对码加入" (Tab 1).
	_, _, appJoin, _ := newTestApp(t)
	appJoin.openPairingFlow(1)
	assertValid2xRender(t, mygoui.Render(appJoin.View, 540, 740, 2), outDir, "03_pairing_modal_join.png")

	// 4. Lightweight "已配对设备" popover.
	_, _, appDev, _ := newTestApp(t)
	appDev.devicesPopoverOpen = true
	assertValid2xRender(t, mygoui.Render(appDev.View, 540, 740, 2), outDir, "04_devices_popover.png")

	// 9. Redesigned Settings modal: General tab (Tab 0).
	_, stGen, appSetGen, _ := newTestApp(t)
	appSetGen.settingsDraft = NewSettingsDraft(stGen.Config())
	appSetGen.settingsTab = 0
	appSetGen.settingsOpen = true
	assertValid2xRender(t, mygoui.Render(appSetGen.View, 540, 740, 2), outDir, "09_settings_general_tab.png")

	// 9b. Redesigned Settings modal: Transfer tab (Tab 1).
	_, stTrans, appSetTrans, _ := newTestApp(t)
	appSetTrans.settingsDraft = NewSettingsDraft(stTrans.Config())
	appSetTrans.settingsDraft.DownloadDir = "/Users/demo/Downloads/TailChat"
	appSetTrans.settingsTab = 1
	appSetTrans.settingsOpen = true
	assertValid2xRender(t, mygoui.Render(appSetTrans.View, 540, 740, 2), outDir, "09b_settings_transfer_tab.png")

	// 9c. Redesigned Settings modal: Network tab (Tab 2).
	_, stNet, appSetNet, _ := newTestApp(t)
	appSetNet.settingsDraft = NewSettingsDraft(stNet.Config())
	appSetNet.settingsTab = 2
	appSetNet.settingsOpen = true
	assertValid2xRender(t, mygoui.Render(appSetNet.View, 540, 740, 2), outDir, "09c_settings_network_tab.png")

	// 9d. Redesigned Settings modal: AI tab (Tab 3).
	_, stAI, appSetAI, _ := newTestApp(t)
	appSetAI.settingsDraft = NewSettingsDraft(stAI.Config())
	appSetAI.settingsTab = 3
	appSetAI.settingsOpen = true
	assertValid2xRender(t, mygoui.Render(appSetAI.View, 540, 740, 2), outDir, "09d_settings_ai_tab.png")

	// 10. Redesigned Settings modal: About tab (Tab 4 on desktop).
	_, stAbout, appSetAbout, _ := newTestApp(t)
	appSetAbout.settingsDraft = NewSettingsDraft(stAbout.Config())
	appSetAbout.settingsTab = 4
	appSetAbout.settingsOpen = true
	assertValid2xRender(t, mygoui.Render(appSetAbout.View, 540, 740, 2), outDir, "10_settings_about_tab.png")

	// 11. Clear All Chat History confirmation modal.
	_, stClr, appClr, _ := newTestApp(t)
	appClr.settingsDraft = NewSettingsDraft(stClr.Config())
	appClr.settingsTab = 0
	appClr.settingsOpen = true
	appClr.clearConfirmOpen = true
	assertValid2xRender(t, mygoui.Render(appClr.View, 540, 740, 2), outDir, "11_clear_confirm_modal.png")
}

func TestLocaleResolutionAndFallback(t *testing.T) {
	cases := []struct {
		raw  string
		want Locale
	}{
		{"zh", LocaleZH},
		{"zh_CN.UTF-8", LocaleZH},
		{"zh-Hans-CN", LocaleZH},
		{"zh-TW", LocaleZH},
		{"en_US.UTF-8", LocaleEN},
		{"en-GB", LocaleEN},
		{"ja_JP.UTF-8", LocaleEN},
		{"fr_FR.UTF-8", LocaleEN},
		{"de_DE", LocaleEN},
		{"C", LocaleEN},
		{"POSIX", LocaleEN},
		{"", LocaleEN},
	}
	for _, tc := range cases {
		if got := parseSystemLocale(tc.raw); got != tc.want {
			t.Errorf("parseSystemLocale(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	origDetector := systemLocaleDetector
	t.Cleanup(func() { systemLocaleDetector = origDetector })

	// System locale = Japanese -> Auto must fall back to English.
	systemLocaleDetector = func() Locale { return parseSystemLocale("ja_JP.UTF-8") }
	if got := ResolveLocale(model.LanguageAuto); got != LocaleEN {
		t.Fatalf("Auto with ja_JP must fall back to English, got %q", got)
	}
	if got := ResolveLocale(""); got != LocaleEN {
		t.Fatalf("empty preference must fall back to English, got %q", got)
	}
	if got := ResolveLocale(model.LanguageChinese); got != LocaleZH {
		t.Fatalf("explicit zh must override system locale, got %q", got)
	}

	// System locale = Chinese -> Auto resolves to Chinese, explicit en overrides to English.
	systemLocaleDetector = func() Locale { return parseSystemLocale("zh_CN.UTF-8") }
	if got := ResolveLocale(model.LanguageAuto); got != LocaleZH {
		t.Fatalf("Auto with zh_CN must resolve to Chinese, got %q", got)
	}
	if got := ResolveLocale(model.LanguageEnglish); got != LocaleEN {
		t.Fatalf("explicit en must override Chinese system locale, got %q", got)
	}
}

func TestDetectSystemLocalePlatformAndWindowsHelpers(t *testing.T) {
	// 1. Windows UTF-16 double-NUL multi-string parsing (GetUserPreferredUILanguages output).
	utf16Cases := []struct {
		name string
		raw  string
		want string
	}{
		{"zh-CN primary", "zh-CN\x00en-US\x00\x00", "zh-CN"},
		{"zh-Hans-CN", "zh-Hans-CN\x00\x00", "zh-Hans-CN"},
		{"en-US primary", "en-US\x00zh-CN\x00\x00", "en-US"},
		{"empty multi-string", "\x00\x00", ""},
	}
	for _, tc := range utf16Cases {
		buf := utf16.Encode([]rune(tc.raw))
		if got := extractFirstUTF16MultiString(buf); got != tc.want {
			t.Errorf("%s: extractFirstUTF16MultiString = %q, want %q", tc.name, got, tc.want)
		}
	}

	// 2. Win32 LANGID primary language decoding (GetUserDefaultUILanguage fallback).
	langIDCases := []struct {
		id   uint16
		want string
	}{
		{0x0804, "zh"}, // zh-CN
		{0x0404, "zh"}, // zh-TW
		{0x0C04, "zh"}, // zh-HK
		{0x1004, "zh"}, // zh-SG
		{0x7C04, "zh"}, // zh-Hant
		{0x0409, "en"}, // en-US
		{0x0411, "en"}, // ja-JP -> unsupported -> en
		{0x0000, ""},
	}
	for _, tc := range langIDCases {
		if got := langIDToLocaleTag(tc.id); got != tc.want {
			t.Errorf("langIDToLocaleTag(0x%04X) = %q, want %q", tc.id, got, tc.want)
		}
	}

	// 3. detectSystemLocale falls back to platformLocaleDetector when POSIX env vars are empty or neutral (e.g. Windows / C.UTF-8).
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG", "LANGUAGE"} {
		t.Setenv(key, "")
	}
	origPlatform := platformLocaleDetector
	t.Cleanup(func() { platformLocaleDetector = origPlatform })

	platformLocaleDetector = func() string { return "zh-CN" }
	if got := detectSystemLocale(); got != LocaleZH {
		t.Fatalf("empty env + platform zh-CN = %q, want %q", got, LocaleZH)
	}

	// Neutral POSIX values like C.UTF-8 must not short-circuit platform detection.
	t.Setenv("LANG", "C.UTF-8")
	if got := detectSystemLocale(); got != LocaleZH {
		t.Fatalf("LANG=C.UTF-8 + platform zh-CN = %q, want %q", got, LocaleZH)
	}

	platformLocaleDetector = func() string { return "zh-Hant-TW" }
	if got := detectSystemLocale(); got != LocaleZH {
		t.Fatalf("LANG=C.UTF-8 + platform zh-Hant-TW = %q, want %q", got, LocaleZH)
	}

	platformLocaleDetector = func() string { return "en-US" }
	if got := detectSystemLocale(); got != LocaleEN {
		t.Fatalf("LANG=C.UTF-8 + platform en-US = %q, want %q", got, LocaleEN)
	}
}

func TestLanguageSwitchingInSettingsUI(t *testing.T) {
	origDetector := systemLocaleDetector
	t.Cleanup(func() { systemLocaleDetector = origDetector })
	systemLocaleDetector = func() Locale { return LocaleEN }

	mock, _, _, tt := newTestApp(t)

	// Starts in Chinese per mockAppAPI.
	if !tt.HasText("配对") || !tt.HasText("立即下载") {
		t.Fatalf("expected initial Chinese UI; texts: %v", tt.Texts())
	}

	// Open Settings and switch Language to English.
	if err := tt.Click("设置与 DERP"); err != nil {
		t.Fatalf("open settings: %v", err)
	}
	tt.Frame()
	if !tt.HasText("语言") || !tt.HasText("自动") || !tt.HasText("English") || !tt.HasText("中文") {
		t.Fatalf("expected Language segmented options in settings; texts: %v", tt.Texts())
	}

	if err := tt.Click("English"); err != nil {
		t.Fatalf("select English: %v", err)
	}
	tt.Frame()
	// Live preview inside Settings modal switches immediately to English.
	if !tt.HasText("Settings") || !tt.HasText("General") || !tt.HasText("About") || !tt.HasText("Save") {
		t.Fatalf("expected live English preview in Settings modal; texts: %v", tt.Texts())
	}

	if err := tt.Click("Save"); err != nil {
		t.Fatalf("click Save: %v", err)
	}
	tt.Frame()

	if got := mock.Config().Language; got != model.LanguageEnglish {
		t.Fatalf("expected persisted config language %q, got %q", model.LanguageEnglish, got)
	}
	for _, want := range []string{"1 online · P2P Direct", "Pair", "Download", "Settings saved"} {
		if !tt.HasText(want) {
			t.Fatalf("expected main UI in English to contain %q; texts: %v", want, tt.Texts())
		}
	}

	// Open Pairing modal and verify English labels.
	if err := tt.Click("Pair"); err != nil {
		t.Fatalf("click Pair: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"Pair Device", "Scan QR", "Enter Code", "Copy Pairing Code"} {
		if !tt.HasText(want) {
			t.Fatalf("expected English pairing modal to contain %q; texts: %v", want, tt.Texts())
		}
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatalf("close English pairing modal: %v", err)
	}
	tt.Frame()

	// Switch to Auto while system locale is non-Chinese -> must stay English fallback.
	if err := tt.Click("Settings & DERP"); err != nil {
		t.Fatalf("reopen settings: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Auto"); err != nil {
		t.Fatalf("select Auto: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Save"); err != nil {
		t.Fatalf("save Auto: %v", err)
	}
	tt.Frame()
	if got := mock.Config().Language; got != model.LanguageAuto {
		t.Fatalf("expected persisted config language %q, got %q", model.LanguageAuto, got)
	}
	if !tt.HasText("Pair") || !tt.HasText("Download") {
		t.Fatalf("expected Auto with English fallback to render English UI; texts: %v", tt.Texts())
	}
}

func TestEmbeddedIconsValidPNG(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		w, h int
	}{
		{"dock_icon", dockIconPNG, 512, 512},
		{"tray_icon_template", trayIconTemplatePNG, 32, 32},
		{"tray_icon_color", trayIconColorPNG, 32, 32},
		{"tray_icon_active", trayIconPNG(), 32, 32},
	}
	for _, tc := range cases {
		img, err := png.Decode(bytes.NewReader(tc.data))
		if err != nil {
			t.Fatalf("%s: png.Decode failed: %v", tc.name, err)
		}
		b := img.Bounds()
		if b.Dx() != tc.w || b.Dy() != tc.h {
			t.Fatalf("%s: expected %dx%d, got %dx%d", tc.name, tc.w, tc.h, b.Dx(), b.Dy())
		}
	}
}

func TestFileOpenDirectlyVsShowInFolder(t *testing.T) {
	mock, st, app, tt := newTestApp(t)

	const (
		blobHash     = "blake3-local-doc-001"
		initialPath  = "/tmp/stale-report.pdf"
		resolvedPath = "/tmp/resolved-report.pdf"
	)

	now := time.Now().UnixMilli()
	mock.mu.Lock()
	mock.resolvePaths = map[string]string{blobHash: resolvedPath}
	mock.messages = []model.Message{
		{
			MsgID:          "msg-local-pdf",
			AuthorDeviceID: "dev-self-001",
			AuthorName:     "MacBook Pro",
			AuthorSeq:      1,
			Kind:           model.MessageKindFile,
			BlobHash:       blobHash,
			CreatedAt:      now,
			File: &model.FileBlob{
				BlobHash:  blobHash,
				FileName:  "quarterly-report.pdf",
				FileSize:  512 * 1024,
				MimeType:  "application/pdf",
				LocalPath: initialPath,
				Seeders:   []string{"dev-self-001"},
			},
		},
	}
	mock.mu.Unlock()
	st.RefreshAll()
	tt.Frame()

	var openedPaths []string
	var revealedPaths []string
	app.openLocalPath = func(p string) error {
		openedPaths = append(openedPaths, p)
		return nil
	}
	app.showInFolder = func(p string) error {
		revealedPaths = append(revealedPaths, p)
		return nil
	}

	if !tt.HasText("quarterly-report.pdf") || !tt.HasText("打开所在目录") {
		t.Fatalf("expected local file card with 打开所在目录; texts: %v", tt.Texts())
	}

	// 1. Clicking the file header opens it directly using the resolved local path.
	if err := tt.Click("quarterly-report.pdf"); err != nil {
		t.Fatalf("click file header to open directly: %v", err)
	}
	tt.Frame()

	if len(openedPaths) != 1 || openedPaths[0] != resolvedPath {
		t.Fatalf("expected openLocalPath(%q), got %v", resolvedPath, openedPaths)
	}
	if len(revealedPaths) != 0 {
		t.Fatalf("expected showInFolder not called on direct open, got %v", revealedPaths)
	}
	// Verify State cached message updated its LocalPath to the resolved path.
	snap := st.Snapshot()
	if len(snap.Messages) != 1 || snap.Messages[0].File == nil || snap.Messages[0].File.LocalPath != resolvedPath {
		t.Fatalf("expected State to update cached LocalPath to %q, got %+v", resolvedPath, snap.Messages)
	}

	// 2. Clicking "打开所在目录" invokes showInFolder and NOT openLocalPath.
	if err := tt.Click("打开所在目录"); err != nil {
		t.Fatalf("click 打开所在目录: %v", err)
	}
	tt.Frame()

	if len(revealedPaths) != 1 || revealedPaths[0] != resolvedPath {
		t.Fatalf("expected showInFolder(%q), got %v", resolvedPath, revealedPaths)
	}
	if len(openedPaths) != 1 {
		t.Fatalf("expected openLocalPath NOT called when clicking 打开所在目录, got %v", openedPaths)
	}

	mock.mu.Lock()
	hashes := append([]string(nil), mock.resolvedHashes...)
	mock.mu.Unlock()
	if len(hashes) < 2 || hashes[0] != blobHash || hashes[1] != blobHash {
		t.Fatalf("expected ResolveLocalFile called for %q, got %v", blobHash, hashes)
	}
}

func TestSettingsDownloadDirAndBrowsePicker(t *testing.T) {
	mock, _, app, tt := newTestApp(t)

	chosenCh := make(chan struct{})
	app.chooseDirDialog = func(defaultDir string) (string, error) {
		defer close(chosenCh)
		return "/Users/tester/TailChatFiles", nil
	}

	if err := tt.Click("设置与 DERP"); err != nil {
		t.Fatalf("open settings: %v", err)
	}
	tt.Frame()

	if err := tt.Click("传输"); err != nil {
		t.Fatalf("switch to 传输 tab: %v", err)
	}
	tt.Frame()

	if !tt.HasText("文件存储路径") || !tt.HasText("选择目录") {
		t.Fatalf("expected File Storage Path controls in Settings Transfer tab; texts: %v", tt.Texts())
	}

	if err := tt.Click("选择目录"); err != nil {
		t.Fatalf("click 选择目录: %v", err)
	}

	select {
	case <-chosenCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for chooseDirDialog goroutine")
	}

	// Wait briefly until pendingDownloadDir is published, then render a frame to apply it.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if app.settingsDraft.DownloadDir == "/Users/tester/TailChatFiles" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if app.settingsDraft.DownloadDir != "/Users/tester/TailChatFiles" {
		t.Fatalf("expected settingsDraft.DownloadDir updated from picker, got %q", app.settingsDraft.DownloadDir)
	}

	if err := tt.Click("保存设置"); err != nil {
		t.Fatalf("click 保存设置: %v", err)
	}
	tt.Frame()

	if got := mock.Config().DownloadDir; got != "/Users/tester/TailChatFiles" {
		t.Fatalf("expected persisted DownloadDir %q, got %q", "/Users/tester/TailChatFiles", got)
	}
}

func TestClearAllHistoryConfirmationFlow(t *testing.T) {
	mock, st, app, tt := newTestApp(t)

	if len(st.Snapshot().Messages) == 0 {
		t.Fatalf("expected initial seeded messages")
	}

	if err := tt.Click("设置与 DERP"); err != nil {
		t.Fatalf("open settings: %v", err)
	}
	tt.Frame()

	if !tt.HasText("清空当前频道聊天记录") || !tt.HasText("清空本频道") {
		t.Fatalf("expected Danger Zone clear history controls; texts: %v", tt.Texts())
	}

	// 1. Click "清空本频道" -> opens confirmation modal.
	if err := tt.Click("清空本频道"); err != nil {
		t.Fatalf("click 清空本频道: %v", err)
	}
	tt.Frame()
	if !app.clearConfirmOpen || !tt.HasText("清空「默认频道」的聊天记录？") {
		t.Fatalf("expected clear confirm modal open; open=%v texts=%v", app.clearConfirmOpen, tt.Texts())
	}

	// 2. Click "取消" -> closes confirmation modal, preserves messages.
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("click 取消: %v", err)
	}
	tt.Frame()
	if app.clearConfirmOpen {
		t.Fatalf("expected clear confirm modal closed after cancel")
	}
	if !app.settingsOpen {
		t.Fatalf("expected settings modal to remain open after cancelling clear confirm")
	}
	mock.mu.Lock()
	cnt := mock.clearedAllCount
	mock.mu.Unlock()
	if cnt != 0 || len(st.Snapshot().Messages) == 0 {
		t.Fatalf("expected messages preserved on cancel; clearedAllCount=%d msgs=%d", cnt, len(st.Snapshot().Messages))
	}

	// 3. Click "清空本频道" -> click "确认清空" -> clears channel messages & closes both modals.
	if err := tt.Click("清空本频道"); err != nil {
		t.Fatalf("click 清空本频道 second time: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认清空"); err != nil {
		t.Fatalf("click 确认清空: %v", err)
	}
	tt.Frame()

	mock.mu.Lock()
	cnt = mock.clearedAllCount
	mock.mu.Unlock()
	if cnt != 1 {
		t.Fatalf("expected ClearAllMessages called once, got %d", cnt)
	}
	if app.clearConfirmOpen || app.settingsOpen {
		t.Fatalf("expected both confirm and settings modals closed; confirm=%v settings=%v", app.clearConfirmOpen, app.settingsOpen)
	}
	if len(st.Snapshot().Messages) != 0 {
		t.Fatalf("expected empty timeline after clear all, got %d messages", len(st.Snapshot().Messages))
	}
	if !tt.HasText("已清空所有聊天记录") || !tt.HasText("随时跨设备同步文字与文件") {
		t.Fatalf("expected cleared toast and empty timeline state; texts: %v", tt.Texts())
	}
}

func TestSettingsAboutTabVersionUpdatesAndGitHub(t *testing.T) {
	_, _, app, tt := newTestApp(t)

	var openedURLs []string
	app.openExternalURL = func(url string) error {
		openedURLs = append(openedURLs, url)
		return nil
	}

	if err := tt.Click("设置与 DERP"); err != nil {
		t.Fatalf("open settings: %v", err)
	}
	tt.Frame()

	for _, tabLabel := range []string{"通用", "传输", "网络", "关于"} {
		if !tt.HasText(tabLabel) {
			t.Fatalf("expected %q tab in Settings; texts: %v", tabLabel, tt.Texts())
		}
	}

	// Verify editing draft on General persists across Transfer & Network tab switches.
	app.settingsDraft.DeviceName = "MyDraftDevice"
	if err := tt.Click("传输"); err != nil {
		t.Fatalf("switch to 传输 tab: %v", err)
	}
	tt.Frame()
	if app.settingsTab != 1 || !tt.HasText("文件存储路径") || !tt.HasText("自动下载阈值 (MB)") {
		t.Fatalf("expected Transfer tab (1) controls; tab=%d texts=%v", app.settingsTab, tt.Texts())
	}

	if err := tt.Click("网络"); err != nil {
		t.Fatalf("switch to 网络 tab: %v", err)
	}
	tt.Frame()
	if app.settingsTab != 2 || !tt.HasText("DERP 中继服务器") {
		t.Fatalf("expected Network tab (2) controls; tab=%d texts=%v", app.settingsTab, tt.Texts())
	}
	if app.settingsDraft.DeviceName != "MyDraftDevice" {
		t.Fatalf("expected settingsDraft preserved across tab switches, got %q", app.settingsDraft.DeviceName)
	}

	if err := tt.Click("关于"); err != nil {
		t.Fatalf("switch to 关于 tab: %v", err)
	}
	tt.Frame()

	if app.settingsTab != 4 {
		t.Fatalf("expected settingsTab == 4, got %d", app.settingsTab)
	}
	for _, want := range []string{"TailChat", "v1.0.0", "软件更新", "检查更新", "GitHub", "github.com/jae-jae/tailchat"} {
		if !tt.HasText(want) {
			t.Fatalf("expected About tab to contain %q; texts: %v", want, tt.Texts())
		}
	}

	if err := tt.Click("github.com/jae-jae/tailchat"); err != nil {
		t.Fatalf("click GitHub repo link: %v", err)
	}
	tt.Frame()

	if len(openedURLs) != 1 || openedURLs[0] != "https://github.com/jae-jae/tailchat" {
		t.Fatalf("expected openExternalURL called with GitHub repo URL, got %v", openedURLs)
	}
}

type blockingSendAPI struct {
	*mockAppAPI
	started chan string
	release chan struct{}
}

func (b *blockingSendAPI) SendFile(ctx context.Context, filePath string) (*model.Message, error) {
	return b.SendFileInChannel(ctx, model.DefaultChannelID, filePath)
}

func (b *blockingSendAPI) SendFileInChannel(ctx context.Context, channelID, filePath string) (*model.Message, error) {
	select {
	case b.started <- filePath:
	default:
	}
	<-b.release
	return b.mockAppAPI.SendFileInChannel(ctx, channelID, filePath)
}

func TestDropFilesDoesNotBlockUIThread(t *testing.T) {
	base := newMockAppAPI()
	api := &blockingSendAPI{
		mockAppAPI: base,
		started:    make(chan string, 1),
		release:    make(chan struct{}),
	}
	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)

	// Keep the real production async dispatch (go fn()).
	app := NewApp(state)
	tt := mygoui.NewTester(app.View, 540, 740)
	tt.Frame()

	start := time.Now()
	if !tt.DropFiles(270, 360, "/tmp/large-video.mp4") {
		t.Fatalf("expected chat window to accept dropped video file")
	}
	tt.Frame()
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("DropFiles blocked UI thread for %v (expected immediate return)", elapsed)
	}

	select {
	case got := <-api.started:
		if got != "/tmp/large-video.mp4" {
			t.Fatalf("expected /tmp/large-video.mp4, got %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for background SendFile to start")
	}

	// While SendFile is still blocked, the UI thread must still render freely and show sending feedback.
	tt.Frame()
	if !tt.HasText("正在发送文件：large-video.mp4") {
		t.Fatalf("expected sending-file toast while SendFile is in flight; texts: %v", tt.Texts())
	}

	// Unblock SendFile and wait for the completion toast & message.
	close(api.release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("已发送文件：large-video.mp4") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected sent-file toast after SendFile unblocked; texts: %v", tt.Texts())
}

type blockingActionsAPI struct {
	*mockAppAPI
	dlStarted   chan string
	dlMidProg   chan struct{}
	dlRelease   chan struct{}
	derpStarted chan model.DERPConfig
	derpRelease chan struct{}
	pairStarted chan struct{}
	pairRelease chan struct{}
}

func (b *blockingActionsAPI) DownloadFile(ctx context.Context, blobHash string) error {
	select {
	case b.dlStarted <- blobHash:
	default:
	}
	<-b.dlMidProg
	mid := model.TransferTask{
		BlobHash:   blobHash,
		Direction:  model.TransferDownload,
		State:      model.TransferRunning,
		BytesDone:  2 * 1024 * 1024,
		BytesTotal: 4 * 1024 * 1024,
	}
	b.mu.Lock()
	b.transfers[blobHash] = mid
	b.mu.Unlock()
	b.emit(model.AppEvent{Type: model.EventTransferUpdated, Transfer: &mid})

	<-b.dlRelease
	done := model.TransferTask{
		BlobHash:   blobHash,
		Direction:  model.TransferDownload,
		State:      model.TransferDone,
		BytesDone:  4 * 1024 * 1024,
		BytesTotal: 4 * 1024 * 1024,
	}
	b.mu.Lock()
	b.transfers[blobHash] = done
	for i := range b.messages {
		if b.messages[i].File != nil && b.messages[i].File.BlobHash == blobHash {
			fb := *b.messages[i].File
			fb.LocalPath = "/tmp/design-spec.pdf"
			b.messages[i].File = &fb
		}
	}
	b.mu.Unlock()
	b.emit(model.AppEvent{Type: model.EventTransferUpdated, Transfer: &done})
	return nil
}

func (b *blockingActionsAPI) UpdateDERP(ctx context.Context, derp model.DERPConfig) error {
	select {
	case b.derpStarted <- derp:
	default:
	}
	<-b.derpRelease
	return b.mockAppAPI.UpdateDERP(ctx, derp)
}

func (b *blockingActionsAPI) CreatePairingCode(ctx context.Context, ttlSeconds int) (string, model.PairingToken, error) {
	return b.CreateChannelPairingCode(ctx, model.DefaultChannelID, ttlSeconds)
}

func (b *blockingActionsAPI) CreateChannelPairingCode(ctx context.Context, channelID string, ttlSeconds int) (string, model.PairingToken, error) {
	select {
	case b.pairStarted <- struct{}{}:
	default:
	}
	<-b.pairRelease
	return b.mockAppAPI.CreateChannelPairingCode(ctx, channelID, ttlSeconds)
}

func TestDownloadButtonDoesNotBlockUIThreadAndShowsLiveProgress(t *testing.T) {
	api := &blockingActionsAPI{
		mockAppAPI: newMockAppAPI(),
		dlStarted:  make(chan string, 1),
		dlMidProg:  make(chan struct{}),
		dlRelease:  make(chan struct{}),
	}
	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)

	// Keep real production async dispatch (go fn()).
	app := NewApp(state)
	tt := mygoui.NewTester(app.View, 540, 740)
	tt.Frame()

	start := time.Now()
	if err := tt.Click("立即下载"); err != nil {
		t.Fatalf("click 立即下载: %v", err)
	}
	tt.Frame()
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("Download click blocked UI thread for %v", elapsed)
	}

	// Optimistic TransferRunning state must show Pause/Cancel immediately on frame 0.
	if !tt.HasText("暂停") || !tt.HasText("取消") {
		t.Fatalf("expected immediate running controls (暂停/取消) while download is in flight; texts: %v", tt.Texts())
	}

	select {
	case gotHash := <-api.dlStarted:
		if gotHash != "blake3-abc123" {
			t.Fatalf("expected blake3-abc123, got %q", gotHash)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for background DownloadFile to start")
	}

	// Stream 50% progress while DownloadFile is still blocked.
	close(api.dlMidProg)
	deadline := time.Now().Add(2 * time.Second)
	sawProgress := false
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("2.0 MB / 4.0 MB · 50%") {
			sawProgress = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !sawProgress {
		t.Fatalf("expected live progress text '2.0 MB / 4.0 MB · 50%%' during transfer; texts: %v", tt.Texts())
	}

	// Complete download and verify transition to local file state.
	close(api.dlRelease)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("打开所在目录") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected completed file state with 打开所在目录; texts: %v", tt.Texts())
}

func TestSettingsDERPHotSwitchAndPairingDoNotBlockUIThread(t *testing.T) {
	api := &blockingActionsAPI{
		mockAppAPI:  newMockAppAPI(),
		derpStarted: make(chan model.DERPConfig, 1),
		derpRelease: make(chan struct{}),
		pairStarted: make(chan struct{}, 1),
		pairRelease: make(chan struct{}),
	}
	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)

	// Keep real production async dispatch (go fn()).
	app := NewApp(state)
	tt := mygoui.NewTester(app.View, 540, 740)
	tt.Frame()

	// 1. Opening Pairing modal must NOT block while CreatePairingCode is running.
	start := time.Now()
	if err := tt.Click("配对"); err != nil {
		t.Fatalf("click 配对: %v", err)
	}
	tt.Frame()
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("opening Pairing modal blocked UI thread for %v", elapsed)
	}
	if !tt.HasText("正在生成二维码…") {
		t.Fatalf("expected async loading placeholder while pairing code generates; texts: %v", tt.Texts())
	}
	select {
	case <-api.pairStarted:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for background CreatePairingCode")
	}

	close(api.pairRelease)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if app.pairQRBitmap != nil && !app.pairLoading {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if app.pairQRBitmap == nil || app.pairLoading {
		t.Fatalf("expected pairing QR bitmap ready after release; loading=%v bmp=%v", app.pairLoading, app.pairQRBitmap)
	}
	if err := tt.Click("关闭"); err != nil {
		t.Fatalf("close pairing modal: %v", err)
	}
	tt.Frame()

	// 2. Clicking "应用并热切 DERP" must NOT block while UpdateDERP runs in background.
	if err := tt.Click("设置与 DERP"); err != nil {
		t.Fatalf("open settings: %v", err)
	}
	tt.Frame()
	if err := tt.Click("网络"); err != nil {
		t.Fatalf("switch to 网络 tab: %v", err)
	}
	tt.Frame()

	start = time.Now()
	if err := tt.Click("应用并热切 DERP"); err != nil {
		t.Fatalf("click 应用并热切 DERP: %v", err)
	}
	tt.Frame()
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("DERP hot-switch blocked UI thread for %v", elapsed)
	}
	if !app.settingsSaving {
		t.Fatalf("expected app.settingsSaving == true while UpdateDERP is in flight")
	}
	select {
	case <-api.derpStarted:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for background UpdateDERP")
	}

	close(api.derpRelease)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if !app.settingsOpen && !app.settingsSaving {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected settings modal to close after UpdateDERP completed; open=%v saving=%v", app.settingsOpen, app.settingsSaving)
}

func TestFailedFileCardShowsRetryDownloadButton(t *testing.T) {
	api := newMockAppAPI()
	api.transfers["blake3-abc123"] = model.TransferTask{
		BlobHash:   "blake3-abc123",
		Direction:  model.TransferDownload,
		State:      model.TransferFailed,
		BytesDone:  1024 * 1024,
		BytesTotal: 4 * 1024 * 1024,
		LastError:  "unexpected EOF",
	}
	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)

	app := NewApp(state)
	app.runAsync = func(fn func()) { fn() }
	tt := mygoui.NewTester(app.View, 540, 740)
	tt.Frame()

	if !tt.HasText("重试下载") {
		t.Fatalf("expected failed file card to render 重试下载 CTA; texts: %v", tt.Texts())
	}
}

func TestSettingsDraftDirectFieldsRoundTripAndValidation(t *testing.T) {
	cfg := model.AppConfig{
		DeviceName:           "Studio Mac",
		Language:             model.LanguageChinese,
		DERP:                 model.DefaultDERPConfig(),
		DirectListenPort:     20042,
		DirectListenDisabled: false,
		PeerDirectAddrs: map[string]string{
			"dev-peer-002": "192.168.1.42:19840",
		},
		AutoDownloadMaxBytes: 20 * 1024 * 1024,
	}

	draft := NewSettingsDraft(cfg)
	if !draft.DirectListenEnabled || draft.DirectListenPortStr != "20042" {
		t.Fatalf("unexpected draft direct listen fields: enabled=%v port=%q", draft.DirectListenEnabled, draft.DirectListenPortStr)
	}
	if got := *draft.PeerDirectAddrPtr("dev-peer-002"); got != "192.168.1.42:19840" {
		t.Fatalf("PeerDirectAddrPtr(dev-peer-002) = %q, want 192.168.1.42:19840", got)
	}

	// Update custom IP (bare IPv4 -> should normalize with DefaultDirectPort) and add a blank entry (should be omitted).
	*draft.PeerDirectAddrPtr("dev-peer-002") = "10.0.0.88"
	*draft.PeerDirectAddrPtr("dev-peer-003") = "   "
	draft.DirectListenPortStr = "19999"
	draft.DirectListenEnabled = false

	converted, err := draft.ToConfig()
	if err != nil {
		t.Fatalf("ToConfig valid draft failed: %v", err)
	}
	if converted.DirectListenPort != 19999 || !converted.DirectListenDisabled {
		t.Fatalf("converted direct listen mismatch: port=%d disabled=%v", converted.DirectListenPort, converted.DirectListenDisabled)
	}
	if len(converted.PeerDirectAddrs) != 1 || converted.PeerDirectAddrs["dev-peer-002"] != "10.0.0.88:19840" {
		t.Fatalf("converted PeerDirectAddrs = %v, want {dev-peer-002: 10.0.0.88:19840}", converted.PeerDirectAddrs)
	}

	// Invalid direct listen port.
	badPortDraft := NewSettingsDraft(cfg)
	badPortDraft.DirectListenPortStr = "70000"
	if _, err := badPortDraft.ToConfig(); err == nil {
		t.Fatalf("expected error for invalid DirectListenPortStr=70000")
	}

	// Invalid custom peer IP.
	badAddrDraft := NewSettingsDraft(cfg)
	*badAddrDraft.PeerDirectAddrPtr("dev-peer-002") = "http://192.168.1.42"
	if _, err := badAddrDraft.ToConfig(); err == nil {
		t.Fatalf("expected error for invalid custom peer address")
	}
}

func TestSettingsNetworkTabDirectLANAndPopoverEndpoint(t *testing.T) {
	api := newMockAppAPI()
	api.localDirectAddrs = []string{"192.168.1.10:19840"}
	api.devices[1].DirectAddrs = []string{"192.168.1.42:19840"}
	api.config.PeerDirectAddrs = map[string]string{"dev-peer-002": "10.0.0.5:19840"}

	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)

	app := NewApp(state)
	app.runAsync = func(fn func()) { fn() }
	var copied string
	app.writeClipboardText = func(text string, _ bool) error {
		copied = text
		return nil
	}

	tt := mygoui.NewTester(app.View, 540, 760)
	tt.Frame()

	// 1. Devices popover must show self LAN address + Copy LAN button and remote P2P pill + endpoint.
	app.devicesPopoverOpen = true
	tt.Frame()
	if !tt.HasText("LAN 192.168.1.10:19840") {
		t.Fatalf("expected Devices popover self card to show LAN address; texts: %v", tt.Texts())
	}
	if !tt.HasText("P2P 直连") || !tt.HasText("192.168.1.42:41641 · 3.4 ms") {
		t.Fatalf("expected Devices popover to show P2P pill and direct endpoint; texts: %v", tt.Texts())
	}
	if err := tt.Click("复制 LAN"); err != nil {
		t.Fatalf("click 复制 LAN in popover: %v", err)
	}
	tt.Frame()
	if copied != "192.168.1.10:19840" {
		t.Fatalf("copied LAN addr from popover = %q, want 192.168.1.10:19840", copied)
	}
	copied = ""
	app.devicesPopoverOpen = false
	tt.Frame()

	// 2. Open Settings -> Network tab: shows global direct listener + local LAN copy + moved hint (no per-device IP inputs).
	if err := tt.Click("设置与 DERP"); err != nil {
		t.Fatalf("open settings: %v", err)
	}
	tt.Frame()
	if err := tt.Click("网络"); err != nil {
		t.Fatalf("switch to 网络 tab: %v", err)
	}
	tt.Frame()

	if !tt.HasText("局域网 / 自定义直连") {
		t.Fatalf("expected DirectConnTitle in Network tab; texts: %v", tt.Texts())
	}
	if !tt.HasText("192.168.1.10:19840") {
		t.Fatalf("expected local LAN direct address in Network tab; texts: %v", tt.Texts())
	}
	if !tt.HasText("逐设备的自定义直连 IP 请在顶部「已配对设备」列表中直接点击配置。") {
		t.Fatalf("expected SettingsPeerIPMovedHint in Network tab; texts: %v", tt.Texts())
	}

	// Clicking Copy copies primary local LAN address to clipboard.
	if err := tt.Click("复制"); err != nil {
		t.Fatalf("click 复制 local LAN addr: %v", err)
	}
	tt.Frame()
	if copied != "192.168.1.10:19840" {
		t.Fatalf("copied LAN addr = %q, want 192.168.1.10:19840", copied)
	}

	// Saving Settings must preserve existing PeerDirectAddrs configured from Devices popover.
	if err := tt.Click("保存设置"); err != nil {
		t.Fatalf("click 保存设置: %v", err)
	}
	tt.Frame()

	saved := api.Config()
	if saved.PeerDirectAddrs["dev-peer-002"] != "10.0.0.5:19840" {
		t.Fatalf("saved PeerDirectAddrs[dev-peer-002] = %q, want preserved 10.0.0.5:19840", saved.PeerDirectAddrs["dev-peer-002"])
	}
}

func TestDevicesPopoverFourLevelPathsHeaderAndCards(t *testing.T) {
	cases := []struct {
		name           string
		lang           string
		kind           model.ConnPathKind
		endpoint       string
		derpRegion     string
		wantHeaderPart string
		wantCardPill   string
	}{
		{
			name:           "zh custom direct",
			lang:           model.LanguageChinese,
			kind:           model.ConnPathCustomDirect,
			endpoint:       "192.168.1.50:19840",
			wantHeaderPart: "1 台设备在线 · IP 直连",
			wantCardPill:   "IP 直连",
		},
		{
			name:           "zh lan direct",
			lang:           model.LanguageChinese,
			kind:           model.ConnPathLAN,
			endpoint:       "192.168.1.42:19840",
			wantHeaderPart: "1 台设备在线 · 局域网直连",
			wantCardPill:   "局域网直连",
		},
		{
			name:           "zh p2p direct",
			lang:           model.LanguageChinese,
			kind:           model.ConnPathDirect,
			endpoint:       "203.0.113.8:41641",
			wantHeaderPart: "1 台设备在线 · P2P 直连",
			wantCardPill:   "P2P 直连",
		},
		{
			name:           "zh derp relay",
			lang:           model.LanguageChinese,
			kind:           model.ConnPathDERP,
			derpRegion:     "Tokyo",
			wantHeaderPart: "1 台设备在线 · DERP 中继",
			wantCardPill:   "DERP 中继",
		},
		{
			name:           "en custom direct",
			lang:           model.LanguageEnglish,
			kind:           model.ConnPathCustomDirect,
			endpoint:       "192.168.1.50:19840",
			wantHeaderPart: "1 online · Custom Direct",
			wantCardPill:   "Custom Direct",
		},
		{
			name:           "en lan direct",
			lang:           model.LanguageEnglish,
			kind:           model.ConnPathLAN,
			endpoint:       "192.168.1.42:19840",
			wantHeaderPart: "1 online · LAN Direct",
			wantCardPill:   "LAN Direct",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newMockAppAPI()
			api.config.Language = tc.lang
			api.peers = []model.PeerConnStatus{
				{
					DeviceID:   "dev-peer-002",
					Connected:  true,
					PathKind:   tc.kind,
					Endpoint:   tc.endpoint,
					DERPRegion: tc.derpRegion,
					LatencyMs:  1.8,
				},
			}

			state := NewState(api)
			state.Start(context.Background())
			t.Cleanup(state.Stop)

			app := NewApp(state)
			app.runAsync = func(fn func()) { fn() }

			tt := mygoui.NewTester(app.View, 540, 760)
			app.devicesPopoverOpen = true
			tt.Frame()

			if !tt.HasText(tc.wantHeaderPart) {
				t.Fatalf("expected header %q; texts: %v", tc.wantHeaderPart, tt.Texts())
			}
			if !tt.HasText(tc.wantCardPill) {
				t.Fatalf("expected device card pill %q; texts: %v", tc.wantCardPill, tt.Texts())
			}
		})
	}
}

func TestDevicesPopoverOptionAAccordionDirectIP(t *testing.T) {
	api := newMockAppAPI()
	api.localDirectAddrs = []string{"192.168.1.10:19840"}
	api.devices[1].DirectAddrs = []string{"192.168.1.42:19840"}

	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)

	app := NewApp(state)
	app.runAsync = func(fn func()) { fn() }

	tt := mygoui.NewTester(app.View, 540, 760)
	app.devicesPopoverOpen = true
	tt.Frame()

	// 1. Click network icon button to expand inline accordion for iPhone 16.
	if err := tt.Click("配置自定义直连 IP"); err != nil {
		t.Fatalf("click network icon button: %v", err)
	}
	tt.Frame()

	if app.expandedDeviceID != "dev-peer-002" {
		t.Fatalf("expandedDeviceID = %q, want dev-peer-002", app.expandedDeviceID)
	}
	if !tt.HasText("自定义直连 IP") || !tt.HasText("192.168.1.42:19840") {
		t.Fatalf("expected inline accordion and auto LAN chip; texts: %v", tt.Texts())
	}

	// 2. Click auto-discovered LAN chip to quick-fill the input.
	// Reset Auto must NOT appear yet (no saved custom override), keeping the Save button position stable.
	if err := tt.Click("192.168.1.42:19840"); err != nil {
		t.Fatalf("click auto LAN chip: %v", err)
	}
	tt.Frame()
	if app.deviceDirectInput != "192.168.1.42:19840" {
		t.Fatalf("deviceDirectInput after chip click = %q, want 192.168.1.42:19840", app.deviceDirectInput)
	}
	if tt.HasText("恢复自动") {
		t.Fatalf("expected 恢复自动 to stay hidden before a custom IP is saved; texts: %v", tt.Texts())
	}

	// 3. Invalid IP shows inline error without saving or collapsing.
	app.deviceDirectInput = "http://192.168.1.50"
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("click 保存 with invalid IP: %v", err)
	}
	tt.Frame()
	if !tt.HasText("请输入有效的 IP 或 IP:端口（如 192.168.1.50）") {
		t.Fatalf("expected inline validation error; texts: %v", tt.Texts())
	}
	if app.expandedDeviceID != "dev-peer-002" {
		t.Fatalf("accordion should stay open on invalid IP")
	}

	// 4. Valid bare IP normalizes to default port 19840, saves, and collapses accordion.
	app.deviceDirectInput = "192.168.50.8"
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("click 保存 with valid IP: %v", err)
	}
	tt.Frame()

	saved := api.Config()
	if saved.PeerDirectAddrs["dev-peer-002"] != "192.168.50.8:19840" {
		t.Fatalf("saved PeerDirectAddrs[dev-peer-002] = %q, want 192.168.50.8:19840", saved.PeerDirectAddrs["dev-peer-002"])
	}
	if app.expandedDeviceID != "" {
		t.Fatalf("accordion should collapse after successful save, got %q", app.expandedDeviceID)
	}

	// 5. Re-expand accordion -> pre-fills saved custom IP and Reset Auto clears it.
	if err := tt.Click("配置自定义直连 IP"); err != nil {
		t.Fatalf("re-expand accordion: %v", err)
	}
	tt.Frame()
	if app.deviceDirectInput != "192.168.50.8:19840" {
		t.Fatalf("re-expanded deviceDirectInput = %q, want 192.168.50.8:19840", app.deviceDirectInput)
	}
	if err := tt.Click("恢复自动"); err != nil {
		t.Fatalf("click 恢复自动: %v", err)
	}
	tt.Frame()

	cleared := api.Config()
	if _, exists := cleared.PeerDirectAddrs["dev-peer-002"]; exists {
		t.Fatalf("expected dev-peer-002 custom IP to be cleared, got %v", cleared.PeerDirectAddrs)
	}
	if app.expandedDeviceID != "" {
		t.Fatalf("accordion should collapse after Reset Auto, got %q", app.expandedDeviceID)
	}
}

func TestSearchDrawerAutoFocusAndEscapeDismiss(t *testing.T) {
	api := newMockAppAPI()
	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)

	app := NewApp(state)
	app.runAsync = func(fn func()) { fn() }

	tt := mygoui.NewTester(app.View, 540, 740)
	tt.Frame()

	// Clicking Search opens drawer and auto-focuses input immediately without a second click.
	if err := tt.Click("搜索消息"); err != nil {
		t.Fatalf("click search button: %v", err)
	}
	tt.Frame()
	if !app.searchOpen {
		t.Fatalf("expected searchOpen=true after clicking search button")
	}

	tt.Type("iPhone")
	tt.Frame()
	if app.searchInput != "iPhone" {
		t.Fatalf("searchInput after immediate typing = %q, want %q", app.searchInput, "iPhone")
	}
	if api.lastSearch != "iPhone" {
		t.Fatalf("api.lastSearch = %q, want %q", api.lastSearch, "iPhone")
	}

	// Pressing Escape closes the search drawer and clears the query.
	tt.Key(0, mygoui.KeyEscape)
	tt.Frame()
	if app.searchOpen {
		t.Fatalf("expected searchOpen=false after Escape")
	}
	if app.searchInput != "" {
		t.Fatalf("expected searchInput cleared after Escape, got %q", app.searchInput)
	}
}

func TestDevicesPopoverRightAlignedOnLinuxTitleBarAndToastOverlayDismiss(t *testing.T) {
	api := newMockAppAPI()
	api.config.Language = model.LanguageEnglish
	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)

	app := NewApp(state)
	app.runAsync = func(fn func()) { fn() }

	tt := mygoui.NewTester(app.View, 540, 740)
	// Simulate Linux Wayland title bar with right-side close button inset.
	tt.SetTitleBar(mygoui.TitleBar{Height: 48, Right: 48})
	tt.Frame()

	if err := tt.Click("Paired Devices"); err != nil {
		t.Fatalf("open paired devices popover: %v", err)
	}
	tt.Frame()

	headerRect, ok := tt.Find("Paired Devices")
	if !ok {
		t.Fatalf("expected Paired Devices heading in popover")
	}
	// Popover should be right-aligned under the action bar rather than clamped to x=0.
	if headerRect.X < 80 {
		t.Fatalf("Devices popover stuck near left edge: heading X=%.1f, want >= 80", headerRect.X)
	}

	// Toast rendered in Overlay floats above popover and can be dismissed directly.
	state.SetToast("Saved custom IP", false)
	tt.Frame()
	if !tt.HasText("Saved custom IP") {
		t.Fatalf("expected toast text visible above popover")
	}
	if err := tt.Click("Dismiss"); err != nil {
		t.Fatalf("click toast dismiss button: %v", err)
	}
	tt.Frame()
	if tt.HasText("Saved custom IP") {
		t.Fatalf("expected toast cleared after clicking dismiss")
	}
}

func TestSettingsModalTabBarPositionStableAcrossTabs(t *testing.T) {
	api := newMockAppAPI()
	api.config.Language = model.LanguageEnglish
	api.localDirectAddrs = []string{"192.168.128.3:19840", "192.168.64.4:19840"}
	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)

	app := NewApp(state)
	app.runAsync = func(fn func()) { fn() }

	tt := mygoui.NewTester(app.View, 540, 740)
	tt.Frame()

	if err := tt.Click("Settings & DERP"); err != nil {
		t.Fatalf("open settings: %v", err)
	}
	tt.Frame()

	baseRect, ok := tt.Find("General")
	if !ok {
		t.Fatalf("expected General tab visible")
	}

	for _, tab := range []string{"Transfer", "Network", "About", "General"} {
		if err := tt.Click(tab); err != nil {
			t.Fatalf("click tab %q: %v", tab, err)
		}
		tt.Frame()
		r, ok := tt.Find("General")
		if !ok {
			t.Fatalf("expected General tab visible on tab %q", tab)
		}
		if r.Y != baseRect.Y {
			t.Fatalf("Settings tab bar jumped vertically on tab %q: Y=%.1f, want %.1f", tab, r.Y, baseRect.Y)
		}
	}
}

func TestCustomLinuxWindowControlButtons(t *testing.T) {
	api := newMockAppAPI()
	api.config.Language = model.LanguageEnglish
	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)

	app := NewApp(state)
	app.runAsync = func(fn func()) { fn() }

	var (
		minCount   int
		maxCount   int
		closeCount int
		maximized  bool
	)
	app.winMinimize = func() { minCount++ }
	app.winToggleMaximize = func() {
		maxCount++
		maximized = !maximized
	}
	app.winIsMaximized = func() bool { return maximized }
	app.winClose = func() { closeCount++ }

	tt := mygoui.NewTester(app.View, 540, 740)
	// Empty layout (tiling WM / non-Linux): no custom window buttons rendered.
	tt.Frame()
	if _, ok := tt.Find("Minimize"); ok {
		t.Fatalf("expected no custom Minimize button when layout is empty")
	}

	// GNOME-style right-aligned End buttons.
	app.SetCustomWindowButtons(mygo.WindowButtons{End: []string{"minimize", "maximize", "close"}})
	tt.Frame()

	minRect, ok := tt.Find("Minimize")
	if !ok {
		t.Fatalf("expected Minimize button rendered")
	}
	maxRect, ok := tt.Find("Maximize")
	if !ok {
		t.Fatalf("expected Maximize button rendered")
	}
	closeRect, ok := tt.Find("Close window")
	if !ok {
		t.Fatalf("expected Close window button rendered")
	}
	if !(minRect.X < maxRect.X && maxRect.X < closeRect.X) {
		t.Fatalf("expected End buttons ordered left-to-right (min < max < close), got X=(%.1f, %.1f, %.1f)", minRect.X, maxRect.X, closeRect.X)
	}
	if closeRect.X+closeRect.W > 540 || closeRect.X < 490 {
		t.Fatalf("expected Close button near right edge of 540px window, got rect=%+v", closeRect)
	}

	if err := tt.Click("Minimize"); err != nil {
		t.Fatalf("click Minimize: %v", err)
	}
	if err := tt.Click("Maximize"); err != nil {
		t.Fatalf("click Maximize: %v", err)
	}
	tt.Frame()
	if minCount != 1 || maxCount != 1 || !maximized {
		t.Fatalf("unexpected counts after minimize/maximize: min=%d max=%d maximized=%v", minCount, maxCount, maximized)
	}

	// Maximize button label switches to Restore when maximized.
	if _, ok := tt.Find("Restore"); !ok {
		t.Fatalf("expected Restore button label when maximized")
	}
	if err := tt.Click("Restore"); err != nil {
		t.Fatalf("click Restore: %v", err)
	}
	tt.Frame()
	if maxCount != 2 || maximized {
		t.Fatalf("expected second toggle to unmaximize, got maxCount=%d maximized=%v", maxCount, maximized)
	}

	if err := tt.Click("Close window"); err != nil {
		t.Fatalf("click Close window: %v", err)
	}
	if closeCount != 1 {
		t.Fatalf("expected closeCount=1, got %d", closeCount)
	}

	// Devices popover still stays right-aligned and non-clamped with custom End window buttons.
	if err := tt.Click("Paired Devices"); err != nil {
		t.Fatalf("open Paired Devices popover: %v", err)
	}
	tt.Frame()
	if headingRect, ok := tt.Find("Paired Devices"); !ok || headingRect.X < 80 {
		t.Fatalf("Devices popover misaligned with custom window buttons: ok=%v rect=%+v", ok, headingRect)
	}
	if err := tt.Click("Paired Devices"); err != nil {
		t.Fatalf("close Paired Devices popover: %v", err)
	}
	tt.Frame()

	// Left-aligned Start layout (e.g. Ubuntu/macOS-style user layout).
	app.SetCustomWindowButtons(mygo.WindowButtons{Start: []string{"close", "minimize", "maximize"}})
	tt.Frame()
	startCloseRect, ok := tt.Find("Close window")
	if !ok {
		t.Fatalf("expected Start Close button rendered")
	}
	titleRect, ok := tt.Find("TailChat")
	if !ok {
		t.Fatalf("expected TailChat title rendered")
	}
	if startCloseRect.X >= titleRect.X {
		t.Fatalf("expected Start Close button left of title: close.X=%.1f title.X=%.1f", startCloseRect.X, titleRect.X)
	}
}

func TestThemePaletteResolutionAndTokens(t *testing.T) {
	cases := []struct {
		pref       string
		systemDark bool
		wantDark   bool
	}{
		{model.ThemeAuto, false, false},
		{model.ThemeAuto, true, true},
		{"", false, false},
		{"", true, true},
		{"unknown", true, true},
		{model.ThemeLight, false, false},
		{model.ThemeLight, true, false},
		{model.ThemeDark, false, true},
		{model.ThemeDark, true, true},
	}
	for _, tc := range cases {
		if got := ResolveDarkMode(tc.pref, tc.systemDark); got != tc.wantDark {
			t.Fatalf("ResolveDarkMode(%q, %v) = %v, want %v", tc.pref, tc.systemDark, got, tc.wantDark)
		}
	}

	if got := WindowBgHex(false); got != "#F3F5F9" {
		t.Fatalf("WindowBgHex(false) = %q, want #F3F5F9", got)
	}
	if got := WindowBgHex(true); got != "#0B1120" {
		t.Fatalf("WindowBgHex(true) = %q, want #0B1120", got)
	}

	if nativeThemeSource(model.ThemeAuto) != mygo.ThemeSystem {
		t.Fatalf("nativeThemeSource(auto) != ThemeSystem")
	}
	if nativeThemeSource(model.ThemeLight) != mygo.ThemeLight {
		t.Fatalf("nativeThemeSource(light) != ThemeLight")
	}
	if nativeThemeSource(model.ThemeDark) != mygo.ThemeDark {
		t.Fatalf("nativeThemeSource(dark) != ThemeDark")
	}

	lightTh := zenTheme(false)
	darkTh := zenTheme(true)
	if lightTh.Dark || !darkTh.Dark {
		t.Fatalf("expected lightTh.Dark=false and darkTh.Dark=true, got light=%v dark=%v", lightTh.Dark, darkTh.Dark)
	}
	if lightTh.Background == darkTh.Background || lightTh.Text == darkTh.Text {
		t.Fatalf("expected distinct light and dark theme colors")
	}
	// QR card backdrop must stay white in dark mode so phone cameras scan reliably.
	if zenDarkPalette.QRCardBg != mygoui.Hex("#FFFFFF") {
		t.Fatalf("zenDarkPalette.QRCardBg = %+v, want white #FFFFFF", zenDarkPalette.QRCardBg)
	}

	extL, bgL, fgL := zenFileTileColors("design.pdf", false)
	extD, bgD, fgD := zenFileTileColors("design.pdf", true)
	if extL != "PDF" || extD != "PDF" {
		t.Fatalf("expected PDF extension label, got light=%q dark=%q", extL, extD)
	}
	if bgL == bgD || fgL == fgD {
		t.Fatalf("expected distinct light and dark file tile colors for PDF")
	}
}

func TestSettingsThemeLivePreviewRevertPersistAndSystemAuto(t *testing.T) {
	api := newMockAppAPI()
	api.config.Language = model.LanguageChinese
	api.config.Theme = model.ThemeAuto

	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)

	app := NewApp(state)
	app.runAsync = func(fn func()) { fn() }

	type themeEvent struct {
		pref string
		dark bool
	}
	var events []themeEvent
	app.SetOnAppearanceChanged(func(pref string, dark bool) {
		events = append(events, themeEvent{pref: pref, dark: dark})
	})

	tt := mygoui.NewTester(app.View, 540, 760)
	tt.Frame()

	if len(events) != 1 || events[0] != (themeEvent{pref: model.ThemeAuto, dark: false}) {
		t.Fatalf("initial appearance event = %+v, want [{auto false}]", events)
	}

	// Open Settings -> General: verify Appearance segmented control is rendered.
	if err := tt.Click("设置与 DERP"); err != nil {
		t.Fatalf("open settings: %v", err)
	}
	tt.Frame()
	if !tt.HasText("外观主题") || !tt.HasText("跟随系统") || !tt.HasText("浅色") || !tt.HasText("深色") {
		t.Fatalf("expected Appearance segmented control in General tab; texts: %v", tt.Texts())
	}

	// 1. Live preview: clicking "深色" switches appearance immediately without saving yet.
	if err := tt.Click("深色"); err != nil {
		t.Fatalf("click 深色: %v", err)
	}
	tt.Frame()
	if last := events[len(events)-1]; last != (themeEvent{pref: model.ThemeDark, dark: true}) {
		t.Fatalf("after live preview click 深色, last event = %+v, want {dark true}", last)
	}
	if api.Config().Theme != model.ThemeAuto {
		t.Fatalf("live preview must not persist before Save, got %q", api.Config().Theme)
	}

	// 2. Closing Settings without saving must revert appearance back to persisted ThemeAuto (light).
	if err := tt.Click("关闭设置"); err != nil {
		t.Fatalf("close settings without saving: %v", err)
	}
	tt.Frame()
	if last := events[len(events)-1]; last != (themeEvent{pref: model.ThemeAuto, dark: false}) {
		t.Fatalf("after closing without save, last event = %+v, want {auto false}", last)
	}

	// 3. Re-open Settings, pick "深色" and Save -> persists dark theme.
	if err := tt.Click("设置与 DERP"); err != nil {
		t.Fatalf("re-open settings: %v", err)
	}
	tt.Frame()
	if err := tt.Click("深色"); err != nil {
		t.Fatalf("click 深色 before save: %v", err)
	}
	tt.Frame()
	if err := tt.Click("保存设置"); err != nil {
		t.Fatalf("click 保存设置: %v", err)
	}
	tt.Frame()

	if got := api.Config().Theme; got != model.ThemeDark {
		t.Fatalf("persisted config Theme = %q, want %q", got, model.ThemeDark)
	}
	if last := events[len(events)-1]; last != (themeEvent{pref: model.ThemeDark, dark: true}) {
		t.Fatalf("after saving dark theme, last event = %+v, want {dark true}", last)
	}

	// 4. While explicit Dark is saved, OS systemDark flip to false must NOT override dark mode.
	app.SetSystemDark(false)
	tt.Frame()
	if last := events[len(events)-1]; !last.dark {
		t.Fatalf("explicit dark mode was overridden by systemDark=false: %+v", last)
	}

	// 5. Switch back to System ("跟随系统") and save -> responds live to SetSystemDark(true/false).
	if err := tt.Click("设置与 DERP"); err != nil {
		t.Fatalf("open settings for auto: %v", err)
	}
	tt.Frame()
	if err := tt.Click("跟随系统"); err != nil {
		t.Fatalf("click 跟随系统: %v", err)
	}
	tt.Frame()
	if err := tt.Click("保存设置"); err != nil {
		t.Fatalf("save 跟随系统: %v", err)
	}
	tt.Frame()

	app.SetSystemDark(true)
	tt.Frame()
	if last := events[len(events)-1]; last != (themeEvent{pref: model.ThemeAuto, dark: true}) {
		t.Fatalf("under ThemeAuto, SetSystemDark(true) event = %+v, want {auto true}", last)
	}
	app.SetSystemDark(false)
	tt.Frame()
	if last := events[len(events)-1]; last != (themeEvent{pref: model.ThemeAuto, dark: false}) {
		t.Fatalf("under ThemeAuto, SetSystemDark(false) event = %+v, want {auto false}", last)
	}
}

func TestDarkModeFullViewRenderAndTabStability(t *testing.T) {
	api := newMockAppAPI()
	api.config.Language = model.LanguageEnglish
	api.config.Theme = model.ThemeDark
	api.localDirectAddrs = []string{"192.168.1.10:19840"}
	api.devices[1].DirectAddrs = []string{"192.168.1.42:19840"}

	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)
	state.SetToast("Dark theme active", false)

	app := NewApp(state)
	app.runAsync = func(fn func()) { fn() }

	tt := mygoui.NewTester(app.View, 540, 760)
	tt.Frame()

	// Verify Search drawer renders in dark mode.
	app.searchOpen = true
	app.searchInput = "hello"
	tt.Frame()
	app.searchOpen = false
	app.searchInput = ""

	// Verify Devices popover + Direct IP accordion renders in dark mode.
	app.devicesPopoverOpen = true
	app.expandedDeviceID = "dev-peer-002"
	tt.Frame()
	if !tt.HasText("Paired Devices") || !tt.HasText("Custom Direct IP") {
		t.Fatalf("expected Devices popover and direct IP accordion in dark mode; texts: %v", tt.Texts())
	}
	app.devicesPopoverOpen = false
	app.expandedDeviceID = ""

	// Verify Pairing modal (QR tab & Join tab) renders in dark mode.
	app.openPairingFlow(0)
	tt.Frame()
	if !tt.HasText("Pair Device") {
		t.Fatalf("expected Pairing modal QR tab in dark mode; texts: %v", tt.Texts())
	}
	app.pairTab = 1
	tt.Frame()
	if !tt.HasText("Pair by Code") {
		t.Fatalf("expected Pairing modal Join tab in dark mode; texts: %v", tt.Texts())
	}
	app.pairOpen = false
	tt.Frame()

	// Verify Settings modal renders all 4 tabs in dark mode with stable tab bar Y position.
	if err := tt.Click("Settings & DERP"); err != nil {
		t.Fatalf("open settings in dark mode: %v", err)
	}
	tt.Frame()
	baseRect, ok := tt.Find("General")
	if !ok {
		t.Fatalf("expected General tab in dark mode")
	}
	for _, tab := range []string{"Transfer", "Network", "About", "General"} {
		if err := tt.Click(tab); err != nil {
			t.Fatalf("click tab %q in dark mode: %v", tab, err)
		}
		tt.Frame()
		r, ok := tt.Find("General")
		if !ok || r.Y != baseRect.Y {
			t.Fatalf("tab bar shifted in dark mode on tab %q: ok=%v got=%.1f want=%.1f", tab, ok, r.Y, baseRect.Y)
		}
	}

	// Verify Clear Confirm modal renders over dark Settings modal.
	app.clearConfirmOpen = true
	tt.Frame()
	if !tt.HasText("Clear chat history in #General?") {
		t.Fatalf("expected Clear Confirm modal in dark mode; texts: %v", tt.Texts())
	}
	app.clearConfirmOpen = false
	app.settingsOpen = false
	tt.Frame()
}

func TestSplitTitleBarLayoutAndInteractions(t *testing.T) {
	api := newMockAppAPI()
	api.config.Language = model.LanguageEnglish
	api.config.Theme = model.ThemeDark
	api.peers[0].PathKind = model.ConnPathLAN

	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)

	app := NewApp(state)
	app.runAsync = func(fn func()) { fn() }
	app.SetSplitTitleBar(true)
	app.SetCustomWindowButtons(mygo.WindowButtons{End: []string{"minimize", "maximize", "close"}})

	var minCount, maxCount, closeCount int
	var maximized bool
	app.winMinimize = func() { minCount++ }
	app.winToggleMaximize = func() {
		maxCount++
		maximized = !maximized
	}
	app.winIsMaximized = func() bool { return maximized }
	app.winClose = func() { closeCount++ }

	tt := mygoui.NewTester(app.View, 540, 740)
	tt.Frame()

	// Row 1 (0..32): TailChat title and window controls live strictly in the 32px chrome bar.
	titleRect, ok := tt.Find("TailChat")
	if !ok {
		t.Fatalf("expected TailChat in split titlebar")
	}
	minRect, ok := tt.Find("Minimize")
	if !ok {
		t.Fatalf("expected Minimize in split titlebar")
	}
	closeRect, ok := tt.Find("Close window")
	if !ok {
		t.Fatalf("expected Close window in split titlebar")
	}
	if titleRect.Y+titleRect.H > 32.5 || minRect.Y+minRect.H > 32.5 || closeRect.Y+closeRect.H > 32.5 {
		t.Fatalf("expected Row 1 items inside 0..32px: title=%+v min=%+v close=%+v", titleRect, minRect, closeRect)
	}

	// Row 2 (32..80): Status pill and app action buttons live strictly in the 48px toolbar below Row 1.
	searchRect, ok := tt.Find("Search messages")
	if !ok {
		t.Fatalf("expected Search messages in Row 2 toolbar")
	}
	pairRect, ok := tt.Find("Pair")
	if !ok {
		t.Fatalf("expected Pair button in Row 2 toolbar")
	}
	if searchRect.Y < 32 || searchRect.Y+searchRect.H > 80.5 {
		t.Fatalf("expected Search button in 32..80px Row 2 toolbar, got %+v", searchRect)
	}
	if pairRect.Y < 32 || pairRect.Y+pairRect.H > 80.5 {
		t.Fatalf("expected Pair button in 32..80px Row 2 toolbar, got %+v", pairRect)
	}

	// Clicking the Row 2 connectivity status pill opens and closes the Devices popover.
	snap := state.Snapshot()
	if err := tt.Click(snap.ConnectivityTxt); err != nil {
		t.Fatalf("click status pill %q: %v", snap.ConnectivityTxt, err)
	}
	tt.Frame()
	if !app.devicesPopoverOpen {
		t.Fatalf("expected status pill click to open Devices popover")
	}
	if err := tt.Click(snap.ConnectivityTxt); err != nil {
		t.Fatalf("click status pill again to close: %v", err)
	}
	tt.Frame()
	if app.devicesPopoverOpen {
		t.Fatalf("expected second status pill click to close Devices popover")
	}

	// Window control callbacks still fire properly in Row 1.
	if err := tt.Click("Minimize"); err != nil {
		t.Fatalf("click Minimize: %v", err)
	}
	if err := tt.Click("Maximize"); err != nil {
		t.Fatalf("click Maximize: %v", err)
	}
	if err := tt.Click("Close window"); err != nil {
		t.Fatalf("click Close window: %v", err)
	}
	if minCount != 1 || maxCount != 1 || closeCount != 1 {
		t.Fatalf("unexpected window button counts: min=%d max=%d close=%d", minCount, maxCount, closeCount)
	}

	// Narrow 420px min-width check: status pill and Search button must not collide.
	narrowTT := mygoui.NewTester(app.View, 420, 600)
	narrowTT.Frame()
	statusRect, ok := narrowTT.Find(snap.ConnectivityTxt)
	if !ok {
		t.Fatalf("expected status pill at 420px width")
	}
	narrowSearchRect, ok := narrowTT.Find("Search messages")
	if !ok {
		t.Fatalf("expected Search button at 420px width")
	}
	if statusRect.X+statusRect.W > narrowSearchRect.X+0.5 {
		t.Fatalf("status pill overlapped Search button at 420px: status=%+v search=%+v", statusRect, narrowSearchRect)
	}

	// Left-aligned Linux Start controls stay left of TailChat inside Row 1.
	app.SetCustomWindowButtons(mygo.WindowButtons{Start: []string{"close", "minimize", "maximize"}})
	tt.Frame()
	startClose, ok := tt.Find("Close window")
	if !ok {
		t.Fatalf("expected Start Close button")
	}
	titleAfter, ok := tt.Find("TailChat")
	if !ok {
		t.Fatalf("expected TailChat with Start controls")
	}
	if startClose.X >= titleAfter.X || startClose.Y+startClose.H > 32.5 {
		t.Fatalf("Start Close button mispositioned: close=%+v title=%+v", startClose, titleAfter)
	}

	// Disabling split titlebar restores macOS single-row 60px header.
	app.SetSplitTitleBar(false)
	app.SetCustomWindowButtons(mygo.WindowButtons{})
	tt.Frame()
	singleSearch, ok := tt.Find("Search messages")
	if !ok {
		t.Fatalf("expected Search messages in single-row mode")
	}
	if singleSearch.Y+singleSearch.H > 60.5 {
		t.Fatalf("expected Search button inside 0..60px single-row header, got %+v", singleSearch)
	}
}

func TestRuntimeSystemLocaleDetection(t *testing.T) {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG", "LANGUAGE"} {
		t.Setenv(key, "")
	}
	origPlatform := platformLocaleDetector
	t.Cleanup(func() {
		platformLocaleDetector = origPlatform
		SetRuntimeSystemLocale()
	})
	// Simulate iOS/Android where shell platformLocaleDetector returns empty string.
	platformLocaleDetector = func() string { return "" }

	SetRuntimeSystemLocale("zh-Hans-CN", "en-CN")
	if got := ResolveLocale(model.LanguageAuto); got != LocaleZH {
		t.Fatalf("ResolveLocale(auto) with runtime zh-Hans-CN = %q, want %q", got, LocaleZH)
	}

	// Updating runtime locale dynamically invalidates any cached auto-detected value.
	SetRuntimeSystemLocale("en-US")
	if got := ResolveLocale(model.LanguageAuto); got != LocaleEN {
		t.Fatalf("ResolveLocale(auto) after switching runtime to en-US = %q, want %q", got, LocaleEN)
	}

	// Neutral/empty runtime tags fall back to platformLocaleDetector.
	SetRuntimeSystemLocale("", "C.UTF-8")
	platformLocaleDetector = func() string { return "zh-TW" }
	if got := ResolveLocale(model.LanguageAuto); got != LocaleZH {
		t.Fatalf("ResolveLocale(auto) fallback to platform zh-TW = %q, want %q", got, LocaleZH)
	}
}

func TestMobileViewportResponsiveModals(t *testing.T) {
	api := newMockAppAPI()
	api.config.Language = model.LanguageChinese
	api.config.Theme = model.ThemeDark
	api.devices[1].DirectAddrs = []string{"192.168.1.42:19840"}

	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)

	app := NewApp(state)
	app.runAsync = func(fn func()) { fn() }

	// Test on iPhone 16e (390pt) and iPhone 17 Pro (402pt) logical widths.
	for _, width := range []int{390, 402} {
		wf := float32(width)
		tt := mygoui.NewTester(app.View, width, 844)
		tt.Frame()

		// 1. Settings modal (all 4 tabs) must stay strictly within viewport bounds.
		if err := tt.Click("设置与 DERP"); err != nil {
			t.Fatalf("[w=%d] open settings: %v", width, err)
		}
		tt.Frame()
		for _, tab := range []string{"通用", "传输", "网络", "关于"} {
			if err := tt.Click(tab); err != nil {
				t.Fatalf("[w=%d] click settings tab %q: %v", width, tab, err)
			}
			tt.Frame()
			closeRect, ok := tt.Find("关闭设置")
			if !ok {
				t.Fatalf("[w=%d] missing settings close button on tab %q", width, tab)
			}
			if closeRect.X < 0 || closeRect.X+closeRect.W > wf {
				t.Fatalf("[w=%d] settings close button overflowed viewport on tab %q: rect=%+v", width, tab, closeRect)
			}
		}
		app.settingsOpen = false
		tt.Frame()

		// 2. Pairing modal must stay strictly within viewport bounds.
		app.openPairingFlow(0)
		tt.Frame()
		pairClose, ok := tt.Find("关闭")
		if !ok {
			t.Fatalf("[w=%d] missing pairing close button", width)
		}
		if pairClose.X < 0 || pairClose.X+pairClose.W > wf {
			t.Fatalf("[w=%d] pairing close button overflowed viewport: rect=%+v", width, pairClose)
		}
		app.pairOpen = false
		tt.Frame()

		// 3. Devices popover must stay within viewport bounds.
		app.devicesPopoverOpen = true
		app.expandedDeviceID = "dev-peer-002"
		tt.Frame()
		devTitle, ok := tt.Find("已配对设备")
		if !ok {
			t.Fatalf("[w=%d] missing devices popover title", width)
		}
		if devTitle.X < 0 || devTitle.X+devTitle.W > wf {
			t.Fatalf("[w=%d] devices popover overflowed viewport: rect=%+v", width, devTitle)
		}
		app.devicesPopoverOpen = false
		app.expandedDeviceID = ""
		tt.Frame()
	}
}

func TestLongUnbrokenTextWrapsInsideBubble(t *testing.T) {
	now := time.Now().UnixMilli()
	longPeerToken := "tailchat-pair://" + strings.Repeat("eyJ2IjoxLCJncm91cF9pZCI6IjAxTTgxSkcwNENKMlJOQUhEUjBF", 5)
	longSelfURL := "https://example.com/very/long/unbroken/token/" + strings.Repeat("a1b2c3d4e5f6g7h8", 12)

	api := newMockAppAPI()
	api.config.Language = model.LanguageChinese
	api.messages = []model.Message{
		{
			MsgID:          "msg-short-peer",
			AuthorDeviceID: "dev-peer-002",
			AuthorName:     "iPhone 16",
			AuthorSeq:      1,
			Kind:           model.MessageKindText,
			TextBody:       "kk",
			CreatedAt:      now - 120_000,
		},
		{
			MsgID:          "msg-short-self",
			AuthorDeviceID: "dev-self-001",
			AuthorName:     "MacBook Pro",
			AuthorSeq:      2,
			Kind:           model.MessageKindText,
			TextBody:       "rrr",
			CreatedAt:      now - 90_000,
		},
		{
			MsgID:          "msg-long-peer",
			AuthorDeviceID: "dev-peer-002",
			AuthorName:     "iPhone 16",
			AuthorSeq:      3,
			Kind:           model.MessageKindText,
			TextBody:       longPeerToken,
			CreatedAt:      now - 60_000,
		},
		{
			MsgID:          "msg-long-self",
			AuthorDeviceID: "dev-self-001",
			AuthorName:     "MacBook Pro",
			AuthorSeq:      4,
			Kind:           model.MessageKindText,
			TextBody:       longSelfURL,
			CreatedAt:      now - 30_000,
		},
	}

	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)
	app := NewApp(state)

	for _, width := range []int{390, 540} {
		wf := float32(width)
		tt := mygoui.NewTester(app.View, width, 800)
		tt.Frame()

		// Short messages must stay compact rather than stretching to max bubble width.
		shortRect, ok := tt.Find("kk")
		if !ok {
			t.Fatalf("[w=%d] expected short peer message", width)
		}
		if shortRect.W > 100 {
			t.Fatalf("[w=%d] short message stretched unexpectedly: rect=%+v", width, shortRect)
		}

		// Long unbroken peer token must wrap across multiple lines and stay inside viewport.
		peerRect, ok := tt.Find(longPeerToken)
		if !ok {
			t.Fatalf("[w=%d] expected long peer token", width)
		}
		if peerRect.X < 0 || peerRect.X+peerRect.W > wf-10 {
			t.Fatalf("[w=%d] long peer token overflowed viewport: rect=%+v", width, peerRect)
		}
		if peerRect.H < 60 {
			t.Fatalf("[w=%d] long peer token did not wrap onto multiple lines: rect=%+v", width, peerRect)
		}

		// Long unbroken self URL must also wrap and stay inside viewport.
		selfRect, ok := tt.Find(longSelfURL)
		if !ok {
			t.Fatalf("[w=%d] expected long self URL", width)
		}
		if selfRect.X < 0 || selfRect.X+selfRect.W > wf-10 {
			t.Fatalf("[w=%d] long self URL overflowed viewport: rect=%+v", width, selfRect)
		}
		if selfRect.H < 50 {
			t.Fatalf("[w=%d] long self URL did not wrap onto multiple lines: rect=%+v", width, selfRect)
		}
	}
}

func TestDesktopSettingsAITabFlow(t *testing.T) {
	mock, st, app, tt := newTestApp(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("pick free port: %v", err)
	}
	freePort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	mock.mu.Lock()
	mock.config.AIPort = freePort
	mock.mu.Unlock()
	st.RefreshAll()

	mgr := aiapi.NewManager(mock, aiapi.Options{DataDir: t.TempDir(), Version: "1.8.0-test"})
	t.Cleanup(func() { _ = mgr.Close() })
	st.SetAIController(mgr)

	var copiedText string
	var copiedConcealed bool
	app.writeClipboardText = func(text string, concealed bool) error {
		copiedText = text
		copiedConcealed = concealed
		return nil
	}

	// Open Settings and switch to the AI tab (index 3).
	if err := tt.Click("设置与 DERP"); err != nil {
		t.Fatalf("open settings: %v", err)
	}
	tt.Frame()
	if err := tt.Click("AI"); err != nil {
		t.Fatalf("click AI tab: %v", err)
	}
	tt.Frame()
	if app.settingsTab != 3 {
		t.Fatalf("settingsTab = %d, want 3", app.settingsTab)
	}
	if !tt.HasText("AI 集成（仅发送）") || !tt.HasText("未启用") {
		t.Fatalf("expected AI tab initial stopped state; texts=%v", tt.Texts())
	}
	if tt.HasText("保存设置") {
		t.Fatalf("AI tab must hide shared Save footer")
	}

	// Enable local AI service -> immediate apply without closing Settings modal.
	if err := tt.Click("启用本地 AI 服务"); err != nil {
		t.Fatalf("enable AI toggle: %v", err)
	}
	tt.Frame()
	if !app.settingsOpen {
		t.Fatalf("enabling AI must keep Settings modal open")
	}
	snap := st.Snapshot()
	if !snap.Config.AIEnabled || !snap.AIStatus.Running || snap.Config.AIToken == "" {
		t.Fatalf("expected AI enabled & running with generated token: cfg=%+v st=%+v", snap.Config, snap.AIStatus)
	}
	if !tt.HasText("运行中") {
		t.Fatalf("expected Running status badge; texts=%v", tt.Texts())
	}

	// Copy MCP JSON config -> must contain active URL and Bearer token.
	if err := tt.Click("复制 MCP 配置 (JSON)"); err != nil {
		t.Fatalf("click copy MCP JSON: %v", err)
	}
	tt.Frame()
	if !strings.Contains(copiedText, `"mcpServers"`) || !strings.Contains(copiedText, snap.Config.AIToken) {
		t.Fatalf("unexpected copied MCP JSON: %q", copiedText)
	}

	// Copy Install Skill Prompt -> must include tailchat-send SKILL.md instructions without leaking raw token.
	if !tt.HasText("安装 AI Skill") {
		t.Fatalf("expected Install AI Skill card; texts=%v", tt.Texts())
	}
	if err := tt.Click("复制安装 Skill 提示词"); err != nil {
		t.Fatalf("click copy install skill prompt: %v", err)
	}
	tt.Frame()
	wantPrompt := "请帮我安装这个 Skill：" + aiapi.DefaultSkillRawURL
	if copiedText != wantPrompt {
		t.Fatalf("install skill prompt = %q, want %q", copiedText, wantPrompt)
	}

	// Copy Token -> must use concealed clipboard flag.
	if err := tt.Click("复制 Token"); err != nil {
		t.Fatalf("click copy token: %v", err)
	}
	tt.Frame()
	if copiedText != snap.Config.AIToken || !copiedConcealed {
		t.Fatalf("copy token got text=%q concealed=%v", copiedText, copiedConcealed)
	}

	// Regenerate token -> immediately rotates token without closing modal.
	oldTok := snap.Config.AIToken
	if err := tt.Click("重新生成"); err != nil {
		t.Fatalf("click regenerate token: %v", err)
	}
	tt.Frame()
	newTok := st.Snapshot().Config.AIToken
	if newTok == "" || newTok == oldTok {
		t.Fatalf("token did not rotate: old=%q new=%q", oldTok, newTok)
	}

	// Saving General tab must NEVER clobber live AIEnabled / AIPort / AIToken.
	if err := tt.Click("通用"); err != nil {
		t.Fatalf("switch to General: %v", err)
	}
	tt.Frame()
	app.settingsDraft.DeviceName = "Studio-AI-Test"
	if err := tt.Click("保存设置"); err != nil {
		t.Fatalf("save General settings: %v", err)
	}
	tt.Frame()
	afterSave := st.Config()
	if afterSave.DeviceName != "Studio-AI-Test" || !afterSave.AIEnabled || afterSave.AIToken != newTok {
		t.Fatalf("saving General clobbered AI config: %+v", afterSave)
	}
}

func TestDesktopSettingsAIPortClearEditAndConflict(t *testing.T) {
	mock, st, app, tt := newTestApp(t)
	dataDir := t.TempDir()

	ln1, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("pick port1: %v", err)
	}
	port1 := ln1.Addr().(*net.TCPAddr).Port
	_ = ln1.Close()

	mock.mu.Lock()
	mock.config.AIPort = port1
	mock.mu.Unlock()
	st.RefreshAll()

	mgr := aiapi.NewManager(mock, aiapi.Options{DataDir: dataDir, Version: "1.8.0-test"})
	t.Cleanup(func() { _ = mgr.Close() })
	st.SetAIController(mgr)

	// Open Settings and go to AI tab.
	if err := tt.Click("设置与 DERP"); err != nil {
		t.Fatalf("open settings: %v", err)
	}
	tt.Frame()
	if err := tt.Click("AI"); err != nil {
		t.Fatalf("click AI tab: %v", err)
	}
	tt.Frame()

	// 1. Clearing aiPortInput to "" must NOT snap back to activePort on the next frame!
	app.aiPortInput = ""
	tt.Frame()
	if app.aiPortInput != "" {
		t.Fatalf("clearing aiPortInput snapped back to %q on next frame", app.aiPortInput)
	}

	// 2. Enable AI on port1 first.
	if err := tt.Click("启用本地 AI 服务"); err != nil {
		t.Fatalf("enable AI: %v", err)
	}
	tt.Frame()
	if !st.Snapshot().AIStatus.Running {
		t.Fatalf("expected AI running on port1=%d", port1)
	}

	// 3. Invalid port shows inline error without changing config.
	app.aiPortInput = "80"
	tt.Frame()
	if err := tt.Click("应用"); err != nil {
		t.Fatalf("click Apply (invalid): %v", err)
	}
	tt.Frame()
	if app.aiPortErr == "" {
		t.Fatalf("expected inline invalid port error")
	}

	// 4. Busy port persists desired port, cleans stale ai-api.json, and renders red failure badge.
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen blocker: %v", err)
	}
	defer blocker.Close()
	busyPort := blocker.Addr().(*net.TCPAddr).Port

	app.aiPortInput = fmt.Sprintf("%d", busyPort)
	tt.Frame()
	if err := tt.Click("应用"); err != nil {
		t.Fatalf("click Apply (busyPort): %v", err)
	}
	tt.Frame()

	snap := st.Snapshot()
	if snap.Config.AIPort != busyPort {
		t.Fatalf("expected desired busyPort=%d persisted, got %d", busyPort, snap.Config.AIPort)
	}
	if snap.AIStatus.Running || snap.AIStatus.LastError == "" {
		t.Fatalf("expected stopped error status on conflict, got %+v", snap.AIStatus)
	}
	if _, statErr := os.Stat(aiapi.DiscoveryPath(dataDir)); !os.IsNotExist(statErr) {
		t.Fatalf("stale discovery file must be removed on port conflict, statErr=%v", statErr)
	}
	if !tt.HasText("启动失败") {
		t.Fatalf("expected red failure badge in UI; texts=%v", tt.Texts())
	}
}

func TestStateChannelsSwitchingUnreadAndFallback(t *testing.T) {
	api := newMockAppAPI()
	now := time.Now().UnixMilli()
	// Add a second peer that is offline/custom-only to verify channel-scoped online counts,
	// plus an unjoined channel and a joined custom channel.
	api.devices = append(api.devices, model.Device{
		DeviceID:   "dev-peer-003",
		Name:       "Linux Box",
		Platform:   "linux",
		RouteEpoch: 1,
	})
	api.channels = append(api.channels,
		model.Channel{
			ChannelID: "ch-work",
			Name:      "Work",
			Members:   []string{"dev-self-001", "dev-peer-003"},
			CreatedAt: now - 50_000,
			UpdatedAt: now - 50_000,
		},
		model.Channel{
			ChannelID: "ch-other",
			Name:      "PrivateRoom",
			Members:   []string{"dev-peer-002"},
			CreatedAt: now - 40_000,
			UpdatedAt: now - 40_000,
		},
	)
	api.messages = append(api.messages, model.Message{
		MsgID:          "msg-work-001",
		ChannelID:      "ch-work",
		AuthorDeviceID: "dev-peer-003",
		AuthorName:     "Linux Box",
		AuthorSeq:      1,
		Kind:           model.MessageKindText,
		TextBody:       "Initial work msg",
		CreatedAt:      now - 20_000,
	})

	state := NewState(api)
	var cbMu sync.Mutex
	var activeChanges []string
	state.SetOnActiveChannelChanged(func(chID string) {
		cbMu.Lock()
		activeChanges = append(activeChanges, chID)
		cbMu.Unlock()
	})
	var remoteMsgs []model.Message
	state.SetOnRemoteMessage(func(msg model.Message) {
		cbMu.Lock()
		remoteMsgs = append(remoteMsgs, msg)
		cbMu.Unlock()
	})

	state.Start(context.Background())
	t.Cleanup(state.Stop)

	snap := state.Snapshot()
	if snap.ActiveChannelID != model.DefaultChannelID {
		t.Fatalf("initial ActiveChannelID = %q, want default", snap.ActiveChannelID)
	}
	if len(snap.JoinedChannels) != 2 || snap.JoinedChannels[0].ChannelID != model.DefaultChannelID || snap.JoinedChannels[1].ChannelID != "ch-work" {
		t.Fatalf("unexpected JoinedChannels: %+v", snap.JoinedChannels)
	}
	// Member-only channels: unjoined ch-other must not be exposed in snapshot Channels.
	if len(snap.Channels) != 2 {
		t.Fatalf("expected only joined channels in snap.Channels, got %+v", snap.Channels)
	}
	if snap.OnlineCount != 1 || snap.ChannelOnlineCount != 1 {
		t.Fatalf("expected pool & default channel online=1, got pool=%d ch=%d", snap.OnlineCount, snap.ChannelOnlineCount)
	}

	// Remote message in inactive ch-work increments unread without polluting active timeline.
	api.emit(model.AppEvent{
		Type:      model.EventMessageAdded,
		ChannelID: "ch-work",
		Message: &model.Message{
			MsgID:          "msg-work-remote",
			ChannelID:      "ch-work",
			AuthorDeviceID: "dev-peer-003",
			AuthorName:     "Linux Box",
			Kind:           model.MessageKindText,
			TextBody:       "Ping in work",
			CreatedAt:      now,
		},
	})
	api.mu.Lock()
	api.messages = append(api.messages, model.Message{
		MsgID:          "msg-work-remote",
		ChannelID:      "ch-work",
		AuthorDeviceID: "dev-peer-003",
		AuthorName:     "Linux Box",
		Kind:           model.MessageKindText,
		TextBody:       "Ping in work",
		CreatedAt:      now,
	})
	api.mu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if state.Snapshot().UnreadCounts["ch-work"] == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	snap = state.Snapshot()
	if snap.UnreadCounts["ch-work"] != 1 {
		t.Fatalf("expected UnreadCounts[ch-work] == 1, got %v", snap.UnreadCounts)
	}
	cbMu.Lock()
	gotRemote := append([]model.Message(nil), remoteMsgs...)
	cbMu.Unlock()
	if len(gotRemote) != 1 || gotRemote[0].MsgID != "msg-work-remote" {
		t.Fatalf("expected onRemoteMessage called for inactive channel message, got %+v", gotRemote)
	}
	for _, m := range snap.Messages {
		if m.MsgID == "msg-work-remote" {
			t.Fatalf("inactive channel message leaked into active timeline")
		}
	}

	// Switch to ch-work -> clears unread, loads ch-work messages, computes ch-work online=0 (dev-peer-003 offline) while pool online=1.
	state.SetSearchQuery("work")
	state.SelectChannel("ch-work")
	snap = state.Snapshot()
	if snap.ActiveChannelID != "ch-work" {
		t.Fatalf("ActiveChannelID = %q, want ch-work", snap.ActiveChannelID)
	}
	if snap.UnreadCounts["ch-work"] != 0 {
		t.Fatalf("expected unread cleared after SelectChannel, got %d", snap.UnreadCounts["ch-work"])
	}
	if snap.OnlineCount != 1 || snap.ChannelOnlineCount != 0 {
		t.Fatalf("expected pool online=1 and ch-work online=0, got pool=%d ch=%d", snap.OnlineCount, snap.ChannelOnlineCount)
	}
	if len(snap.Messages) != 2 || len(snap.SearchResults) != 2 {
		t.Fatalf("expected 2 messages and 2 search results in ch-work, got msgs=%d search=%d", len(snap.Messages), len(snap.SearchResults))
	}
	cbMu.Lock()
	gotChanges := append([]string(nil), activeChanges...)
	cbMu.Unlock()
	if len(gotChanges) == 0 || gotChanges[len(gotChanges)-1] != "ch-work" {
		t.Fatalf("expected onActiveChannelChanged(ch-work), got %v", gotChanges)
	}

	// SendText sends into active ch-work.
	state.SetSearchQuery("")
	if err := state.SendText(context.Background(), "Reply in work"); err != nil {
		t.Fatalf("SendText in ch-work: %v", err)
	}
	workMsgs, _ := api.ListChannelMessages("ch-work", 50, "")
	if len(workMsgs) != 3 {
		t.Fatalf("expected 3 messages in ch-work, got %d", len(workMsgs))
	}
	defMsgs, _ := api.ListChannelMessages(model.DefaultChannelID, 50, "")
	if len(defMsgs) != 2 {
		t.Fatalf("expected default channel untouched (2 msgs), got %d", len(defMsgs))
	}

	// Remove self from ch-work -> auto-falls back to default channel.
	if err := state.RemoveChannelMember(context.Background(), "ch-work", "dev-self-001"); err != nil {
		t.Fatalf("RemoveChannelMember self: %v", err)
	}
	snap = state.Snapshot()
	if snap.ActiveChannelID != model.DefaultChannelID {
		t.Fatalf("expected fallback to default after leaving ch-work, got %q", snap.ActiveChannelID)
	}
	if len(snap.Messages) != 2 {
		t.Fatalf("expected default messages reloaded after fallback, got %d", len(snap.Messages))
	}

	// Delete custom channel while active -> auto-falls back to default channel.
	ch2, err := state.CreateChannel(context.Background(), "Temp", []string{"dev-self-001"})
	if err != nil {
		t.Fatalf("CreateChannel Temp: %v", err)
	}
	state.SelectChannel(ch2.ChannelID)
	if state.ActiveChannelID() != ch2.ChannelID {
		t.Fatalf("expected active %q", ch2.ChannelID)
	}
	if err := state.DeleteChannel(context.Background(), ch2.ChannelID); err != nil {
		t.Fatalf("DeleteChannel Temp: %v", err)
	}
	if state.ActiveChannelID() != model.DefaultChannelID {
		t.Fatalf("expected fallback to default after deleting active channel, got %q", state.ActiveChannelID())
	}
}

func TestDesktopSchemeD1SidebarResponsiveCollapseAndToggle(t *testing.T) {
	api := newMockAppAPI()
	now := time.Now().UnixMilli()
	api.channels = append(api.channels, model.Channel{
		ChannelID: "ch-unjoined",
		Name:      "Photos",
		Members:   []string{"dev-peer-002"},
		CreatedAt: now,
		UpdatedAt: now,
	})

	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)

	app := NewApp(state)
	app.runAsync = func(fn func()) { fn() }

	// Wide desktop window (760x740): sidebar expanded by default.
	tt := mygoui.NewTester(app.View, 760, 740)
	tt.Frame()
	if !app.sidebarExpanded {
		t.Fatalf("expected sidebarExpanded=true at 760px width")
	}
	for _, want := range []string{"频道", "默认频道", "全部设备"} {
		if !tt.HasText(want) {
			t.Fatalf("expected wide D1 layout to render %q; texts=%v", want, tt.Texts())
		}
	}
	// Member-only channels: unjoined channel "Photos" must NOT appear and no self-join button exists.
	for _, hidden := range []string{"未加入的频道", "Photos", "加入"} {
		if tt.HasText(hidden) {
			t.Fatalf("unjoined channel text %q must not render in desktop sidebar; texts=%v", hidden, tt.Texts())
		}
	}
	if len(state.Snapshot().JoinedChannels) != 1 {
		t.Fatalf("expected only 1 joined channel, got %d", len(state.Snapshot().JoinedChannels))
	}

	// Render 2x light & dark snapshots at 760x740 without error.
	if img := mygoui.Render(app.View, 760, 740, 2); img == nil || img.Bounds().Dx() != 1520 {
		t.Fatalf("expected valid 1520x1480 2x light render, got %v", img)
	}
	api.mu.Lock()
	api.config.Theme = model.ThemeDark
	api.mu.Unlock()
	state.RefreshAll()
	if img := mygoui.Render(app.View, 760, 740, 2); img == nil || img.Bounds().Dx() != 1520 {
		t.Fatalf("expected valid 1520x1480 2x dark render, got %v", img)
	}

	// Manual toggle button collapses sidebar, then re-expands it.
	if err := tt.Click("展开 / 收起频道栏"); err != nil {
		t.Fatalf("click sidebar toggle: %v", err)
	}
	tt.Frame()
	if app.sidebarExpanded {
		t.Fatalf("expected sidebar collapsed after manual toggle")
	}
	if err := tt.Click("展开 / 收起频道栏"); err != nil {
		t.Fatalf("click sidebar toggle second time: %v", err)
	}
	tt.Frame()
	if !app.sidebarExpanded {
		t.Fatalf("expected sidebar re-expanded after second toggle")
	}

	// Resizing narrower (<640px) auto-collapses; resizing back (>=640px) auto-expands.
	tt.SetSize(500, 740)
	tt.Frame()
	if app.sidebarExpanded {
		t.Fatalf("expected sidebar to auto-collapse at 500px width")
	}
	tt.SetSize(760, 740)
	tt.Frame()
	if !app.sidebarExpanded {
		t.Fatalf("expected sidebar to auto-expand back at 760px width")
	}
}

func TestDesktopChannelModalsAndMembersPopover(t *testing.T) {
	api := newMockAppAPI()
	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)

	app := NewApp(state)
	app.runAsync = func(fn func()) { fn() }

	tt := mygoui.NewTester(app.View, 760, 740)
	tt.Frame()

	// 1. Create Channel Modal: open via "+", create "Design" (self pre-selected), switches to #Design.
	if err := tt.Click("新建频道"); err != nil {
		t.Fatalf("click 新建频道: %v", err)
	}
	tt.Frame()
	if !app.createChannelOpen {
		t.Fatalf("expected createChannelOpen=true")
	}
	tt.Type("Design")
	if err := tt.Click("创建"); err != nil {
		t.Fatalf("click 创建: %v", err)
	}
	tt.Frame()

	if app.createChannelOpen {
		t.Fatalf("expected create channel modal closed after submit")
	}
	snap := state.Snapshot()
	if snap.ActiveChannelID == model.DefaultChannelID || ChannelDisplayName(snap.ActiveChannel(), LocaleZH) != "Design" {
		t.Fatalf("expected switched to new channel Design, got active=%q", snap.ActiveChannelID)
	}
	designChID := snap.ActiveChannelID

	// 2. Channel Members Popover: >=1 member guard, add second member, and Pair Device to Channel.
	if err := tt.Click("频道成员"); err != nil {
		t.Fatalf("click 频道成员 pill: %v", err)
	}
	tt.Frame()
	if !app.channelMembersOpen || !tt.HasText("扫码配对加入本频道") {
		t.Fatalf("expected channel members popover open; open=%v texts=%v", app.channelMembersOpen, tt.Texts())
	}

	// Attempt to uncheck the only member (MacBook Pro) -> blocked by >=1 guard.
	if err := tt.Click("MacBook Pro"); err != nil {
		t.Fatalf("click MacBook Pro checkbox: %v", err)
	}
	tt.Frame()
	if !tt.HasText("频道至少保留 1 个成员") {
		t.Fatalf("expected >=1 member guard error; texts=%v", tt.Texts())
	}

	// Check iPhone 16 -> adds dev-peer-002 to Design.
	if err := tt.Click("iPhone 16"); err != nil {
		t.Fatalf("click iPhone 16 checkbox: %v", err)
	}
	tt.Frame()
	if !state.Snapshot().ActiveChannel().HasMember("dev-peer-002") {
		t.Fatalf("expected dev-peer-002 added to Design channel")
	}

	// Click "扫码配对加入本频道" -> opens Pairing modal targeting Design channel.
	if err := tt.Click("扫码配对加入本频道"); err != nil {
		t.Fatalf("click 扫码配对加入本频道: %v", err)
	}
	tt.Frame()
	if !app.pairOpen || app.pairTargetChannelID != designChID {
		t.Fatalf("expected pair modal open targeting %q, got open=%v target=%q", designChID, app.pairOpen, app.pairTargetChannelID)
	}
	if !tt.HasText("配对后将加入：默认频道 + Design") {
		t.Fatalf("expected target channel badge in pairing modal; texts=%v", tt.Texts())
	}
	if app.pairToken == nil || app.pairToken.ChannelID != designChID {
		t.Fatalf("expected generated PairingToken.ChannelID=%q, got %+v", designChID, app.pairToken)
	}
	if err := tt.Click("关闭"); err != nil {
		t.Fatalf("close pairing modal: %v", err)
	}
	tt.Frame()

	// 3. Channel Settings Modal: rename Design -> Product, then delete Product -> fallback to 默认频道.
	if err := tt.Click("频道设置"); err != nil {
		t.Fatalf("click 频道设置: %v", err)
	}
	tt.Frame()
	if !app.channelSettingsOpen || !tt.HasText("删除频道") {
		t.Fatalf("expected channel settings modal open with delete button; texts=%v", tt.Texts())
	}
	app.channelRenameInput = "Product"
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("click 保存 channel rename: %v", err)
	}
	tt.Frame()
	if ChannelDisplayName(state.Snapshot().ActiveChannel(), LocaleZH) != "Product" {
		t.Fatalf("expected channel renamed to Product, got %q", state.Snapshot().ActiveChannel().Name)
	}

	// Re-open channel settings and delete Product.
	if err := tt.Click("频道设置"); err != nil {
		t.Fatalf("re-open 频道设置: %v", err)
	}
	tt.Frame()
	if err := tt.Click("删除频道"); err != nil {
		t.Fatalf("click 删除频道: %v", err)
	}
	tt.Frame()
	if !tt.HasText("确认删除 #Product？") {
		t.Fatalf("expected delete confirmation prompt; texts=%v", tt.Texts())
	}
	if err := tt.Click("确认删除"); err != nil {
		t.Fatalf("click 确认删除: %v", err)
	}
	tt.Frame()
	if state.ActiveChannelID() != model.DefaultChannelID {
		t.Fatalf("expected active channel to fall back to default after deletion, got %q", state.ActiveChannelID())
	}
}

func TestDesktopNotificationTitleFormatting(t *testing.T) {
	if got := formatDesktopNotificationTitle(model.DefaultChannelID, "默认频道", "iPhone 16"); got != "TailChat · iPhone 16" {
		t.Fatalf("default channel title = %q, want 'TailChat · iPhone 16'", got)
	}
	if got := formatDesktopNotificationTitle("", "General", "iPhone 16"); got != "TailChat · iPhone 16" {
		t.Fatalf("empty channel ID title = %q, want 'TailChat · iPhone 16'", got)
	}
	if got := formatDesktopNotificationTitle("ch-work", "Work", "iPhone 16"); got != "TailChat · [Work] iPhone 16" {
		t.Fatalf("custom channel title = %q, want 'TailChat · [Work] iPhone 16'", got)
	}
}





