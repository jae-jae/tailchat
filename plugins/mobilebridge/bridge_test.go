package mobilebridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"tailchat/internal/model"
)

type fakeNative struct {
	mu           sync.Mutex
	available    bool
	calls        []string
	handlers     map[string]func([]byte)
	outbox       []SharePayload
	scanReply    scanQRCodeReply
	scanErr      error
	installReply installAPKReply
	installErr   error
	tvReply      isTVReply
	tvErr        error
	mediaReply   mediaPickReply
	mediaErr     error
}

func newFakeNative(available bool) *fakeNative {
	return &fakeNative{
		available: available,
		handlers:  make(map[string]func([]byte)),
	}
}

func (f *fakeNative) Available() bool { return f.available }

func (f *fakeNative) Call(_ context.Context, method string, args, reply any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, method)
	if method == "drainOutbox" && reply != nil {
		if dst, ok := reply.(*[]SharePayload); ok {
			*dst = append([]SharePayload(nil), f.outbox...)
			f.outbox = nil
		}
	}
	if method == "scanQRCode" {
		if f.scanErr != nil {
			return f.scanErr
		}
		if reply != nil {
			raw, err := json.Marshal(f.scanReply)
			if err != nil {
				return err
			}
			return json.Unmarshal(raw, reply)
		}
	}
	if method == "installAPK" {
		if f.installErr != nil {
			return f.installErr
		}
		if reply != nil {
			raw, err := json.Marshal(f.installReply)
			if err != nil {
				return err
			}
			return json.Unmarshal(raw, reply)
		}
	}
	if method == "isTV" {
		if f.tvErr != nil {
			return f.tvErr
		}
		if reply != nil {
			raw, err := json.Marshal(f.tvReply)
			if err != nil {
				return err
			}
			return json.Unmarshal(raw, reply)
		}
	}
	if method == "takePhoto" || method == "pickPhotoLibrary" {
		if f.mediaErr != nil {
			return f.mediaErr
		}
		if reply != nil {
			raw, err := json.Marshal(f.mediaReply)
			if err != nil {
				return err
			}
			return json.Unmarshal(raw, reply)
		}
	}
	return nil
}

func (f *fakeNative) On(name string, fn func([]byte)) func() {
	f.mu.Lock()
	f.handlers[name] = fn
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		delete(f.handlers, name)
		f.mu.Unlock()
	}
}

func (f *fakeNative) emit(name string, v any) {
	raw, _ := json.Marshal(v)
	f.mu.Lock()
	h := f.handlers[name]
	f.mu.Unlock()
	if h != nil {
		h(raw)
	}
}

func (f *fakeNative) recordedCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.calls))
	copy(out, f.calls)
	return out
}

type sentTextRecord struct {
	channelID string
	text      string
}

type sentFileRecord struct {
	channelID string
	path      string
}

type stubAppAPI struct {
	mu        sync.Mutex
	identity  model.LocalIdentity
	channels  []model.Channel
	active    bool
	transfers []model.TransferTask
	texts     []string
	files     []string
	textLog   []sentTextRecord
	fileLog   []sentFileRecord
	subs      []chan model.AppEvent
}

var _ model.AppAPI = (*stubAppAPI)(nil)

