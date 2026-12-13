package ui

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
)

// OWNER: track tv-main.

func tvWriteTestPNG(t *testing.T, dir, name string, w, h int, c1, c2 color.RGBA) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			tx := float32(x) / float32(max(1, w-1))
			ty := float32(y) / float32(max(1, h-1))
			mix := (tx + ty) * 0.5
			r := uint8(float32(c1.R)*(1-mix) + float32(c2.R)*mix)
			g := uint8(float32(c1.G)*(1-mix) + float32(c2.G)*mix)
			b := uint8(float32(c1.B)*(1-mix) + float32(c2.B)*mix)
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create test png: %v", err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatalf("encode test png: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close test png: %v", err)
	}
	return path
}

func seedTVRichTimeline(t *testing.T, api *mockAppAPI, tmpDir string) (img1Path, img2Path, vidPath string) {
	t.Helper()
	now := time.Now().UnixMilli()
	img1Path = tvWriteTestPNG(t, tmpDir, "sunset.png", 320, 180, color.RGBA{30, 58, 138, 255}, color.RGBA{14, 165, 233, 255})
	img2Path = tvWriteTestPNG(t, tmpDir, "trip.png", 320, 240, color.RGBA{124, 45, 18, 255}, color.RGBA{249, 115, 22, 255})
	vidPath = filepath.Join(tmpDir, "beach.mp4")
	if err := os.WriteFile(vidPath, []byte("fake-mp4"), 0o644); err != nil {
		t.Fatalf("write fake video: %v", err)
	}

	api.mu.Lock()
	api.devices = append(api.devices,
		model.Device{DeviceID: "dev-peer-003", Name: "MacBook Air", Platform: "macos"},
		model.Device{DeviceID: "dev-peer-004", Name: "Pixel 10", Platform: "android"},
	)
	api.peers = append(api.peers, model.PeerConnStatus{
		DeviceID:  "dev-peer-003",
		Connected: true,
		PathKind:  model.ConnPathLAN,
		UpdatedAt: now,
	})
	api.channels[0].Members = []string{"dev-self-001", "dev-peer-002", "dev-peer-003"}
	api.messages = []model.Message{
		{
			MsgID:          "msg-link",
			ChannelID:      model.DefaultChannelID,
			AuthorDeviceID: "dev-peer-002",
			AuthorName:     "iPhone 17 Pro",
			AuthorSeq:      1,
			Kind:           model.MessageKindText,
			TextBody:       "https://movie.douban.com/subject/36081094/",
			CreatedAt:      now - 90_000,
		},
		{
			MsgID:          "msg-vid",
			ChannelID:      model.DefaultChannelID,
			AuthorDeviceID: "dev-peer-002",
			AuthorName:     "iPhone 17 Pro",
			AuthorSeq:      2,
			Kind:           model.MessageKindFile,
			BlobHash:       "blake3-vid1",
			CreatedAt:      now - 60_000,
			File: &model.FileBlob{
				BlobHash:  "blake3-vid1",
				FileName:  "海边日落.mp4",
				FileSize:  186 * 1024 * 1024,
				MimeType:  "video/mp4",
				LocalPath: vidPath,
			},
		},
		{
			MsgID:          "msg-img-1",
			ChannelID:      model.DefaultChannelID,
			AuthorDeviceID: "dev-peer-003",
			AuthorName:     "MacBook Air",
			AuthorSeq:      3,
			Kind:           model.MessageKindFile,
			BlobHash:       "blake3-img1",
			CreatedAt:      now - 40_000,
			File: &model.FileBlob{
				BlobHash:  "blake3-img1",
				FileName:  "旅行相册_01.png",
				FileSize:  3 * 1024 * 1024,
				MimeType:  "image/png",
				LocalPath: img1Path,
			},
		},
		{
			MsgID:          "msg-img-2",
			ChannelID:      model.DefaultChannelID,
			AuthorDeviceID: "dev-peer-003",
			AuthorName:     "MacBook Air",
			AuthorSeq:      4,
			Kind:           model.MessageKindFile,
			BlobHash:       "blake3-img2",
			CreatedAt:      now - 20_000,
			File: &model.FileBlob{
				BlobHash:  "blake3-img2",
				FileName:  "旅行相册_02.png",
				FileSize:  4 * 1024 * 1024,
				MimeType:  "image/png",
				LocalPath: img2Path,
			},
		},
		{
			MsgID:          "msg-remote-dl",
			ChannelID:      model.DefaultChannelID,
			AuthorDeviceID: "dev-peer-003",
			AuthorName:     "MacBook Air",
			AuthorSeq:      5,
			Kind:           model.MessageKindFile,
			BlobHash:       "blake3-dl1",
			CreatedAt:      now - 10_000,
			File: &model.FileBlob{
				BlobHash: "blake3-dl1",
				FileName: "会议纪要.pdf",
				FileSize: 12 * 1024 * 1024,
				MimeType: "application/pdf",
				Seeders:  []string{"dev-peer-003"},
			},
		},
	}
	api.transfers["blake3-dl1"] = model.TransferTask{
		BlobHash:   "blake3-dl1",
		State:      model.TransferRunning,
		BytesDone:  62,
		BytesTotal: 100,
	}
	api.mu.Unlock()
	return img1Path, img2Path, vidPath
}

