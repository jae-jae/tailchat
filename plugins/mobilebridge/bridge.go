package mobilebridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"tailchat/internal/model"
)

var (
	// ErrScannerUnavailable indicates the native camera QR scanner is unavailable
	// (desktop build, simulator, missing camera hardware, or denied permission).
	ErrScannerUnavailable = errors.New("mobilebridge: QR scanner unavailable on this platform")
	// ErrCameraPermissionDenied indicates the user denied camera access for QR scanning.
	ErrCameraPermissionDenied = errors.New("mobilebridge: camera permission denied")
	// ErrScanCancelled indicates the user cancelled or dismissed the QR scanner.
	ErrScanCancelled = errors.New("mobilebridge: QR scan cancelled")
	// ErrPickerUnavailable indicates the native camera or photo library picker is unavailable.
	ErrPickerUnavailable = errors.New("mobilebridge: media picker unavailable on this platform")
)

const (
	// PluginID matches mobile.id in mygo-plugin.json.
	PluginID = "mobilebridge"
	// AppGroupID is the shared iOS App Group identifier between TailChat and ShareExtension.
	AppGroupID = "group.dev.tailchat.shared"
	// FlushOutboxURL is the deep link opened by the iOS Share Extension ("Send Now").
	FlushOutboxURL = "tailchat://flush-outbox"
)

// SharePayload represents text and/or local file paths forwarded from Android ACTION_SEND
// or drained from the iOS App Group outbox.
type SharePayload struct {
	ID        string   `json:"id,omitempty"`
	ChannelID string   `json:"channel_id,omitempty"`
	Text      string   `json:"text,omitempty"`
	Files     []string `json:"files,omitempty"`
	Source    string   `json:"source,omitempty"`
}

// ForegroundStatus describes the aggregate active transfer status passed to Android's
// TransferForegroundService notification.
type ForegroundStatus struct {
	Title       string `json:"title"`
	Detail      string `json:"detail"`
	ActiveCount int    `json:"active_count"`
	ProgressPct int    `json:"progress_pct"`
	BytesDone   int64  `json:"bytes_done"`
	BytesTotal  int64  `json:"bytes_total"`
}

// nativeTransport abstracts mygo.NativePlugin so bridge logic can be unit-tested on desktop.
type nativeTransport interface {
	Available() bool
	Call(ctx context.Context, method string, args, reply any) error
	On(name string, fn func(data []byte)) (off func())
}

type mygoNativeAdapter struct {
	p *mygo.NativePlugin
}

func (a mygoNativeAdapter) Available() bool { return a.p.Available() }
func (a mygoNativeAdapter) Call(ctx context.Context, method string, args, reply any) error {
	return a.p.Call(ctx, method, args, reply)
}
func (a mygoNativeAdapter) On(name string, fn func(data []byte)) func() {
	return a.p.On(name, fn)
}

type scanQRCodeReply struct {
	Code      string `json:"code"`
	Cancelled bool   `json:"cancelled"`
}

type installAPKReply struct {
	NeedsPermission bool `json:"needs_permission"`
	Launched        bool `json:"launched"`
}

type mediaPickReply struct {
	Paths     []string `json:"paths"`
	Cancelled bool     `json:"cancelled"`
}

// InstallAPK launches Android's system package installer for the verified local APK file.
// When Android requires the user to enable "Install unknown apps" first, it opens that
// Settings screen and returns (true, nil) so the caller can prompt the user to tap Install again.
func InstallAPK(ctx context.Context, apkPath string) (needsPermission bool, err error) {
	return installAPKWith(ctx, mygoNativeAdapter{p: mygo.Native(PluginID)}, apkPath)
}