func (s *stubAppAPI) Start(context.Context) error                         { return nil }
func (s *stubAppAPI) Close(context.Context) error                         { return nil }
func (s *stubAppAPI) Identity() model.LocalIdentity                       { return s.identity }
func (s *stubAppAPI) Config() model.AppConfig                             { return model.AppConfig{} }
func (s *stubAppAPI) UpdateConfig(context.Context, model.AppConfig) error { return nil }
func (s *stubAppAPI) UpdateDERP(context.Context, model.DERPConfig) error  { return nil }
func (s *stubAppAPI) ListChannels() ([]model.Channel, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.channels == nil {
		return []model.Channel{{ChannelID: model.DefaultChannelID, Name: "General", IsDefault: true}}, nil
	}
	out := make([]model.Channel, len(s.channels))
	for i, ch := range s.channels {
		out[i] = ch.Clone()
	}
	return out, nil
}
func (s *stubAppAPI) GetChannel(string) (*model.Channel, error) { return nil, nil }
func (s *stubAppAPI) CreateChannel(context.Context, string, []string) (*model.Channel, error) {
	return nil, nil
}
func (s *stubAppAPI) RenameChannel(context.Context, string, string) error       { return nil }
func (s *stubAppAPI) DeleteChannel(context.Context, string) error               { return nil }
func (s *stubAppAPI) AddChannelMember(context.Context, string, string) error    { return nil }
func (s *stubAppAPI) RemoveChannelMember(context.Context, string, string) error { return nil }
func (s *stubAppAPI) DeleteMessage(context.Context, string) error               { return nil }
func (s *stubAppAPI) ClearAllMessages(context.Context) error                    { return nil }
func (s *stubAppAPI) ClearChannelMessages(context.Context, string) error        { return nil }
func (s *stubAppAPI) ResolveLocalFile(context.Context, string) (string, error)  { return "", nil }
func (s *stubAppAPI) ListMessages(int, string) ([]model.Message, error)         { return nil, nil }
func (s *stubAppAPI) ListChannelMessages(string, int, string) ([]model.Message, error) {
	return nil, nil
}
func (s *stubAppAPI) SearchMessages(string, int) ([]model.Message, error) { return nil, nil }
func (s *stubAppAPI) SearchChannelMessages(string, string, int) ([]model.Message, error) {
	return nil, nil
}
func (s *stubAppAPI) DownloadFile(context.Context, string) error        { return nil }
func (s *stubAppAPI) PauseTransfer(string) error                        { return nil }
func (s *stubAppAPI) CancelTransfer(string) error                       { return nil }
func (s *stubAppAPI) GetTransfer(string) (*model.TransferTask, error)   { return nil, nil }
func (s *stubAppAPI) ListDevices(bool) ([]model.Device, error)          { return nil, nil }
func (s *stubAppAPI) PeerStatuses() []model.PeerConnStatus              { return nil }
func (s *stubAppAPI) CancelPairing() error                              { return nil }
func (s *stubAppAPI) JoinWithPairingCode(context.Context, string) error { return nil }
func (s *stubAppAPI) JoinWithPairingCodeWithOptions(context.Context, string, model.JoinPairingOptions) error {
	return nil
}
func (s *stubAppAPI) RevokeDevice(context.Context, string) error        { return nil }
func (s *stubAppAPI) CreatePairingCode(context.Context, int) (string, model.PairingToken, error) {
	return "", model.PairingToken{}, nil
}
func (s *stubAppAPI) CreateChannelPairingCode(context.Context, string, int) (string, model.PairingToken, error) {
	return "", model.PairingToken{}, nil
}

func (s *stubAppAPI) SendText(ctx context.Context, text string) (*model.Message, error) {
	return s.SendTextInChannel(ctx, model.DefaultChannelID, text)
}

func (s *stubAppAPI) SendTextInChannel(_ context.Context, channelID, text string) (*model.Message, error) {
	chID := model.NormalizeChannelID(channelID)
	s.mu.Lock()
	s.texts = append(s.texts, text)
	s.textLog = append(s.textLog, sentTextRecord{channelID: chID, text: text})
	s.mu.Unlock()
	return &model.Message{Kind: model.MessageKindText, ChannelID: chID, TextBody: text}, nil
}

func (s *stubAppAPI) SendFile(ctx context.Context, path string) (*model.Message, error) {
	return s.SendFileInChannel(ctx, model.DefaultChannelID, path)
}

func (s *stubAppAPI) SendFileInChannel(_ context.Context, channelID, path string) (*model.Message, error) {
	chID := model.NormalizeChannelID(channelID)
	s.mu.Lock()
	s.files = append(s.files, path)
	s.fileLog = append(s.fileLog, sentFileRecord{channelID: chID, path: path})
	s.mu.Unlock()
	return &model.Message{Kind: model.MessageKindFile, ChannelID: chID}, nil
}

func (s *stubAppAPI) SendBytes(_ context.Context, _, _ string, _ []byte) (*model.Message, error) {
	return &model.Message{Kind: model.MessageKindFile}, nil
}

func (s *stubAppAPI) SendBytesInChannel(_ context.Context, channelID, _, _ string, _ []byte) (*model.Message, error) {
	return &model.Message{Kind: model.MessageKindFile, ChannelID: model.NormalizeChannelID(channelID)}, nil
}

