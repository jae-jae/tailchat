package ui

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
)

// OWNER: coordinator (frozen). Shared by tv-main and tv-pages tests.

// newTVTestApp builds an App in TV style on a 960x540 dp canvas (a 1080p
// Android TV at density 2), zh locale as the mock API defaults.
func newTVTestApp(t *testing.T, dark bool) (*App, *mockAppAPI, *mygoui.Tester) {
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
	app.SetMobileStyle(MobileStyleAndroidTV)
	app.runAsync = func(fn func()) { fn() }

	tester := mygoui.NewTester(app.View, 960, 540)
	tester.Frame()
	return app, api, tester
}

// tvPress sends one remote key (KeyUp/Down/Left/Right/Enter/Back) and settles.
func tvPress(tester *mygoui.Tester, key mygoui.Key) {
	tester.Key(0, key)
	tester.Frame()
}

// tvShot writes the current frame to $TAILCHAT_TV_SHOTS/<name>.png when that
// env var is set (coordinator visual review); otherwise it does nothing.
func tvShot(t *testing.T, tester *mygoui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("TAILCHAT_TV_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("shots dir: %v", err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatalf("create shot: %v", err)
	}
	defer f.Close()
	if err := png.Encode(f, tester.Image()); err != nil {
		t.Fatalf("encode shot: %v", err)
	}
}

func TestTVModeRoutesToTVView(t *testing.T) {
	app, _, tester := newTVTestApp(t, true)
	if !app.isTVMode() {
		t.Fatalf("SetMobileStyle(MobileStyleAndroidTV) must select TV mode")
	}
	if app.isMobileMode() {
		t.Fatalf("TV mode must not also render the phone shell")
	}
	if !app.isAndroidUpdateUI() {
		t.Fatalf("TV is Android: the in-app APK updater must stay available")
	}
	_ = tester
}

// A slow native bridge (seen on the Android TV emulator: >2s) must not leave
// a TV stuck in the phone UI: the blank wait ends, the phone UI may show
// meanwhile, and the late "is a TV" answer still switches to the TV UI.
func TestTVDetectionLateAnswerStillSwitchesToTV(t *testing.T) {
	oldGOOS, oldBlank := tvDetectGOOS, tvBlankWait
	tvDetectGOOS, tvBlankWait = "android", 50*time.Millisecond
	defer func() { tvDetectGOOS, tvBlankWait = oldGOOS, oldBlank }()

	api := newMockAppAPI()
	app := NewApp(NewState(api))
	answer := make(chan struct{})
	app.detectTV = func(ctx context.Context) (bool, error) {
		select {
		case <-answer:
			return true, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}

	app.ensureTVDetection()
	if !app.tvDetectionPending() {
		t.Fatalf("detection must be pending right after it starts")
	}
	time.Sleep(120 * time.Millisecond) // past the blank wait, native still silent
	if app.tvDetectionPending() {
		t.Fatalf("the blank wait must end after tvBlankWait even without an answer")
	}
	if app.isTVMode() {
		t.Fatalf("no answer yet: must not be in TV mode")
	}
	close(answer)
	deadline := time.Now().Add(2 * time.Second)
	for !app.isTVMode() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !app.isTVMode() {
		t.Fatalf("a late TV answer must switch to the TV UI")
	}
}
