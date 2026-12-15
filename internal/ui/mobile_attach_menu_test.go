package ui

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
	"tailchat/plugins/mobilebridge"
)

func TestMobileAttachPopoverMenuOptionsAndDismissal(t *testing.T) {
	app, api, tester := newMobileTestApp(t, MobileStyleIOSGlass, false)
	app.runAsync = func(fn func()) { fn() }

	tmpDir := t.TempDir()
	docPath := filepath.Join(tmpDir, "spec.pdf")
	camPath := filepath.Join(tmpDir, "photo.jpg")
	libPath1 := filepath.Join(tmpDir, "pic1.heic")
	libPath2 := filepath.Join(tmpDir, "clip.mov")
	for _, p := range []string{docPath, camPath, libPath1, libPath2} {
		if err := os.WriteFile(p, []byte("sample-payload"), 0o600); err != nil {
			t.Fatalf("write temp file %s: %v", p, err)
		}
	}

	var fileCalls, camCalls, libCalls int
	app.openFileDialog = func() ([]string, error) {
		fileCalls++
		return []string{docPath}, nil
	}
	app.takePhotoDialog = func(context.Context) ([]string, error) {
		camCalls++
		return []string{camPath}, nil
	}
	app.pickPhotoLibraryDialog = func(context.Context) ([]string, error) {
		libCalls++
		return []string{libPath1, libPath2}, nil
	}

	// 1. Tap "+" button -> opens floating popover menu with 3 options (does not open file dialog directly).
	if err := tester.Click("选择文件"); err != nil {
		t.Fatalf("click attach '+' button: %v", err)
	}
	tester.Frame()
	if !app.mobile.attachMenuOpen {
		t.Fatalf("expected attachMenuOpen=true after tapping '+'")
	}
	if fileCalls != 0 {
		t.Fatalf("expected tapping '+' to open popover instead of file dialog directly; fileCalls=%d", fileCalls)
	}
	for _, want := range []string{"选择文件", "拍照", "照片图库"} {
		if !tester.HasText(want) {
			t.Fatalf("expected %q in attach popover; texts=%v", want, tester.Texts())
		}
	}

	// Optional visual inspection screenshot when env var is set.
	if shotDir := os.Getenv("TAILCHAT_ATTACH_SHOTS"); shotDir != "" {
		_ = os.MkdirAll(shotDir, 0o755)
		savePNG := func(name string, img *mygoui.Tester) {
			if f, err := os.Create(filepath.Join(shotDir, name)); err == nil {
				_ = png.Encode(f, img.Image())
				_ = f.Close()
			}
		}
		savePNG("attach-ios-light.png", tester)

		// Also capture with keyboard open (bottom inset ~310pt, just like the reference screenshot).
		tester.SetInsets(59, 0, 310, 0)
		tester.Frame()
		savePNG("attach-ios-light-keyboard.png", tester)

		// And dark mode.
		api.mu.Lock()
		api.config.Theme = model.ThemeDark
		api.mu.Unlock()
		app.state.RefreshAll()
		tester.SetInsets(59, 0, 34, 0)
		tester.Frame()
		savePNG("attach-ios-dark.png", tester)

		// Restore light mode for remaining assertions.
		api.mu.Lock()
		api.config.Theme = model.ThemeLight
		api.mu.Unlock()
		app.state.RefreshAll()
		tester.Frame()
	}

	// 2. Escape dismisses the menu cleanly.
	tester.Key(0, mygoui.KeyEscape)
	tester.Frame()
	if app.mobile.attachMenuOpen {
		t.Fatalf("expected Escape to dismiss attach popover")
	}

	// 3. Re-open and tap "拍照" -> triggers takePhotoDialog & sends captured photo.
	if err := tester.Click("选择文件"); err != nil {
		t.Fatalf("re-open attach popover: %v", err)
	}
	tester.Frame()
	if err := tester.Click("拍照"); err != nil {
		t.Fatalf("click 拍照: %v", err)
	}
	tester.Frame()
	if app.mobile.attachMenuOpen || camCalls != 1 {
		t.Fatalf("expected menu closed and camCalls=1; open=%v camCalls=%d", app.mobile.attachMenuOpen, camCalls)
	}

	// 4. Re-open and tap "照片图库" -> triggers pickPhotoLibraryDialog (multi-select).
	if err := tester.Click("选择文件"); err != nil {
		t.Fatalf("re-open attach popover for library: %v", err)
	}
	tester.Frame()
	if err := tester.Click("照片图库"); err != nil {
		t.Fatalf("click 照片图库: %v", err)
	}
	tester.Frame()
	if app.mobile.attachMenuOpen || libCalls != 1 {
		t.Fatalf("expected menu closed and libCalls=1; open=%v libCalls=%d", app.mobile.attachMenuOpen, libCalls)
	}

	// 5. Re-open and tap "选择文件" inside the popover (second match is the menu item above composer)
	//    via direct click on menu item position or verifying English labels too.
	api.mu.Lock()
	api.config.Language = model.LanguageEnglish
	api.mu.Unlock()
	app.state.RefreshAll()
	tester.Frame()
	if err := tester.Click("Attach files"); err != nil {
		t.Fatalf("click Attach files in EN: %v", err)
	}
	tester.Frame()
	for _, want := range []string{"Choose File", "Take Photo", "Photo Library"} {
		if !tester.HasText(want) {
			t.Fatalf("expected EN option %q in attach popover; texts=%v", want, tester.Texts())
		}
	}
	if err := tester.Click("Choose File"); err != nil {
		t.Fatalf("click Choose File: %v", err)
	}
	tester.Frame()
	if app.mobile.attachMenuOpen || fileCalls != 1 {
		t.Fatalf("expected menu closed and fileCalls=1; open=%v fileCalls=%d", app.mobile.attachMenuOpen, fileCalls)
	}

	// 6. Camera permission denied shows localized toast.
	app.takePhotoDialog = func(context.Context) ([]string, error) {
		return nil, mobilebridge.ErrCameraPermissionDenied
	}
	if err := tester.Click("Attach files"); err != nil {
		t.Fatalf("open menu for perm test: %v", err)
	}
	tester.Frame()
	if err := tester.Click("Take Photo"); err != nil {
		t.Fatalf("click Take Photo: %v", err)
	}
	tester.Frame()
	snap := app.state.Snapshot()
	if !snap.ToastIsErr || snap.ToastText == "" {
		t.Fatalf("expected error toast on camera permission denied; toast=%q isErr=%v", snap.ToastText, snap.ToastIsErr)
	}
}
