package ui

import (
	"context"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
	"tailchat/internal/updater"
	"tailchat/plugins/mobilebridge"
)

func newMobileTestApp(t *testing.T, style MobileStyle, dark bool) (*App, *mockAppAPI, *mygoui.Tester) {
	t.Helper()
	api := newMockAppAPI()
	if dark {
		api.config.Theme = model.ThemeDark
	} else {
		api.config.Theme = model.ThemeLight
	}
	state := NewState(api)
	state.RefreshAll()
	app := NewApp(state)
	app.SetMobileStyle(style)
	app.runAsync = func(fn func()) { fn() }

	tester := mygoui.NewTester(app.View, 402, 874)
	tester.SetInsets(59, 0, 34, 0)
	tester.Frame()
	return app, api, tester
}

func TestMobileV4SingleStreamIOSGlassAndAndroidFrosted(t *testing.T) {
	cases := []struct {
		name  string
		style MobileStyle
		dark  bool
	}{
		{"iOS_Glass_Light", MobileStyleIOSGlass, false},
		{"iOS_Glass_Dark", MobileStyleIOSGlass, true},
		{"Android_Frosted_Light", MobileStyleAndroidFrosted, false},
		{"Android_Frosted_Dark", MobileStyleAndroidFrosted, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, _, tester := newMobileTestApp(t, tc.style, tc.dark)

			// Main Transfer screen: pure TailChat brand pill, no clipboard button, no bottom tab bar,
			// no Scan QR button on main header, and no duplicate online label beside TailChat.
			if !tester.HasText("TailChat") {
				t.Fatalf("expected TailChat brand header on Transfer screen")
			}
			if tester.HasText("粘贴剪贴板") || tester.HasText("Paste Clipboard") {
				t.Fatalf("mobile UI must not render clipboard quick-send button")
			}
			if _, hasScan := tester.Find("扫码配对"); hasScan {
				t.Fatalf("main Transfer header must not show Scan QR button (QR pairing lives in Devices)")
			}
			if tester.HasText("在线") {
				t.Fatalf("main Transfer header must not duplicate online count next to TailChat (only badge on Devices icon)")
			}
			// Online count badge ("1") appears on the top-right Devices icon.
			if !tester.HasText("1") {
				t.Fatalf("expected live online count badge on top-right Devices icon")
			}

			// Navigate to Devices via top-right capsule -> returns via Back orb.
			if err := tester.Click("设备"); err != nil {
				t.Fatalf("click top-right Devices button: %v", err)
			}
			tester.Frame()
			if app.mobile.activeTab != mobileTabDevices {
				t.Fatalf("activeTab = %d, want %d", app.mobile.activeTab, mobileTabDevices)
			}
			if !tester.HasText("扫码配对") || !tester.HasText("出示二维码") {
				t.Fatalf("expected Scan QR and My QR actions on Devices screen")
			}

			if err := tester.Click("返回"); err != nil {
				t.Fatalf("click Back from Devices: %v", err)
			}
			tester.Frame()
			if app.mobile.activeTab != mobileTabTransfer {
				t.Fatalf("activeTab = %d, want %d after Back", app.mobile.activeTab, mobileTabTransfer)
			}

			// Navigate to Settings via top-right capsule -> verify redesigned UI & no language switcher.
			if err := tester.Click("设置"); err != nil {
				t.Fatalf("click top-right Settings button: %v", err)
			}
			tester.Frame()
			if app.mobile.activeTab != mobileTabSettings {
				t.Fatalf("activeTab = %d, want %d", app.mobile.activeTab, mobileTabSettings)
			}
			if tester.HasText("关闭窗口时最小化到系统托盘") {
				t.Fatalf("desktop-only tray setting must not appear on mobile Settings screen")
			}
			if tc.style == MobileStyleIOSGlass && tester.HasText("检查更新") {
				t.Fatalf("iOS Settings must not expose external update checks")
			}
			if tc.style == MobileStyleAndroidFrosted && !tester.HasText("检查更新") {
				t.Fatalf("Android Settings should expose in-app Check for Updates control")
			}
			if tester.HasText("界面语言") || tester.HasText("语言") || tester.HasText("Language") {
				t.Fatalf("mobile Settings must not expose a manual language switcher")
			}
			if !tester.HasText("TailChat") || !tester.HasText("局域网优先直连") {
				t.Fatalf("expected redesigned TailChat hero and network controls on Settings screen")
			}

			// Switch appearance tile inside Settings.
			targetLabel := "深色"
			wantTheme := model.ThemeDark
			if tc.dark {
				targetLabel = "浅色"
				wantTheme = model.ThemeLight
			}
			if err := tester.Click(targetLabel); err != nil {
				t.Fatalf("click %s theme tile: %v", targetLabel, err)
			}
			tester.Frame()
			if got := app.state.Config().Theme; got != wantTheme {
				t.Fatalf("theme = %q, want %q after clicking %s tile", got, wantTheme, targetLabel)
			}

			if err := tester.Click("返回"); err != nil {
				t.Fatalf("click Back from Settings: %v", err)
			}
			tester.Frame()
			if app.mobile.activeTab != mobileTabTransfer {
				t.Fatalf("activeTab = %d, want %d after Back from Settings", app.mobile.activeTab, mobileTabTransfer)
			}
		})
	}
}