func (s *stubAppAPI) ListTransfers() ([]model.TransferTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]model.TransferTask, len(s.transfers))
	copy(out, s.transfers)
	return out, nil
}

func (s *stubAppAPI) HasActiveTransfers() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

func (s *stubAppAPI) Subscribe() (<-chan model.AppEvent, func()) {
	ch := make(chan model.AppEvent, 16)
	s.mu.Lock()
	s.subs = append(s.subs, ch)
	s.mu.Unlock()
	return ch, func() {}
}

func (s *stubAppAPI) emitTransfer(active bool, done, total int64) {
	s.mu.Lock()
	s.active = active
	state := model.TransferDone
	if active {
		state = model.TransferRunning
	}
	task := model.TransferTask{
		BlobHash:   "blob-1",
		State:      state,
		BytesDone:  done,
		BytesTotal: total,
	}
	s.transfers = []model.TransferTask{task}
	subs := append([]chan model.AppEvent(nil), s.subs...)
	s.mu.Unlock()
	for _, ch := range subs {
		ch <- model.AppEvent{Type: model.EventTransferUpdated, Transfer: &task}
	}
}

func waitForCondition(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal(msg)
}

func TestForegroundLifecycleAndShareEvents(t *testing.T) {
	api := &stubAppAPI{}
	nat := newFakeNative(true)
	nat.outbox = []SharePayload{{Text: "queued from iOS Share Extension"}}

	ctrl := attachWith(context.Background(), api, nat, false)
	defer ctrl.Close()

	// Outbox should drain on attach.
	waitForCondition(t, time.Second, func() bool {
		api.mu.Lock()
		defer api.mu.Unlock()
		return len(api.texts) == 1 && api.texts[0] == "queued from iOS Share Extension"
	}, "expected outbox text to be drained on attach")

	// Transfer transitions: false -> true -> update -> false.
	api.emitTransfer(true, 1024, 4096)
	waitForCondition(t, time.Second, func() bool {
		for _, c := range nat.recordedCalls() {
			if c == "startForeground" {
				return true
			}
		}
		return false
	}, "expected startForeground call")

	api.emitTransfer(true, 2048, 4096)
	waitForCondition(t, time.Second, func() bool {
		for _, c := range nat.recordedCalls() {
			if c == "updateForeground" {
				return true
			}
		}
		return false
	}, "expected updateForeground call")

	api.emitTransfer(false, 4096, 4096)
	waitForCondition(t, time.Second, func() bool {
		for _, c := range nat.recordedCalls() {
			if c == "stopForeground" {
				return true
			}
		}
		return false
	}, "expected stopForeground call")

	// Live share event from Android ShareReceiverActivity.
	nat.emit("share", SharePayload{
		Text:  "Shared link",
		Files: []string{"/cache/shared-inbox/photo.jpg"},
	})
	waitForCondition(t, time.Second, func() bool {
		api.mu.Lock()
		defer api.mu.Unlock()
		return len(api.texts) == 2 && len(api.files) == 1 && api.files[0] == "/cache/shared-inbox/photo.jpg"
	}, "expected live share event to call SendText and SendFile")
}

func TestDesktopNoOpWhenUnavailable(t *testing.T) {
	api := &stubAppAPI{}
	nat := newFakeNative(false)

	ctrl := attachWith(context.Background(), api, nat, false)
	api.emitTransfer(true, 100, 200)
	time.Sleep(30 * time.Millisecond)
	ctrl.Close()

	if calls := nat.recordedCalls(); len(calls) != 0 {
		t.Fatalf("expected zero native calls when unavailable on desktop, got %v", calls)
	}
}