func installAPKWith(ctx context.Context, native nativeTransport, apkPath string) (bool, error) {
	if native == nil || !native.Available() {
		return false, errors.ErrUnsupported
	}
	cleanPath := strings.TrimSpace(apkPath)
	if cleanPath == "" {
		return false, errors.New("mobilebridge: apk path is empty")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var resp installAPKReply
	if err := native.Call(ctx, "installAPK", map[string]any{"path": cleanPath}, &resp); err != nil {
		return false, err
	}
	if resp.NeedsPermission {
		return true, nil
	}
	if !resp.Launched {
		return false, errors.New("mobilebridge: Android package installer did not launch")
	}
	return false, nil
}

// ScanQRCode launches the native camera QR code scanner on iOS/Android and returns the decoded QR payload.
func ScanQRCode(ctx context.Context) (string, error) {
	return scanQRCodeWith(ctx, mygoNativeAdapter{p: mygo.Native(PluginID)})
}

func scanQRCodeWith(ctx context.Context, native nativeTransport) (string, error) {
	if native == nil || !native.Available() {
		return "", ErrScannerUnavailable
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var resp scanQRCodeReply
	if err := native.Call(ctx, "scanQRCode", nil, &resp); err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			return "", ErrScannerUnavailable
		}
		var nativeErr *mygo.NativeError
		if errors.As(err, &nativeErr) {
			switch strings.ToLower(strings.TrimSpace(nativeErr.Code)) {
			case "unavailable":
				return "", ErrScannerUnavailable
			case "permissiondenied":
				return "", ErrCameraPermissionDenied
			case "cancelled", "canceled":
				return "", ErrScanCancelled
			}
		}
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "cancelled") || strings.Contains(lower, "canceled") {
			return "", ErrScanCancelled
		}
		if strings.Contains(lower, "unavailable") {
			return "", ErrScannerUnavailable
		}
		if strings.Contains(lower, "permission") && strings.Contains(lower, "denied") {
			return "", ErrCameraPermissionDenied
		}
		return "", err
	}
	if resp.Cancelled {
		return "", ErrScanCancelled
	}
	code := strings.TrimSpace(resp.Code)
	if code == "" {
		return "", ErrScanCancelled
	}
	return code, nil
}

// TakePhoto launches the native camera on iOS/Android and returns the captured photo's local path.
// Returns (nil, nil) if the user cancels without taking a photo.
func TakePhoto(ctx context.Context) ([]string, error) {
	return callMediaPickerWith(ctx, mygoNativeAdapter{p: mygo.Native(PluginID)}, "takePhoto")
}

// PickPhotoLibrary launches the native photo/video library picker (multi-select) on iOS/Android
// and returns the exported local file paths. Returns (nil, nil) if the user cancels.
func PickPhotoLibrary(ctx context.Context) ([]string, error) {
	return callMediaPickerWith(ctx, mygoNativeAdapter{p: mygo.Native(PluginID)}, "pickPhotoLibrary")
}

func callMediaPickerWith(ctx context.Context, native nativeTransport, method string) ([]string, error) {
	if native == nil || !native.Available() {
		return nil, ErrPickerUnavailable
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var resp mediaPickReply
	if err := native.Call(ctx, method, nil, &resp); err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			return nil, ErrPickerUnavailable
		}
		var nativeErr *mygo.NativeError
		if errors.As(err, &nativeErr) {
			switch strings.ToLower(strings.TrimSpace(nativeErr.Code)) {
			case "unavailable":
				return nil, ErrPickerUnavailable
			case "permissiondenied":
				return nil, ErrCameraPermissionDenied
			case "cancelled", "canceled":
				return nil, nil
			}
		}
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "cancelled") || strings.Contains(lower, "canceled") {
			return nil, nil
		}
		if strings.Contains(lower, "unavailable") {
			return nil, ErrPickerUnavailable
		}
		if strings.Contains(lower, "permission") && strings.Contains(lower, "denied") {
			return nil, ErrCameraPermissionDenied
		}
		return nil, err
	}
	if resp.Cancelled || len(resp.Paths) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(resp.Paths))
	for _, raw := range resp.Paths {
		if p := strings.TrimSpace(raw); p != "" {
			out = append(out, p)
		}
	}
	return out, nil
}

// Controller bridges model.AppAPI lifecycle and transfer events with native iOS/Android
// plugins while remaining a safe no-op on desktop platforms.
type Controller struct {
	api    model.AppAPI
	native nativeTransport

	mu              sync.Mutex
	fgRunning       bool
	closed          bool
	activeChannelID string
	cancel          context.CancelFunc
	done            chan struct{}
	unsubs          []func()
}

// Attach connects TailChat's AppAPI to the native mobilebridge plugin and app URL/resume hooks.
// On desktop builds where the native mobile plugin is unavailable, native calls are safely no-ops.
func Attach(ctx context.Context, api model.AppAPI) *Controller {
	return attachWith(ctx, api, mygoNativeAdapter{p: mygo.Native(PluginID)}, true)
}

