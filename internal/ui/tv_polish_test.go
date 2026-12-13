package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
)

// seedTVTextMessages fills the default channel with n peer text messages,
// enough to overflow the 960x540 timeline many times over.
func seedTVTextMessages(api *mockAppAPI, n int) {
	now := time.Now().UnixMilli()
	api.mu.Lock()
	defer api.mu.Unlock()
	api.messages = make([]model.Message, 0, n)
	for i := 0; i < n; i++ {
		api.messages = append(api.messages, model.Message{
			MsgID:          fmt.Sprintf("old-%03d", i),
			ChannelID:      model.DefaultChannelID,
			AuthorDeviceID: "dev-peer-002",
			AuthorName:     "iPhone",
			AuthorSeq:      uint64(i + 1),
			Kind:           model.MessageKindText,
			TextBody:       fmt.Sprintf("Old #%03d", i),
			CreatedAt:      now - int64(n-i)*1000,
		})
	}
}

// Sending from the TV must bring the timeline to the newest message even when
// the user had scrolled up through older messages before typing.
func TestTVSendScrollsTimelineToNewest(t *testing.T) {
	app, _, tester := newSeededTVTestApp(t, true, func(api *mockAppAPI) {
		seedTVTextMessages(api, 40)
	})

	// Enter content (newest), then walk up to the oldest messages.
	tvPress(tester, mygoui.KeyRight)
	for i := 0; i < 39; i++ {
		tvPress(tester, mygoui.KeyUp)
	}
	if got := app.tv.nav.FocusedKey(); got != "tv-msg-old-000" {
		t.Fatalf("expected focus on oldest message, got %q", got)
	}

	// Jump to the composer (as Down from the newest message would) and send.
	app.tv.nav.Focus(tvGroupContent, tvComposerKey)
	tester.Frame()
	tvPress(tester, mygoui.KeyEnter)
	app.tv.composerText = "TV newest line"
	tester.Frame()
	tvPress(tester, mygoui.KeyEnter)
	tester.Frame()
	tester.Frame()

	r, ok := tester.Find("TV newest line")
	if !ok {
		t.Fatalf("sent message not rendered; texts=%v", tester.Texts())
	}
	// The composer pill sits at the bottom (~y 470); the sent message must be
	// visible inside the timeline above it.
	if r.Y < 0 || r.Y+r.H > 470 {
		t.Fatalf("sent message not scrolled into view: rect=%+v", r)
	}
}

// OK on any text message copies its text and confirms with a toast; a Copy
// button sits right of the text, before Open Link for link-only messages.
func TestTVTextMessageOKCopiesText(t *testing.T) {
	tmpDir := t.TempDir()
	app, api, tester := newTVTestApp(t, true)
	seedTVRichTimeline(t, api, tmpDir)
	api.mu.Lock()
	api.messages = append(api.messages, model.Message{
		MsgID:          "msg-plain",
		ChannelID:      model.DefaultChannelID,
		AuthorDeviceID: "dev-peer-002",
		AuthorName:     "iPhone 17 Pro",
		AuthorSeq:      9,
		Kind:           model.MessageKindText,
		TextBody:       "晚上七点楼下见",
		CreatedAt:      time.Now().UnixMilli(),
	})
	api.mu.Unlock()
	app.state.RefreshAll()
	tester.Frame()

	var copied []string
	var openedURLs []string
	app.writeClipboardText = func(text string, concealed bool) error {
		copied = append(copied, text)
		return nil
	}
	app.openExternalURL = func(url string) error {
		openedURLs = append(openedURLs, url)
		return nil
	}

	// Plain text: OK on the card copies.
	app.tv.nav.Focus(tvGroupContent, "tv-msg-msg-plain")
	tester.Frame()
	tvPress(tester, mygoui.KeyEnter)
	if len(copied) != 1 || copied[0] != "晚上七点楼下见" {
		t.Fatalf("OK on text card must copy its text, got %v", copied)
	}
	if !tester.HasText("文本已复制到剪贴板") {
		t.Fatalf("expected copied toast, texts=%v", tester.Texts())
	}

	// Right from a plain text card lands on its Copy button.
	tvPress(tester, mygoui.KeyRight)
	if got := app.tv.nav.FocusedKey(); got != "tv-copy-msg-plain" {
		t.Fatalf("expected Copy button right of text, got %q", got)
	}
	tvPress(tester, mygoui.KeyEnter)
	if len(copied) != 2 {
		t.Fatalf("Copy button must copy, got %v", copied)
	}

	// Link-only text: OK copies too (no longer opens the link).
	app.tv.nav.Focus(tvGroupContent, "tv-msg-msg-link")
	tester.Frame()
	tvPress(tester, mygoui.KeyEnter)
	if len(copied) != 3 || copied[2] != "https://movie.douban.com/subject/36081094/" {
		t.Fatalf("OK on link card must copy the URL, got %v", copied)
	}
	if len(openedURLs) != 0 {
		t.Fatalf("OK on link card must not open the URL, got %v", openedURLs)
	}
	// Buttons: [Copy] [Open Link]; Open Link still opens.
	tvPress(tester, mygoui.KeyRight)
	if got := app.tv.nav.FocusedKey(); got != "tv-copy-msg-link" {
		t.Fatalf("expected Copy first on link message, got %q", got)
	}
	tvPress(tester, mygoui.KeyRight)
	if got := app.tv.nav.FocusedKey(); got != "tv-open-url-msg-link" {
		t.Fatalf("expected Open Link after Copy, got %q", got)
	}
	tvPress(tester, mygoui.KeyEnter)
	if len(openedURLs) != 1 {
		t.Fatalf("Open Link button must open the URL, got %v", openedURLs)
	}
}

