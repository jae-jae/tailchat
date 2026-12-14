package ui

import (
	"context"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"tailchat/internal/model"
)

func TestDesktopPairingSuccessViewAndNoStaleCodeReuse(t *testing.T) {
	api := newMockAppAPI()
	state := NewState(api)
	state.Start(context.Background())
	t.Cleanup(state.Stop)

	app := NewApp(state)
	app.runAsync = func(fn func()) { fn() }

	tester := mygoui.NewTester(app.View, 960, 740)
	tester.Frame()

	// 1. Open pairing modal -> generates first QR code.
	app.openPairingFlow(0)
	tester.Frame()
	tester.Frame()
	if !app.pairOpen || app.pairCode == "" {
		t.Fatalf("expected pairing modal open with active code; open=%v code=%q", app.pairOpen, app.pairCode)
	}
	firstCode := app.pairCode

	// 2. Listener completes pairing -> emits EventPairingSucceeded.
	api.emit(model.AppEvent{
		Type:      model.EventPairingSucceeded,
		ChannelID: model.DefaultChannelID,
		Pairing: &model.PairingSuccessInfo{
			DeviceID:   "dev-peer-new",
			DeviceName: "iPhone 16 Pro",
			Platform:   "ios",
			ChannelID:  model.DefaultChannelID,
		},
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && state.Snapshot().PairingSuccessSeq == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	tester.Frame()
	tester.Frame()

	if app.pairCode != "" {
		t.Fatalf("expected consumed pairing code cleared immediately, still got %q", app.pairCode)
	}
	for _, want := range []string{"配对成功", "已与 iPhone 16 Pro 完成配对，消息和文件将自动同步。", "完成", "继续配对其他设备"} {
		if !tester.HasText(want) {
			t.Fatalf("expected %q on desktop pairing success view; texts=%v", want, tester.Texts())
		}
	}

	// 3. Click "继续配对其他设备" -> clears success view and generates a fresh code.
	if err := tester.Click("继续配对其他设备"); err != nil {
		t.Fatalf("click 继续配对其他设备: %v", err)
	}
	tester.Frame()
	tester.Frame()
	if app.pairSuccessPeer != nil {
		t.Fatalf("expected pairSuccessPeer cleared after clicking Pair Another")
	}
	if app.pairCode == "" || app.pairCode == firstCode {
		t.Fatalf("expected a new pairing code distinct from %q, got %q", firstCode, app.pairCode)
	}
	secondCode := app.pairCode

	// 4. Emit another pairing success, then click "完成" -> closes modal.
	api.emit(model.AppEvent{
		Type: model.EventPairingSucceeded,
		Pairing: &model.PairingSuccessInfo{
			DeviceID:   "dev-peer-tv",
			DeviceName: "客厅电视",
			Platform:   "android",
		},
	})
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && state.Snapshot().PairingSuccessSeq < 2 {
		time.Sleep(10 * time.Millisecond)
	}
	tester.Frame()
	tester.Frame()
	if err := tester.Click("完成"); err != nil {
		t.Fatalf("click 完成: %v", err)
	}
	tester.Frame()
	if app.pairOpen {
		t.Fatalf("expected pairing modal closed after clicking 完成")
	}

	// 5. Reopen pairing modal -> must generate a fresh code (never reuse consumed code).
	app.openPairingFlow(0)
	tester.Frame()
	tester.Frame()
	if app.pairCode == "" || app.pairCode == secondCode {
		t.Fatalf("expected fresh pairing code on reopen, got %q (old=%q)", app.pairCode, secondCode)
	}
	thirdCode := app.pairCode

	// 6. Close dialog, revoke a device (EventDevicesUpdated), reopen -> stale token invalidated.
	app.pairOpen = false
	tester.Frame()
	prevRev := state.Snapshot().PairingGroupRev
	api.emit(model.AppEvent{Type: model.EventDevicesUpdated})
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && state.Snapshot().PairingGroupRev == prevRev {
		time.Sleep(10 * time.Millisecond)
	}
	tester.Frame()
	if app.pairCode != "" {
		t.Fatalf("expected cached pairing code invalidated after group change while closed, got %q", app.pairCode)
	}
	app.openPairingFlow(0)
	tester.Frame()
	tester.Frame()
	if app.pairCode == "" || app.pairCode == thirdCode {
		t.Fatalf("expected fresh pairing code after group change, got %q (old=%q)", app.pairCode, thirdCode)
	}
}

func TestMobilePairingSuccessView(t *testing.T) {
	app, api, tester := newMobileTestApp(t, MobileStyleIOSGlass, false)
	app.state.Start(context.Background())
	t.Cleanup(app.state.Stop)
	app.runAsync = func(fn func()) { fn() }

	app.openMobileQRSheet(0)
	for range 12 {
		tester.Advance(100 * time.Millisecond)
		tester.Frame()
	}
	if !app.mobile.qrSheetOpen || app.pairCode == "" {
		t.Fatalf("expected mobile QR sheet open with code; open=%v code=%q", app.mobile.qrSheetOpen, app.pairCode)
	}

	api.emit(model.AppEvent{
		Type: model.EventPairingSucceeded,
		Pairing: &model.PairingSuccessInfo{
			DeviceID:   "dev-mac",
			DeviceName: "Mac Studio",
			Platform:   "macos",
		},
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && app.state.Snapshot().PairingSuccessSeq == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	tester.Frame()
	tester.Frame()

	for _, want := range []string{"配对成功", "已与 Mac Studio 完成配对，消息和文件将自动同步。", "完成", "继续配对其他设备"} {
		if !tester.HasText(want) {
			t.Fatalf("expected %q in mobile pairing success view; texts=%v", want, tester.Texts())
		}
	}

	if err := tester.Click("完成"); err != nil {
		t.Fatalf("click 完成 on mobile success view: %v", err)
	}
	for range 12 {
		tester.Advance(100 * time.Millisecond)
		tester.Frame()
	}
	if app.mobile.qrSheetOpen {
		t.Fatalf("expected mobile QR sheet closed after clicking 完成")
	}
}

func TestTVPairingSuccessView(t *testing.T) {
	app, api, tester := newTVPagesHarness(t, true, tvSectionPair, seedTVDevices)
	app.state.Start(context.Background())
	t.Cleanup(app.state.Stop)
	tester.Frame()
	if app.pairCode == "" {
		t.Fatalf("expected TV pair page to generate QR code")
	}

	api.emit(model.AppEvent{
		Type: model.EventPairingSucceeded,
		Pairing: &model.PairingSuccessInfo{
			DeviceID:   "dev-iphone",
			DeviceName: "iPhone 16 Pro",
			Platform:   "ios",
		},
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && app.state.Snapshot().PairingSuccessSeq == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	tester.Frame()
	tester.Frame()

	for _, want := range []string{"配对成功", "已与 iPhone 16 Pro 完成配对，消息和文件将自动同步。", "查看消息", "继续配对其他设备"} {
		if !tester.HasText(want) {
			t.Fatalf("expected %q on TV pairing success view; texts=%v", want, tester.Texts())
		}
	}

	// Move focus into content (defaults to "查看消息") and press OK -> jumps to Messages.
	tvPress(tester, mygoui.KeyRight)
	if got := app.tv.nav.FocusedKey(); got != "tv-pair-success-done" {
		t.Fatalf("expected focus on tv-pair-success-done, got %q", got)
	}
	tvPress(tester, mygoui.KeyEnter)
	if app.tv.section != tvSectionMessages {
		t.Fatalf("expected TV to switch to Messages after clicking 查看消息, got %v", app.tv.section)
	}
	if app.pairSuccessPeer != nil {
		t.Fatalf("expected pairSuccessPeer cleared after leaving TV pair success")
	}
}