func attachWith(ctx context.Context, api model.AppAPI, native nativeTransport, registerAppHooks bool) *Controller {
	loopCtx, cancel := context.WithCancel(ctx)
	c := &Controller{
		api:    api,
		native: native,
		cancel: cancel,
		done:   make(chan struct{}),
	}

	// Listen for push share events from Android ShareReceiverActivity or iOS plugin.
	if off := native.On("share", func(data []byte) {
		var payload SharePayload
		if err := json.Unmarshal(data, &payload); err != nil {
			log.Printf("mobilebridge: invalid share event: %v", err)
			return
		}
		go c.ingestPayload(loopCtx, payload)
	}); off != nil {
		c.unsubs = append(c.unsubs, off)
	}

	if registerAppHooks {
		if off := mygo.App.OnOpenURL(func(rawURL string) {
			if strings.HasPrefix(strings.ToLower(rawURL), FlushOutboxURL) {
				go c.FlushOutbox(loopCtx)
			}
		}); off != nil {
			c.unsubs = append(c.unsubs, off)
		}
		if off := mygo.App.OnDidBecomeActive(func() {
			go c.FlushOutbox(loopCtx)
		}); off != nil {
			c.unsubs = append(c.unsubs, off)
		}
	}

	ch, unsubEvents := api.Subscribe()
	c.unsubs = append(c.unsubs, unsubEvents)

	// Drain any shares queued before Go finished booting and heal placeholder device names
	// (e.g. "localhost" or "TailChat-android") via native OS APIs if needed.
	if native.Available() {
		go c.FlushOutbox(loopCtx)
		go c.syncPlaceholderDeviceName(loopCtx)
	}

	// Sync initial foreground transfer state.
	c.syncForegroundState(loopCtx)

	go func() {
		defer close(c.done)
		for {
			select {
			case <-loopCtx.Done():
				return
			case ev, ok := <-ch:
				if !ok {
					return
				}
				if ev.Type == model.EventTransferUpdated {
					c.syncForegroundState(loopCtx)
				}
			}
		}
	}()

	return c
}

// Close detaches listeners and stops any active foreground service notification.
func (c *Controller) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	wasFG := c.fgRunning
	c.fgRunning = false
	cancel := c.cancel
	unsubs := append([]func(){}, c.unsubs...)
	c.unsubs = nil
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	for _, off := range unsubs {
		if off != nil {
			off()
		}
	}
	<-c.done

	if wasFG && c.native.Available() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer stopCancel()
		_ = c.native.Call(stopCtx, "stopForeground", nil, nil)
		_ = c.native.Call(stopCtx, "setActiveTransfers", map[string]any{"active": false}, nil)
	}
}

// FlushOutbox asks the native plugin to drain pending items queued by the iOS Share Extension
// (App Group outbox/) or Android ShareReceiverActivity before Go was ready.
func (c *Controller) FlushOutbox(ctx context.Context) error {
	if !c.native.Available() {
		return nil
	}
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var items []SharePayload
	if err := c.native.Call(callCtx, "drainOutbox", nil, &items); err != nil {
		return err
	}
	for _, item := range items {
		c.ingestPayload(ctx, item)
	}
	return nil
}

// SetActiveChannel records the currently selected UI channel for share payload fallback routing.
func (c *Controller) SetActiveChannel(channelID string) {
	c.mu.Lock()
	c.activeChannelID = strings.TrimSpace(channelID)
	c.mu.Unlock()
}

func (c *Controller) activeChannel() string {
	c.mu.Lock()
	ch := c.activeChannelID
	c.mu.Unlock()
	return ch
}

func (c *Controller) resolveTargetChannel(payload SharePayload) string {
	if explicit := strings.TrimSpace(payload.ChannelID); explicit != "" {
		return explicit
	}
	active := c.activeChannel()
	if active == "" {
		return model.DefaultChannelID
	}
	channels, err := c.api.ListChannels()
	if err != nil {
		return model.DefaultChannelID
	}
	selfID := strings.TrimSpace(c.api.Identity().DeviceID)
	for _, ch := range channels {
		if ch.Deleted || ch.ChannelID != active {
			continue
		}
		if selfID == "" || ch.HasMember(selfID) {
			return ch.ChannelID
		}
	}
	return model.DefaultChannelID
}

func (c *Controller) ingestPayload(ctx context.Context, payload SharePayload) {
	channelID := c.resolveTargetChannel(payload)
	if text := strings.TrimSpace(payload.Text); text != "" {
		if _, err := c.api.SendTextInChannel(ctx, channelID, text); err != nil {
			log.Printf("mobilebridge: SendTextInChannel(%q) failed: %v", channelID, err)
		}
	}
	for _, f := range payload.Files {
		clean := strings.TrimSpace(f)
		if clean == "" {
			continue
		}
		if _, err := c.api.SendFileInChannel(ctx, channelID, clean); err != nil {
			log.Printf("mobilebridge: SendFileInChannel(%q, %q) failed: %v", channelID, clean, err)
		}
	}
}