func newSeededTVTestApp(t *testing.T, dark bool, seed func(api *mockAppAPI)) (*App, *mockAppAPI, *mygoui.Tester) {
	t.Helper()
	api := newMockAppAPI()
	if dark {
		api.config.Theme = model.ThemeDark
	} else {
		api.config.Theme = model.ThemeLight
	}
	if seed != nil {
		seed(api)
	}
	state := NewState(api)
	state.RefreshAll()
	app := NewApp(state)
	app.SetMobileStyle(MobileStyleAndroidTV)
	app.runAsync = func(fn func()) { fn() }

	tester := mygoui.NewTester(app.View, 960, 540)
	tester.Frame()
	return app, api, tester
}

func TestTVTimelineNavigationActionsAndComposer(t *testing.T) {
	tmpDir := t.TempDir()
	app, _, tester := newSeededTVTestApp(t, true, func(api *mockAppAPI) {
		seedTVRichTimeline(t, api, tmpDir)
	})

	var openedPaths []string
	var openedURLs []string
	app.openLocalPath = func(path string) error {
		openedPaths = append(openedPaths, path)
		return nil
	}
	app.openExternalURL = func(url string) error {
		openedURLs = append(openedURLs, url)
		return nil
	}

	// Allow async thumbnail decode in MediaCache to complete.
	time.Sleep(80 * time.Millisecond)
	tester.Frame()

	// Enter content from rail: prefers newest message (msg-remote-dl).
	tvPress(tester, mygoui.KeyRight)
	if app.tv.nav.Zone() != tvGroupContent || app.tv.nav.FocusedKey() != "tv-msg-msg-remote-dl" {
		t.Fatalf("expected newest message focus, got zone=%v key=%q", app.tv.nav.Zone(), app.tv.nav.FocusedKey())
	}

	// Move Right to action button ("Pause" for running transfer), then Left back to card, Left again to rail.
	tvPress(tester, mygoui.KeyRight)
	if got := app.tv.nav.FocusedKey(); got != "tv-pause-msg-remote-dl" {
		t.Fatalf("expected Pause button focus, got %q", got)
	}
	tvPress(tester, mygoui.KeyRight)
	if got := app.tv.nav.FocusedKey(); got != "tv-cancel-msg-remote-dl" {
		t.Fatalf("expected Cancel button focus, got %q", got)
	}
	tvPress(tester, mygoui.KeyLeft)
	tvPress(tester, mygoui.KeyLeft)
	if got := app.tv.nav.FocusedKey(); got != "tv-msg-msg-remote-dl" {
		t.Fatalf("expected back on card, got %q", got)
	}

	// Down from newest message goes to composer.
	tvPress(tester, mygoui.KeyDown)
	if got := app.tv.nav.FocusedKey(); got != tvComposerKey {
		t.Fatalf("expected composer focus, got %q", got)
	}

	// OK on composer enters editing; Back leaves editing without sending.
	tvPress(tester, mygoui.KeyEnter)
	if !app.tv.composerEditing {
		t.Fatalf("expected composerEditing=true after OK on composer")
	}
	tvShot(t, tester, "main-dark-composer-editing")

	tester.Type("草稿不发送")
	tester.Frame()
	tvPress(tester, mygoui.KeyBack)
	if app.tv.composerEditing {
		t.Fatalf("expected composerEditing=false after Back")
	}
	if app.tv.composerText != "草稿不发送" {
		t.Fatalf("Back must preserve draft without sending, got %q", app.tv.composerText)
	}

	// Re-enter editing, clear & type, Enter sends and leaves editing.
	tvPress(tester, mygoui.KeyEnter)
	if !app.tv.composerEditing {
		t.Fatalf("expected composerEditing=true")
	}
	app.tv.composerText = "电视端你好"
	tester.Frame()
	tvPress(tester, mygoui.KeyEnter)
	if app.tv.composerEditing {
		t.Fatalf("Enter must exit composer editing")
	}
	if app.tv.composerText != "" {
		t.Fatalf("composerText must be cleared after send, got %q", app.tv.composerText)
	}
	snap := app.state.Snapshot()
	foundSent := false
	for _, m := range snap.Messages {
		if m.TextBody == "电视端你好" {
			foundSent = true
			break
		}
	}
	if !foundSent {
		t.Fatalf("expected sent message in state")
	}

	// Navigate up to video message and capture screenshot with content focus.
	app.tv.nav.Focus(tvGroupContent, "tv-msg-msg-vid")
	tester.Frame()
	tvShot(t, tester, "main-dark-content-focus")

	// OK on Play button of local video opens system player (openLocalPath).
	tvPress(tester, mygoui.KeyRight)
	if got := app.tv.nav.FocusedKey(); got != "tv-play-msg-vid" {
		t.Fatalf("expected tv-play-msg-vid, got %q", got)
	}
	tvPress(tester, mygoui.KeyEnter)
	if len(openedPaths) != 1 {
		t.Fatalf("expected openLocalPath called once for video, got %v", openedPaths)
	}

	// Open Link (after Copy) on a link-only text message opens the URL.
	app.tv.nav.Focus(tvGroupContent, "tv-open-url-msg-link")
	tester.Frame()
	tvPress(tester, mygoui.KeyEnter)
	if len(openedURLs) != 1 || openedURLs[0] != "https://movie.douban.com/subject/36081094/" {
		t.Fatalf("expected external URL opened, got %v", openedURLs)
	}

	// Left twice (Copy, then the card) and once more returns to rail.
	tvPress(tester, mygoui.KeyLeft)
	tvPress(tester, mygoui.KeyLeft)
	tvPress(tester, mygoui.KeyLeft)
	if app.tv.nav.Zone() != tvGroupRail {
		t.Fatalf("Left from content card must return to rail, got zone=%v", app.tv.nav.Zone())
	}
}

