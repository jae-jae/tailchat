package ui

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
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

func TestMobileIOSGlassAndAndroidFrostedModes(t *testing.T) {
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

			// Transfer tab renders cleanly with no desktop clipboard quick-send button.
			if !tester.HasText("TailChat") {
				t.Fatalf("expected TailChat brand header on Transfer tab")
			}
			if tester.HasText("粘贴剪贴板") || tester.HasText("Paste Clipboard") {
				t.Fatalf("mobile UI must not render clipboard quick-send button")
			}

			// Switch through all 3 tabs: Devices -> Settings -> Transfer.
			if err := tester.Click("设备"); err != nil {
				t.Fatalf("click Devices tab: %v", err)
			}
			tester.Frame()
			if app.mobile.activeTab != mobileTabDevices {
				t.Fatalf("activeTab = %d, want %d", app.mobile.activeTab, mobileTabDevices)
			}
			if !tester.HasText("扫码配对") {
				t.Fatalf("expected Scan QR button on Devices tab")
			}

			if err := tester.Click("设置"); err != nil {
				t.Fatalf("click Settings tab: %v", err)
			}
			tester.Frame()
			if app.mobile.activeTab != mobileTabSettings {
				t.Fatalf("activeTab = %d, want %d", app.mobile.activeTab, mobileTabSettings)
			}
			// Desktop-only controls and manual language switcher must stay hidden on mobile.
			if tester.HasText("关闭窗口时最小化到系统托盘") || tester.HasText("检查更新") {
				t.Fatalf("desktop-only settings must not appear on mobile Settings tab")
			}
			if tester.HasText("界面语言") || tester.HasText("语言") || tester.HasText("Language") {
				t.Fatalf("mobile Settings must not expose a manual language switcher")
			}
			if !tester.HasText("TailChat") || !tester.HasText("局域网优先直连") {
				t.Fatalf("expected redesigned TailChat hero and network controls on mobile Settings tab")
			}

			if err := tester.Click("传输"); err != nil {
				t.Fatalf("click Transfer tab: %v", err)
			}
			tester.Frame()
			if app.mobile.activeTab != mobileTabTransfer {
				t.Fatalf("activeTab = %d, want %d", app.mobile.activeTab, mobileTabTransfer)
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
		t.Fatalf("expected long token bubble to render on mobile Transfer tab")
	}
	if rect.W <= 0 || rect.W > 360 {
		t.Fatalf("long unbroken token overflowed mobile bubble width: %.1f", rect.W)
	}
	if rect.H < 40 {
		t.Fatalf("expected long unbroken token to wrap into multiple lines, height=%.1f", rect.H)
	}
}

func TestMobileNativeTabsModeAndRedesignedSettings(t *testing.T) {
	api := newMockAppAPI()
	api.config.Theme = model.ThemeLight
	state := NewState(api)
	state.RefreshAll()
	app := NewApp(state)
	app.SetMobileStyle(MobileStyleIOSGlass)
	app.SetNativeTabs(true)
	app.runAsync = func(fn func()) { fn() }

	// Tab 0: Transfer (native Large Title top inset = 114, native Liquid Glass UITabBar bottom inset = 83).
	app.SetActiveMobileTab(mobileTabTransfer)
	t0 := mygoui.NewTester(app.ViewForMobileTab(mobileTabTransfer), 402, 874)
	t0.SetInsets(114, 0, 83, 0)
	t0.Frame()
	if t0.HasText("粘贴剪贴板") || t0.HasText("Paste Clipboard") {
		t.Fatalf("native-tabs Transfer must not show clipboard button")
	}
	if _, hasCustomTab := t0.Find("设备"); hasCustomTab {
		t.Fatalf("native-tabs mode must not draw duplicate custom bottom tab bar")
	}
	if _, hasScan := t0.Find("扫码配对"); !hasScan {
		t.Fatalf("native-tabs Transfer should expose top Scan QR glass orb")
	}

	// Tab 1: Devices
	app.SetActiveMobileTab(mobileTabDevices)
	t1 := mygoui.NewTester(app.ViewForMobileTab(mobileTabDevices), 402, 874)
	t1.SetInsets(114, 0, 83, 0)
	t1.Frame()
	if !t1.HasText("扫码配对") || !t1.HasText("出示二维码") {
		t.Fatalf("native-tabs Devices should show Scan QR and My QR actions")
	}

	// Tab 2: Settings (no language switcher + tactile 3-tile appearance selector)
	app.SetActiveMobileTab(mobileTabSettings)
	t2 := mygoui.NewTester(app.ViewForMobileTab(mobileTabSettings), 402, 874)
	t2.SetInsets(114, 0, 83, 0)
	t2.Frame()
	if t2.HasText("语言") || t2.HasText("界面语言") || t2.HasText("Language") {
		t.Fatalf("native-tabs Settings must not show language switcher")
	}
	if !t2.HasText("TailChat") || !t2.HasText("浅色") || !t2.HasText("深色") {
		t.Fatalf("expected TailChat hero and 3-tile appearance picker on Settings tab")
	}
	if err := t2.Click("深色"); err != nil {
		t.Fatalf("click Dark theme tile: %v", err)
	}
	t2.Frame()
	if got := state.Config().Theme; got != model.ThemeDark {
		t.Fatalf("theme config = %q, want %q after clicking Dark tile", got, model.ThemeDark)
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

func TestMobileRenderAuditSnapshotsOptional(t *testing.T) {
	outDir := os.Getenv("TAILCHAT_MOBILE_SHOTS_DIR")
	if outDir == "" {
		t.Skip("set TAILCHAT_MOBILE_SHOTS_DIR to dump real 2x mobile renders")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	shots := []struct {
		name       string
		style      MobileStyle
		nativeTabs bool
		dark       bool
		tab        int
		sheet      bool
	}{
		{"ios-native-light-transfer.png", MobileStyleIOSGlass, true, false, mobileTabTransfer, false},
		{"ios-native-dark-transfer.png", MobileStyleIOSGlass, true, true, mobileTabTransfer, false},
		{"ios-native-light-devices.png", MobileStyleIOSGlass, true, false, mobileTabDevices, false},
		{"ios-native-light-settings.png", MobileStyleIOSGlass, true, false, mobileTabSettings, false},
		{"ios-native-dark-settings.png", MobileStyleIOSGlass, true, true, mobileTabSettings, false},
		{"android-frosted-light-transfer.png", MobileStyleAndroidFrosted, false, false, mobileTabTransfer, false},
		{"android-frosted-dark-settings.png", MobileStyleAndroidFrosted, false, true, mobileTabSettings, false},
	}

	for _, sc := range shots {
		api := newMockAppAPI()
		if sc.dark {
			api.config.Theme = model.ThemeDark
		} else {
			api.config.Theme = model.ThemeLight
		}
		state := NewState(api)
		state.RefreshAll()
		app := NewApp(state)
		app.SetMobileStyle(sc.style)
		app.SetNativeTabs(sc.nativeTabs)
		app.SetActiveMobileTab(sc.tab)
		app.runAsync = func(fn func()) { fn() }

		viewFn := app.View
		if sc.nativeTabs {
			viewFn = app.ViewForMobileTab(sc.tab)
		}
		tester := mygoui.NewTester(viewFn, 402, 874)
		tester.SetScale(2)
		if sc.nativeTabs {
			tester.SetInsets(114, 0, 83, 0)
		} else {
			tester.SetInsets(59, 0, 34, 0)
		}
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