func seedTVAPKMessage(api *mockAppAPI, localPath string) {
	api.mu.Lock()
	defer api.mu.Unlock()
	api.messages = append(api.messages[:0], model.Message{
		MsgID:          "msg-apk",
		ChannelID:      model.DefaultChannelID,
		AuthorDeviceID: "dev-peer-003",
		AuthorName:     "MacBook Air",
		AuthorSeq:      20,
		Kind:           model.MessageKindFile,
		BlobHash:       "blake3-apk1",
		CreatedAt:      time.Now().UnixMilli(),
		File: &model.FileBlob{
			BlobHash:  "blake3-apk1",
			FileName:  "TailChat-1.1.0.apk",
			FileSize:  40 * 1024 * 1024,
			MimeType:  "application/vnd.android.package-archive",
			LocalPath: localPath,
			Seeders:   []string{"dev-peer-003"},
		},
	})
}

// On Android, an APK the user chose to download launches the system installer
// as soon as the download completes.
func TestAPKAutoInstallsAfterUserDownload(t *testing.T) {
	tmpDir := t.TempDir()
	app, api, tester := newSeededTVTestApp(t, true, func(api *mockAppAPI) {
		seedTVAPKMessage(api, "")
	})

	var installed []string
	app.installAPK = func(_ context.Context, path string) (bool, error) {
		installed = append(installed, path)
		return false, nil
	}

	// Newest message is the APK; Right reaches its Download button.
	tvPress(tester, mygoui.KeyRight)
	tvPress(tester, mygoui.KeyRight)
	if got := app.tv.nav.FocusedKey(); got != "tv-dl-msg-apk" {
		t.Fatalf("expected Download button, got %q", got)
	}
	tvPress(tester, mygoui.KeyEnter)
	if len(installed) != 0 {
		t.Fatalf("must not install before the download completes, got %v", installed)
	}

	// Download completes.
	apkPath := filepath.Join(tmpDir, "TailChat-1.1.0.apk")
	if err := os.WriteFile(apkPath, []byte("fake-apk"), 0o644); err != nil {
		t.Fatal(err)
	}
	api.mu.Lock()
	api.messages[len(api.messages)-1].File.LocalPath = apkPath
	api.transfers["blake3-apk1"] = model.TransferTask{
		BlobHash: "blake3-apk1", Direction: model.TransferDownload,
		State: model.TransferDone, BytesDone: 100, BytesTotal: 100,
	}
	api.mu.Unlock()
	app.state.RefreshAll()
	tester.Frame()
	tester.Frame()

	if len(installed) != 1 || installed[0] != apkPath {
		t.Fatalf("expected one auto-install of %s, got %v", apkPath, installed)
	}
	// Further frames must not reinstall.
	tester.Frame()
	tester.Frame()
	if len(installed) != 1 {
		t.Fatalf("auto-install must fire once, got %v", installed)
	}

	// A downloaded APK shows an Install button that installs again.
	app.tv.nav.Focus(tvGroupContent, "tv-msg-msg-apk")
	tester.Frame()
	tvPress(tester, mygoui.KeyRight)
	if got := app.tv.nav.FocusedKey(); got != "tv-install-msg-apk" {
		t.Fatalf("expected Install button on downloaded APK, got %q", got)
	}
	tvPress(tester, mygoui.KeyEnter)
	if len(installed) != 2 {
		t.Fatalf("Install button must launch installer, got %v", installed)
	}
}

// The installer needs "install unknown apps": the native side opens that
// setting, and the UI tells the user to come back and install again.
func TestAPKInstallNeedsPermissionShowsHint(t *testing.T) {
	tmpDir := t.TempDir()
	apkPath := filepath.Join(tmpDir, "TailChat-1.1.0.apk")
	if err := os.WriteFile(apkPath, []byte("fake-apk"), 0o644); err != nil {
		t.Fatal(err)
	}
	app, _, tester := newSeededTVTestApp(t, true, func(api *mockAppAPI) {
		seedTVAPKMessage(api, apkPath)
	})

	opened := 0
	app.openLocalPath = func(string) error { opened++; return nil }
	app.installAPK = func(_ context.Context, path string) (bool, error) {
		return true, nil
	}

	// OK on a downloaded APK card installs instead of sharing the file.
	tvPress(tester, mygoui.KeyRight)
	if got := app.tv.nav.FocusedKey(); got != "tv-msg-msg-apk" {
		t.Fatalf("expected APK card focus, got %q", got)
	}
	tvPress(tester, mygoui.KeyEnter)
	if opened != 0 {
		t.Fatalf("APK must go to the installer, not openLocalPath")
	}
	if !tester.HasText("请允许 TailChat 安装未知应用，返回后再按一次「安装」") {
		t.Fatalf("expected permission hint toast, texts=%v", tester.Texts())
	}
}