func TestTVViewerOpenStepActionBarAndRestoreFocus(t *testing.T) {
	tmpDir := t.TempDir()
	app, api, tester := newTVTestApp(t, true)
	seedTVRichTimeline(t, api, tmpDir)

	var openedPaths []string
	app.openLocalPath = func(path string) error {
		openedPaths = append(openedPaths, path)
		return nil
	}

	app.state.RefreshAll()
	tester.Frame()
	time.Sleep(80 * time.Millisecond)
	tester.Frame()

	// Focus image message 1 and press OK -> opens viewer.
	app.tv.nav.Focus(tvGroupContent, "tv-msg-msg-img-1")
	tester.Frame()
	tvPress(tester, mygoui.KeyEnter)

	if !app.tv.viewerOpen {
		t.Fatalf("OK on image message must open viewer")
	}
	if app.tv.nav.Zone() != tvGroupOverlay {
		t.Fatalf("viewer must trap focus in tvGroupOverlay, got %v", app.tv.nav.Zone())
	}
	if !tester.HasText("2 / 3") {
		t.Fatalf("expected viewer index 2 / 3 (vid, img1, img2), texts=%v", tester.Texts())
	}
	tvShot(t, tester, "main-viewer")

	// Right steps to img2 ("3 / 3").
	tvPress(tester, mygoui.KeyRight)
	if !tester.HasText("3 / 3") {
		t.Fatalf("expected viewer index 3 / 3 after Right, texts=%v", tester.Texts())
	}

	// Left twice steps back to video ("1 / 3").
	tvPress(tester, mygoui.KeyLeft)
	tvPress(tester, mygoui.KeyLeft)
	if !tester.HasText("1 / 3") {
		t.Fatalf("expected viewer index 1 / 3 after Left x2, texts=%v", tester.Texts())
	}

	// OK on video inside viewer opens system player.
	tvPress(tester, mygoui.KeyEnter)
	if len(openedPaths) != 1 {
		t.Fatalf("expected OK on local video in viewer to call openLocalPath, got %v", openedPaths)
	}

	// Step back to image and press Down to reveal action bar.
	tvPress(tester, mygoui.KeyRight)
	tvPress(tester, mygoui.KeyDown)
	if !tester.HasText("幻灯片") || !tester.HasText("详情") {
		t.Fatalf("expected viewer action bar after Down, texts=%v", tester.Texts())
	}
	tvShot(t, tester, "main-viewer-actions")

	// Right inside action bar moves between overlay buttons without leaking out of overlay.
	tvPress(tester, mygoui.KeyRight)
	if app.tv.nav.Zone() != tvGroupOverlay {
		t.Fatalf("focus escaped overlay: %v", app.tv.nav.Zone())
	}

	// Up hides action bar.
	tvPress(tester, mygoui.KeyUp)
	if tester.HasText("幻灯片") {
		t.Fatalf("Up must hide viewer action bar")
	}

	// Back closes viewer and restores focus to the timeline card.
	tvPress(tester, mygoui.KeyBack)
	if app.tv.viewerOpen {
		t.Fatalf("Back must close viewer")
	}
	if app.tv.nav.Zone() != tvGroupContent || app.tv.nav.FocusedKey() != "tv-msg-msg-img-1" {
		t.Fatalf("viewer Back must restore focus to card: zone=%v key=%q", app.tv.nav.Zone(), app.tv.nav.FocusedKey())
	}
}