func TestDrainOutboxDir(t *testing.T) {
	dir := t.TempDir()
	itemDir := filepath.Join(dir, "item-001")
	if err := os.MkdirAll(itemDir, 0o755); err != nil {
		t.Fatal(err)
	}
	imgPath := filepath.Join(itemDir, "clip.png")
	if err := os.WriteFile(imgPath, []byte("fakepng"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest, _ := json.Marshal(OutboxManifest{
		ID:        "item-001",
		Text:      "Check out this screenshot",
		Files:     []string{"clip.png"},
		CreatedAt: time.Now().UnixMilli(),
	})
	if err := os.WriteFile(filepath.Join(itemDir, "manifest.json"), manifest, 0o600); err != nil {
		t.Fatal(err)
	}

	api := &stubAppAPI{}
	n, err := DrainOutboxDir(context.Background(), dir, api)
	if err != nil {
		t.Fatalf("DrainOutboxDir: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected 1 item processed, got %d", n)
	}
	if len(api.texts) != 1 || api.texts[0] != "Check out this screenshot" {
		t.Fatalf("unexpected texts: %v", api.texts)
	}
	if len(api.files) != 1 || api.files[0] != imgPath {
		t.Fatalf("unexpected files: %v", api.files)
	}
	if _, err := os.Stat(itemDir); !os.IsNotExist(err) {
		t.Fatalf("expected consumed item directory to be removed")
	}
}

func TestScanQRCodeUnavailableOnDesktop(t *testing.T) {
	nat := newFakeNative(false)
	code, err := scanQRCodeWith(context.Background(), nat)
	if !errors.Is(err, ErrScannerUnavailable) {
		t.Fatalf("expected ErrScannerUnavailable, got code=%q err=%v", code, err)
	}
	if calls := nat.recordedCalls(); len(calls) != 0 {
		t.Fatalf("expected zero native calls when unavailable, got %v", calls)
	}

	// Top-level ScanQRCode should also safely return ErrScannerUnavailable on desktop.
	code, err = ScanQRCode(context.Background())
	if !errors.Is(err, ErrScannerUnavailable) {
		t.Fatalf("expected top-level ScanQRCode ErrScannerUnavailable on desktop, got code=%q err=%v", code, err)
	}
}

func TestScanQRCodeSuccess(t *testing.T) {
	nat := newFakeNative(true)
	nat.scanReply = scanQRCodeReply{Code: "  tailchat-pair://v1?id=node1&token=secret123  "}

	code, err := scanQRCodeWith(context.Background(), nat)
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if code != "tailchat-pair://v1?id=node1&token=secret123" {
		t.Fatalf("unexpected decoded QR code: %q", code)
	}
	if calls := nat.recordedCalls(); len(calls) != 1 || calls[0] != "scanQRCode" {
		t.Fatalf("expected [scanQRCode], got %v", calls)
	}
}

func TestScanQRCodeCancelled(t *testing.T) {
	cases := []struct {
		name  string
		reply scanQRCodeReply
		err   error
	}{
		{
			name:  "cancelled flag",
			reply: scanQRCodeReply{Cancelled: true},
		},
		{
			name:  "empty payload",
			reply: scanQRCodeReply{Code: "   "},
		},
		{
			name: "cancelled error british spelling",
			err:  errors.New("Cancelled: user tapped close"),
		},
		{
			name: "canceled error us spelling",
			err:  errors.New("scan canceled by user"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nat := newFakeNative(true)
			nat.scanReply = tc.reply
			nat.scanErr = tc.err

			code, err := scanQRCodeWith(context.Background(), nat)
			if !errors.Is(err, ErrScanCancelled) {
				t.Fatalf("expected ErrScanCancelled, got code=%q err=%v", code, err)
			}
		})
	}
}

func TestScanQRCodeNativeErrors(t *testing.T) {
	t.Run("native unavailable error", func(t *testing.T) {
		nat := newFakeNative(true)
		nat.scanErr = errors.New("Unavailable: Camera permission denied")

		_, err := scanQRCodeWith(context.Background(), nat)
		if !errors.Is(err, ErrScannerUnavailable) {
			t.Fatalf("expected ErrScannerUnavailable, got %v", err)
		}
	})

	t.Run("native permission denied error", func(t *testing.T) {
		nat := newFakeNative(true)
		nat.scanErr = errors.New("PermissionDenied: Camera permission denied")

		_, err := scanQRCodeWith(context.Background(), nat)
		if !errors.Is(err, ErrCameraPermissionDenied) {
			t.Fatalf("expected ErrCameraPermissionDenied, got %v", err)
		}
	})

	t.Run("unsupported error", func(t *testing.T) {
		nat := newFakeNative(true)
		nat.scanErr = errors.ErrUnsupported

		_, err := scanQRCodeWith(context.Background(), nat)
		if !errors.Is(err, ErrScannerUnavailable) {
			t.Fatalf("expected ErrScannerUnavailable, got %v", err)
		}
	})

	t.Run("native camera error preserved", func(t *testing.T) {
		nat := newFakeNative(true)
		nat.scanErr = errors.New("CameraError: capture session failed")

		_, err := scanQRCodeWith(context.Background(), nat)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if errors.Is(err, ErrScannerUnavailable) || errors.Is(err, ErrScanCancelled) {
			t.Fatalf("expected raw camera error, got %v", err)
		}
		if !strings.Contains(err.Error(), "capture session failed") {
			t.Fatalf("unexpected error message: %v", err)
		}
	})
}

func TestInstallAPK(t *testing.T) {
	// Unavailable on desktop.
	natOff := newFakeNative(false)
	if _, err := installAPKWith(context.Background(), natOff, "/cache/tailchat-1.8.0.apk"); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported when unavailable, got %v", err)
	}

	// Needs unknown-sources install permission.
	natPerm := newFakeNative(true)
	natPerm.installReply = installAPKReply{NeedsPermission: true, Launched: false}
	needsPerm, err := installAPKWith(context.Background(), natPerm, "/cache/tailchat-1.8.0.apk")
	if err != nil || !needsPerm {
		t.Fatalf("expected (true, nil), got (%v, %v)", needsPerm, err)
	}

	// Launched Android PackageInstaller cleanly.
	natOK := newFakeNative(true)
	natOK.installReply = installAPKReply{NeedsPermission: false, Launched: true}
	needsPerm, err = installAPKWith(context.Background(), natOK, "/cache/tailchat-1.8.0.apk")
	if err != nil || needsPerm {
		t.Fatalf("expected (false, nil), got (%v, %v)", needsPerm, err)
	}
}

func TestShareChannelRoutingAndFallback(t *testing.T) {
	api := &stubAppAPI{
		identity: model.LocalIdentity{DeviceID: "self-mob"},
		channels: []model.Channel{
			{ChannelID: model.DefaultChannelID, Name: "General", IsDefault: true, Members: []string{"self-mob"}},
			{ChannelID: "ch-work", Name: "Work", Members: []string{"self-mob", "peer-1"}},
			{ChannelID: "ch-left", Name: "Left", Members: []string{"peer-1"}},
			{ChannelID: "ch-deleted", Name: "Deleted", Deleted: true, Members: []string{"self-mob"}},
		},
	}
	nat := newFakeNative(true)
	ctrl := attachWith(context.Background(), api, nat, false)
	defer ctrl.Close()

	// 1. Explicit payload.ChannelID wins over active channel.
	ctrl.SetActiveChannel("ch-work")
	nat.emit("share", SharePayload{
		ChannelID: model.DefaultChannelID,
		Text:      "explicit default",
		Files:     []string{"/tmp/a.txt"},
	})
	waitForCondition(t, time.Second, func() bool {
		api.mu.Lock()
		defer api.mu.Unlock()
		return len(api.textLog) == 1 && len(api.fileLog) == 1
	}, "expected explicit channel share")
	if api.textLog[0].channelID != model.DefaultChannelID || api.fileLog[0].channelID != model.DefaultChannelID {
		t.Fatalf("expected explicit default channel, got text=%+v file=%+v", api.textLog[0], api.fileLog[0])
	}

	// 2. Empty payload.ChannelID falls back to active channel when joined.
	nat.emit("share", SharePayload{Text: "to active work"})
	waitForCondition(t, time.Second, func() bool {
		api.mu.Lock()
		defer api.mu.Unlock()
		return len(api.textLog) == 2
	}, "expected active channel share")
	if api.textLog[1].channelID != "ch-work" {
		t.Fatalf("expected active channel ch-work, got %+v", api.textLog[1])
	}

	// 3. Active channel not joined -> falls back to DefaultChannelID.
	ctrl.SetActiveChannel("ch-left")
	nat.emit("share", SharePayload{Text: "left fallback"})
	waitForCondition(t, time.Second, func() bool {
		api.mu.Lock()
		defer api.mu.Unlock()
		return len(api.textLog) == 3
	}, "expected non-joined fallback share")
	if api.textLog[2].channelID != model.DefaultChannelID {
		t.Fatalf("expected fallback to default for ch-left, got %+v", api.textLog[2])
	}

	// 4. Active channel deleted -> falls back to DefaultChannelID.
	ctrl.SetActiveChannel("ch-deleted")
	nat.emit("share", SharePayload{Text: "deleted fallback"})
	waitForCondition(t, time.Second, func() bool {
		api.mu.Lock()
		defer api.mu.Unlock()
		return len(api.textLog) == 4
	}, "expected deleted fallback share")
	if api.textLog[3].channelID != model.DefaultChannelID {
		t.Fatalf("expected fallback to default for ch-deleted, got %+v", api.textLog[3])
	}

	// 5. OutboxManifest respects ChannelID.
	dir := t.TempDir()
	itemDir := filepath.Join(dir, "item-ch")
	if err := os.MkdirAll(itemDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(itemDir, "note.txt"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest, _ := json.Marshal(OutboxManifest{
		ID:        "item-ch",
		ChannelID: "ch-work",
		Text:      "outbox channel text",
		Files:     []string{"note.txt"},
	})
	if err := os.WriteFile(filepath.Join(itemDir, "manifest.json"), manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := DrainOutboxDir(context.Background(), dir, api)
	if err != nil || n != 1 {
		t.Fatalf("DrainOutboxDir: n=%d err=%v", n, err)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	if api.textLog[4].channelID != "ch-work" || api.fileLog[1].channelID != "ch-work" {
		t.Fatalf("expected outbox routed to ch-work, got text=%+v file=%+v", api.textLog[4], api.fileLog[1])
	}
}

func TestTakePhotoAndPickPhotoLibrary(t *testing.T) {
	// Unavailable on desktop / when native bridge absent.
	unavail := newFakeNative(false)
	if _, err := callMediaPickerWith(context.Background(), unavail, "takePhoto"); !errors.Is(err, ErrPickerUnavailable) {
		t.Fatalf("expected ErrPickerUnavailable when unavailable, got %v", err)
	}
	if _, err := TakePhoto(context.Background()); !errors.Is(err, ErrPickerUnavailable) {
		t.Fatalf("expected top-level TakePhoto ErrPickerUnavailable on desktop, got %v", err)
	}
	if _, err := PickPhotoLibrary(context.Background()); !errors.Is(err, ErrPickerUnavailable) {
		t.Fatalf("expected top-level PickPhotoLibrary ErrPickerUnavailable on desktop, got %v", err)
	}

	// TakePhoto success.
	nat := newFakeNative(true)
	nat.mediaReply = mediaPickReply{Paths: []string{" /tmp/photo-1.jpg "}}
	paths, err := callMediaPickerWith(context.Background(), nat, "takePhoto")
	if err != nil || len(paths) != 1 || paths[0] != "/tmp/photo-1.jpg" {
		t.Fatalf("takePhoto unexpected result: paths=%v err=%v", paths, err)
	}

	// PickPhotoLibrary multi-select success.
	nat.mediaReply = mediaPickReply{Paths: []string{"/tmp/a.heic", "/tmp/b.mov"}}
	paths, err = callMediaPickerWith(context.Background(), nat, "pickPhotoLibrary")
	if err != nil || len(paths) != 2 || paths[0] != "/tmp/a.heic" || paths[1] != "/tmp/b.mov" {
		t.Fatalf("pickPhotoLibrary unexpected result: paths=%v err=%v", paths, err)
	}

	// Cancel returns (nil, nil) without error.
	nat.mediaReply = mediaPickReply{Cancelled: true}
	paths, err = callMediaPickerWith(context.Background(), nat, "pickPhotoLibrary")
	if err != nil || len(paths) != 0 {
		t.Fatalf("expected (nil, nil) on cancel, got paths=%v err=%v", paths, err)
	}

	// Permission denied maps to ErrCameraPermissionDenied.
	nat.mediaErr = &mygo.NativeError{Code: "PermissionDenied", Message: "Camera permission denied"}
	if _, err := callMediaPickerWith(context.Background(), nat, "takePhoto"); !errors.Is(err, ErrCameraPermissionDenied) {
		t.Fatalf("expected ErrCameraPermissionDenied, got %v", err)
	}
}