func TestMobileQRScanSuccessAndFallback(t *testing.T) {
	t.Run("native_scan_success_joins_code", func(t *testing.T) {
		app, api, tester := newMobileTestApp(t, MobileStyleIOSGlass, false)
		app.scanQRCode = func(ctx context.Context) (string, error) {
			return "tailchat-pair://scanned-from-camera", nil
		}

		app.startMobileQRScan()
		tester.Frame()

		api.mu.Lock()
		joined := append([]string(nil), api.joinedCodes...)
		api.mu.Unlock()
		if len(joined) != 1 || joined[0] != "tailchat-pair://scanned-from-camera" {
			t.Fatalf("expected scanned pairing code to be joined, got %v", joined)
		}
	})

	t.Run("scanner_unavailable_falls_back_to_paste_sheet", func(t *testing.T) {
		app, _, tester := newMobileTestApp(t, MobileStyleAndroidFrosted, false)
		app.scanQRCode = func(ctx context.Context) (string, error) {
			return "", mobilebridge.ErrScannerUnavailable
		}

		app.startMobileQRScan()
		tester.Frame()

		if !app.mobile.qrSheetOpen || app.mobile.qrSheetTab != 1 {
			t.Fatalf("expected fallback to QR sheet paste tab (open=%v, tab=%d)", app.mobile.qrSheetOpen, app.mobile.qrSheetTab)
		}
	})
}

func TestMobileLongUnbrokenTokenWrapsInsideViewport(t *testing.T) {
	app, api, tester := newMobileTestApp(t, MobileStyleIOSGlass, false)
	longToken := "tailchat-pair://" + strings.Repeat("eyJ2IjoxLCJub2RlIjoiZ21hYyJ9", 10)
	_, err := api.SendText(context.Background(), longToken)
	if err != nil {
		t.Fatalf("SendText: %v", err)
	}
	app.state.RefreshAll()
	tester.Frame()

	rect, ok := tester.Find(longToken)
	if !ok {
		t.Fatalf("expected long token bubble to render on mobile Transfer screen")
	}
	if rect.W <= 0 || rect.W > 360 {
		t.Fatalf("long unbroken token overflowed mobile bubble width: %.1f", rect.W)
	}
	if rect.H < 40 {
		t.Fatalf("expected long unbroken token to wrap into multiple lines, height=%.1f", rect.H)
	}
}

func TestMobileAutoLocaleFallbackEnglish(t *testing.T) {
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "")
	t.Setenv("LANGUAGE", "")
	origPlatform := platformLocaleDetector
	platformLocaleDetector = func() string { return "" }
	t.Cleanup(func() {
		platformLocaleDetector = origPlatform
		SetRuntimeSystemLocale("")
	})

	SetRuntimeSystemLocale("zh-Hans-CN")
	if got := ResolveLocale(model.LanguageAuto); got != LocaleZH {
		t.Fatalf("zh-Hans-CN resolved to %q, want %q", got, LocaleZH)
	}

	SetRuntimeSystemLocale("ja-JP")
	if got := ResolveLocale(model.LanguageAuto); got != LocaleEN {
		t.Fatalf("ja-JP should fall back to English, got %q", got)
	}

	SetRuntimeSystemLocale("")
	if got := ResolveLocale(model.LanguageAuto); got != LocaleEN {
		t.Fatalf("empty system locale should fall back to English, got %q", got)
	}
}

