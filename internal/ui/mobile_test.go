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
			// Desktop-only controls must stay hidden on mobile.
			if tester.HasText("关闭窗口时最小化到系统托盘") || tester.HasText("检查更新") {
				t.Fatalf("desktop-only settings must not appear on mobile Settings tab")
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
		{"ios-glass-light-transfer.png", MobileStyleIOSGlass, false, mobileTabTransfer, false},
		{"ios-glass-dark-transfer.png", MobileStyleIOSGlass, true, mobileTabTransfer, false},
		{"ios-glass-light-devices.png", MobileStyleIOSGlass, false, mobileTabDevices, false},
		{"ios-glass-light-settings.png", MobileStyleIOSGlass, false, mobileTabSettings, false},
		{"ios-glass-light-qrsheet.png", MobileStyleIOSGlass, false, mobileTabDevices, true},
		{"android-frosted-light-transfer.png", MobileStyleAndroidFrosted, false, mobileTabTransfer, false},
		{"android-frosted-dark-transfer.png", MobileStyleAndroidFrosted, true, mobileTabTransfer, false},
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