func TestTVTimelineLightContentAnd200Cap(t *testing.T) {
	tmpDir := t.TempDir()
	app, api, tester := newTVTestApp(t, false)
	seedTVRichTimeline(t, api, tmpDir)
	app.state.RefreshAll()
	tester.Frame()
	time.Sleep(80 * time.Millisecond)
	tester.Frame()

	tvPress(tester, mygoui.KeyRight)
	tvShot(t, tester, "main-light-content-focus")

	// Seed 220 messages and verify at most 200 are rendered (oldest 20 omitted, newest present).
	now := time.Now().UnixMilli()
	api.mu.Lock()
	api.messages = make([]model.Message, 0, 220)
	for i := 0; i < 220; i++ {
		api.messages = append(api.messages, model.Message{
			MsgID:          fmt.Sprintf("cap-%03d", i),
			ChannelID:      model.DefaultChannelID,
			AuthorDeviceID: "dev-peer-002",
			AuthorName:     "iPhone",
			AuthorSeq:      uint64(i + 1),
			Kind:           model.MessageKindText,
			TextBody:       fmt.Sprintf("Msg #%03d", i),
			CreatedAt:      now + int64(i)*1000,
		})
	}
	api.mu.Unlock()
	app.state.RefreshAll()
	tester.Frame()

	if tester.HasText("Msg #000") || tester.HasText("Msg #019") {
		t.Fatalf("expected oldest 20 messages to be trimmed when > 200")
	}
	if !tester.HasText("Msg #020") || !tester.HasText("Msg #219") {
		t.Fatalf("expected newest 200 messages (20..219) to render")
	}
}