func TestMobileKeyboardDismissClearsComposerFocus(t *testing.T) {
	app, _, tester := newMobileTestApp(t, MobileStyleIOSGlass, true)

	// Focus the bottom composer and open the software keyboard (bottom inset > 120).
	if err := tester.Click("输入消息"); err != nil {
		t.Fatalf("focus mobile composer: %v", err)
	}
	tester.SetInsets(59, 0, 336, 0)
	tester.Frame()
	if app.mobile.focusedField != "composer" {
		t.Fatalf("focusedField = %q, want %q while keyboard open", app.mobile.focusedField, "composer")
	}

	// Simulate iOS keyboardWillHide dropping bottom inset back to home indicator (34pt).
	tester.SetInsets(59, 0, 34, 0)
	tester.Frame()
	if app.mobile.focusedField != "" {
		t.Fatalf("focusedField = %q, want empty after keyboard hides so iOS does not reopen keyboard", app.mobile.focusedField)
	}
}

func TestMobileSwipeBackGestureReturnsToTransfer(t *testing.T) {
	app, _, tester := newMobileTestApp(t, MobileStyleIOSGlass, true)

	// Open Devices screen via top-right capsule.
	if err := tester.Click("设备"); err != nil {
		t.Fatalf("open Devices: %v", err)
	}
	tester.Frame()
	if app.mobile.activeTab != mobileTabDevices {
		t.Fatalf("activeTab = %d, want %d", app.mobile.activeTab, mobileTabDevices)
	}

	// Drag horizontally right past the 28% threshold and release to trigger spring swipe-back.
	tester.Press(24, 420)
	tester.Frame()
	tester.Move(90, 420)
	tester.Frame()
	tester.Move(220, 420)
	tester.Frame()
	tester.Release(220, 420)
	for range 8 {
		tester.Advance(100 * time.Millisecond)
		tester.Frame()
	}

	if app.mobile.activeTab != mobileTabTransfer {
		t.Fatalf("expected rightward swipe-back to return to Transfer tab, got activeTab=%d (offset=%.1f)", app.mobile.activeTab, app.mobile.swipeBackOffset.X)
	}
}

func TestMobileSettingsDeviceNameEditAndLinks(t *testing.T) {
	app, api, tester := newMobileTestApp(t, MobileStyleIOSGlass, true)
	var openedURLs []string
	app.openExternalURL = func(raw string) error {
		openedURLs = append(openedURLs, raw)
		return nil
	}

	if err := tester.Click("设置"); err != nil {
		t.Fatalf("open Settings: %v", err)
	}
	tester.Frame()

	// Rename device inline inside Hero card.
	if err := tester.Click("修改设备名称"); err != nil {
		t.Fatalf("click Rename Device button: %v", err)
	}
	tester.Frame()
	if !app.mobile.editingDeviceName {
		t.Fatalf("expected inline device name editor to open")
	}
	app.settingsDraft.DeviceName = "My iPhone 17 Pro"
	tester.Frame()
	if err := tester.Click("保存"); err != nil {
		t.Fatalf("click Save device name: %v", err)
	}
	tester.Frame()

	api.mu.Lock()
	gotCfgName := api.config.DeviceName
	api.mu.Unlock()
	if gotCfgName != "My iPhone 17 Pro" {
		t.Fatalf("saved DeviceName = %q, want %q", gotCfgName, "My iPhone 17 Pro")
	}
	if app.mobile.editingDeviceName {
		t.Fatalf("expected inline device name editor to collapse after save")
	}

	// Verify Homepage, GitHub Repo, and GitHub Issues links all open the expected URLs.
	for _, label := range []string{"项目主页", "GitHub 仓库", "问题反馈"} {
		if err := tester.Click(label); err != nil {
			t.Fatalf("click %s link: %v", label, err)
		}
		tester.Frame()
	}
	wantURLs := []string{
		"https://tailchat.1team.top",
		"https://github.com/jae-jae/tailchat",
		"https://github.com/jae-jae/tailchat/issues",
	}
	if len(openedURLs) != len(wantURLs) {
		t.Fatalf("openedURLs = %v, want %v", openedURLs, wantURLs)
	}
	for i := range wantURLs {
		if openedURLs[i] != wantURLs[i] {
			t.Fatalf("openedURLs[%d] = %q, want %q", i, openedURLs[i], wantURLs[i])
		}
	}
}