// Without an installer (desktop), APKs open like any other file.
func TestAPKWithoutInstallerOpensFile(t *testing.T) {
	tmpDir := t.TempDir()
	apkPath := filepath.Join(tmpDir, "TailChat-1.1.0.apk")
	if err := os.WriteFile(apkPath, []byte("fake-apk"), 0o644); err != nil {
		t.Fatal(err)
	}
	app, _, tester := newSeededTVTestApp(t, true, func(api *mockAppAPI) {
		seedTVAPKMessage(api, apkPath)
	})
	app.installAPK = nil
	opened := 0
	app.openLocalPath = func(string) error { opened++; return nil }

	tvPress(tester, mygoui.KeyRight)
	tvPress(tester, mygoui.KeyEnter)
	if opened != 1 {
		t.Fatalf("without installer an APK opens like a file, opened=%d", opened)
	}
}

// The common path: user at the newest message presses Down to the composer
// and sends; the new message must be visible.
func TestTVSendFromBottomShowsNewest(t *testing.T) {
	app, _, tester := newSeededTVTestApp(t, true, func(api *mockAppAPI) {
		seedTVTextMessages(api, 40)
	})
	tvPress(tester, mygoui.KeyRight)
	tvPress(tester, mygoui.KeyDown)
	if got := app.tv.nav.FocusedKey(); got != tvComposerKey {
		t.Fatalf("expected composer, got %q", got)
	}
	tvPress(tester, mygoui.KeyEnter)
	// The TV IME covers the lower half and the window shrinks while typing.
	tester.SetSize(960, 250)
	tester.Frame()
	app.tv.composerText = "TV bottom line"
	tester.Frame()
	tvPress(tester, mygoui.KeyEnter)
	tester.SetSize(960, 540)
	tester.Frame()
	tester.Frame()
	r, ok := tester.Find("TV bottom line")
	if !ok || r.Y < 0 || r.Y+r.H > 470 {
		t.Fatalf("sent message not in view: ok=%v rect=%+v", ok, r)
	}
}

// Real TV: the IME bar shrinks the window while typing; the newest message
// must stay visible above the composer instead of sliding under it.
func TestTVComposerEditingKeepsNewestVisibleWhenIMEShrinksWindow(t *testing.T) {
	app, _, tester := newSeededTVTestApp(t, true, func(api *mockAppAPI) {
		seedTVTextMessages(api, 40)
	})
	tvPress(tester, mygoui.KeyRight)
	tvPress(tester, mygoui.KeyDown)
	tvPress(tester, mygoui.KeyEnter)
	if !app.tv.composerEditing {
		t.Fatalf("expected composer editing")
	}
	tester.SetSize(960, 400) // IME bar/keyboard shrinks the window
	tester.Frame()
	tester.Frame()
	r, ok := tester.Find("Old #039")
	if !ok {
		t.Fatalf("newest message missing")
	}
	comp, ok := tester.Find("发送消息到 # 默认频道…（按 OK 唤起输入法）")
	if !ok {
		t.Fatalf("composer placeholder missing; texts=%v", tester.Texts())
	}
	if r.Y+r.H > comp.Y {
		t.Fatalf("newest message slid under the composer: msg=%+v composer=%+v", r, comp)
	}
}

// Hint bar copy follows the section: Devices content must not talk about
// browsing messages or playing media.
func TestTVHintBarFollowsSection(t *testing.T) {
	app, _, tester := newSeededTVTestApp(t, true, func(api *mockAppAPI) {
		seedTVDevices(api)
	})
	app.tv.section = tvSectionDevices
	tester.Frame()
	tvPress(tester, mygoui.KeyRight)
	if tester.HasText("浏览消息") || tester.HasText("打开 / 播放") {
		t.Fatalf("Devices hint bar shows Messages hints: %v", tester.Texts())
	}
	if !tester.HasText("确认") {
		t.Fatalf("Devices hint bar should offer OK 确认: %v", tester.Texts())
	}

	app.tv.section = tvSectionMessages
	tester.Frame()
	tvPress(tester, mygoui.KeyLeft)
	tvPress(tester, mygoui.KeyRight)
	if !tester.HasText("浏览消息") {
		t.Fatalf("Messages hint bar should keep 浏览消息: %v", tester.Texts())
	}
}