func (c *Controller) syncForegroundState(ctx context.Context) {
	active := c.api.HasActiveTransfers()
	status := c.computeStatus()

	c.mu.Lock()
	wasRunning := c.fgRunning
	c.fgRunning = active
	c.mu.Unlock()

	if !c.native.Available() {
		return
	}

	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	if active != wasRunning {
		_ = c.native.Call(callCtx, "setActiveTransfers", map[string]any{"active": active}, nil)
	}

	switch {
	case active && !wasRunning:
		if err := c.native.Call(callCtx, "startForeground", status, nil); err != nil {
			log.Printf("mobilebridge: startForeground failed: %v", err)
		}
	case active && wasRunning:
		if err := c.native.Call(callCtx, "updateForeground", status, nil); err != nil {
			log.Printf("mobilebridge: updateForeground failed: %v", err)
		}
	case !active && wasRunning:
		if err := c.native.Call(callCtx, "stopForeground", nil, nil); err != nil {
			log.Printf("mobilebridge: stopForeground failed: %v", err)
		}
	}
}

func (c *Controller) computeStatus() ForegroundStatus {
	tasks, err := c.api.ListTransfers()
	if err != nil {
		return ForegroundStatus{Title: "TailChat", Detail: "Syncing files..."}
	}
	var activeCount int
	var bytesDone, bytesTotal int64
	for _, t := range tasks {
		if t.State == model.TransferRunning || t.State == model.TransferQueued {
			activeCount++
			bytesDone += t.BytesDone
			bytesTotal += t.BytesTotal
		}
	}
	pct := 0
	if bytesTotal > 0 {
		pct = int((bytesDone * 100) / bytesTotal)
		if pct > 100 {
			pct = 100
		}
	}
	detail := fmt.Sprintf("Transferring %d file(s) · %d%%", activeCount, pct)
	if activeCount == 0 {
		detail = "Idle"
	}
	return ForegroundStatus{
		Title:       "TailChat Transfer",
		Detail:      detail,
		ActiveCount: activeCount,
		ProgressPct: pct,
		BytesDone:   bytesDone,
		BytesTotal:  bytesTotal,
	}
}

// OutboxManifest is the JSON schema written by iOS ShareExtension into outbox/<uuid>/manifest.json.
type OutboxManifest struct {
	ID        string   `json:"id"`
	ChannelID string   `json:"channel_id,omitempty"`
	Text      string   `json:"text,omitempty"`
	Files     []string `json:"files,omitempty"` // Relative filenames inside outbox/<uuid>/
	CreatedAt int64    `json:"created_at"`
}

// DrainOutboxDir reads all queued subdirectories under outboxDir (each containing manifest.json),
// submits their text and files via api, and removes processed folders.
func DrainOutboxDir(ctx context.Context, outboxDir string, api model.AppAPI) (int, error) {
	entries, err := os.ReadDir(outboxDir)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}

	processed := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		itemDir := filepath.Join(outboxDir, entry.Name())
		manifestPath := filepath.Join(itemDir, "manifest.json")
		raw, err := os.ReadFile(manifestPath)
		if err != nil {
			continue
		}
		var m OutboxManifest
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		targetCh := model.NormalizeChannelID(m.ChannelID)
		var sendErr error
		if txt := strings.TrimSpace(m.Text); txt != "" {
			if _, err := api.SendTextInChannel(ctx, targetCh, txt); err != nil {
				sendErr = err
			}
		}
		for _, rel := range m.Files {
			cleanRel := filepath.Base(rel)
			if cleanRel == "" || cleanRel == "." || cleanRel == ".." {
				continue
			}
			fullPath := filepath.Join(itemDir, cleanRel)
			if _, err := api.SendFileInChannel(ctx, targetCh, fullPath); err != nil {
				sendErr = err
			}
		}
		if sendErr == nil {
			_ = os.RemoveAll(itemDir)
			processed++
		}
	}
	return processed, nil
}

func isPlaceholderMobileName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "localhost", "localhost.localdomain", "ip6-localhost", "127.0.0.1", "::1", "tailchat-ios", "tailchat-android":
		return true
	default:
		return false
	}
}

func (c *Controller) syncPlaceholderDeviceName(ctx context.Context) {
	if c.api == nil || c.native == nil || !c.native.Available() {
		return
	}
	cfg := c.api.Config()
	if !isPlaceholderMobileName(cfg.DeviceName) {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var modelName string
	if err := c.native.Call(callCtx, "getDeviceModel", nil, &modelName); err != nil {
		return
	}
	modelName = strings.TrimSpace(modelName)
	if isPlaceholderMobileName(modelName) {
		return
	}
	cfg = c.api.Config()
	if !isPlaceholderMobileName(cfg.DeviceName) {
		return
	}
	cfg.DeviceName = modelName
	if err := c.api.UpdateConfig(ctx, cfg); err != nil {
		log.Printf("mobilebridge: failed to apply detected device model %q: %v", modelName, err)
	}
}