func TestMobileUpdateUIAndroidOnlyAndHiddenOnIOS(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{
			"tag_name": "v9.9.9",
			"html_url": "https://github.com/jae-jae/tailchat/releases/tag/v9.9.9",
			"assets": [
				{"name": "tailchat-9.9.9.apk", "browser_download_url": "https://example.invalid/tailchat-9.9.9.apk", "size": 1024}
			]
		}`)
	}))
	defer srv.Close()

	makeMgr := func() *updater.Manager {
		mgr := updater.NewManager(updater.Options{
			Repo:       "jae-jae/tailchat",
			APIBase:    srv.URL,
			Platform:   "android",
			HTTPClient: srv.Client(),
			InstallAPK: func(context.Context, string) (bool, error) { return false, nil },
		})
		if _, err := mgr.Check(context.Background(), true); err != nil {
			t.Fatalf("updater Check: %v", err)
		}
		return mgr
	}

	// 1. Android renders both the Transfer top update banner and the Settings update card.
	androidApp, _, androidTester := newMobileTestApp(t, MobileStyleAndroidFrosted, false)
	androidApp.state.SetUpdater(makeMgr())
	androidTester.Frame()
	if !androidTester.HasText("发现新版本 v9.9.9") {
		t.Fatalf("expected Android Transfer screen to show update banner")
	}
	androidApp.mobile.activeTab = mobileTabSettings
	androidTester.Frame()
	if !androidTester.HasText("应用更新") || !androidTester.HasText("立即更新") {
		t.Fatalf("expected Android Settings screen to show Software Update card and Update button")
	}

	// 2. iOS must NEVER render the update banner or Settings update card.
	iosApp, _, iosTester := newMobileTestApp(t, MobileStyleIOSGlass, false)
	iosApp.state.SetUpdater(makeMgr())
	iosTester.Frame()
	if iosTester.HasText("发现新版本 v9.9.9") {
		t.Fatalf("iOS Transfer screen must NOT show external update banner")
	}
	iosApp.mobile.activeTab = mobileTabSettings
	iosTester.Frame()
	if iosTester.HasText("应用更新") {
		t.Fatalf("iOS Settings screen must NOT show external update card")
	}
	if iosTester.HasText("AI 集成") || androidTester.HasText("AI 集成") {
		t.Fatalf("mobile Settings screens must NOT show desktop-only AI integration")
	}
}

func TestMobileRenderAuditSnapshotsOptional(t *testing.T) {
	outDir := os.Getenv("TAILCHAT_MOBILE_SHOTS_DIR")
	if outDir == "" {
		t.Skip("set TAILCHAT_MOBILE_SHOTS_DIR to dump real 2x mobile renders")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	shots := []struct {
		name  string
		style MobileStyle
		dark  bool
		tab   int
		sheet bool
	}{
		{"v4-ios-dark-transfer.png", MobileStyleIOSGlass, true, mobileTabTransfer, false},
		{"v4-ios-light-transfer.png", MobileStyleIOSGlass, false, mobileTabTransfer, false},
		{"v4-ios-light-devices.png", MobileStyleIOSGlass, false, mobileTabDevices, false},
		{"v4-ios-dark-settings.png", MobileStyleIOSGlass, true, mobileTabSettings, false},
		{"v4-android-dark-transfer.png", MobileStyleAndroidFrosted, true, mobileTabTransfer, false},
	}

	for _, sc := range shots {
		app, _, tester := newMobileTestApp(t, sc.style, sc.dark)
		tester.SetScale(2)
		app.mobile.activeTab = sc.tab
		if sc.sheet {
			app.openMobileQRSheet(0)
			tester.Frame()
			tester.Frame()
			tester.Advance(600 * time.Millisecond)
		}
		tester.Frame()
		img := tester.Image()
		f, err := os.Create(filepath.Join(outDir, sc.name))
		if err != nil {
			t.Fatalf("create %s: %v", sc.name, err)
		}
		if err := png.Encode(f, img); err != nil {
			f.Close()
			t.Fatalf("encode %s: %v", sc.name, err)
		}
		f.Close()
	}
}
